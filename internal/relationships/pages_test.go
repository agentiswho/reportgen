package relationships

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"
)

type cancelDuringPage struct {
	context.Context
	checks int
}

func (c *cancelDuringPage) Err() error {
	c.checks++
	if c.checks >= 4 {
		return context.Canceled
	}
	return nil
}

type canceledErrorSource struct{ cancel context.CancelFunc }

func (s canceledErrorSource) RelationshipPage(context.Context, Reference, Kind, string) (Page, error) {
	s.cancel()
	return Page{}, errors.New("synthetic source error")
}

func TestCollectPagesCancellationDiscardsPageEvidence(t *testing.T) {
	a, b, c := Reference{"1", "10"}, Reference{"1", "20"}, Reference{"1", "30"}
	source := &pageFixture{pages: map[string]Page{"": {a, Child, "supported", []Reference{b, c}, "", true, false}}}
	ctx := &cancelDuringPage{Context: context.Background()}
	observed, coverage, err := CollectPages(ctx, source, a, Child)
	if !errors.Is(err, context.Canceled) || observed != nil || !reflect.DeepEqual(coverage, Coverage{}) {
		t.Fatal("canceled page returned evidence", err)
	}
	actual, cancel := context.WithCancel(context.Background())
	observed, coverage, err = CollectPages(actual, canceledErrorSource{cancel}, a, Child)
	if !errors.Is(err, context.Canceled) || observed != nil || !reflect.DeepEqual(coverage, Coverage{}) {
		t.Fatal("source error masked cancellation", err)
	}
	deadline, release := context.WithDeadline(context.Background(), time.Unix(1, 0))
	defer release()
	observed, coverage, err = CollectPages(deadline, source, a, Child)
	if !errors.Is(err, context.DeadlineExceeded) || observed != nil || !reflect.DeepEqual(coverage, Coverage{}) {
		t.Fatal("deadline returned evidence", err)
	}
}

type pageFixture struct {
	pages map[string]Page
	calls []string
}

func (s *pageFixture) RelationshipPage(_ context.Context, _ Reference, _ Kind, cursor string) (Page, error) {
	s.calls = append(s.calls, cursor)
	p, ok := s.pages[cursor]
	if !ok {
		return Page{}, errors.New("unexpected cursor")
	}
	return p, nil
}

func TestCollectPagesConsumesAllPages(t *testing.T) {
	a, b, c := Reference{"1", "10"}, Reference{"1", "20"}, Reference{"2", "30"}
	s := &pageFixture{pages: map[string]Page{"": {a, Child, "supported", []Reference{b}, "cursor", false, false}, "cursor": {a, Child, "supported", []Reference{c}, "", true, false}}}
	observed, coverage, err := CollectPages(context.Background(), s, a, Child)
	if err != nil || len(observed) != 2 || observed[0].Target != b || observed[1].Target != c || !coverage.Complete || len(s.calls) != 2 {
		t.Fatalf("got %#v %#v %v", observed, coverage, err)
	}
}

func TestCollectPagesUnavailableIsNotComplete(t *testing.T) {
	a := Reference{"1", "10"}
	s := &pageFixture{pages: map[string]Page{"": {a, Parent, "permission_denied", nil, "", false, false}}}
	observed, coverage, err := CollectPages(context.Background(), s, a, Parent)
	if err != nil || len(observed) != 0 || coverage.Capability != "permission_denied" || coverage.Complete {
		t.Fatalf("got %#v %#v %v", observed, coverage, err)
	}
}

func TestCollectPagesRetainsPriorEvidenceWhenPermissionIsLost(t *testing.T) {
	a, b := Reference{"1", "10"}, Reference{"1", "20"}
	s := &pageFixture{pages: map[string]Page{
		"":     {a, Child, "supported", []Reference{b}, "next", false, false},
		"next": {a, Child, "permission_denied", nil, "", false, false},
	}}
	observed, coverage, err := CollectPages(context.Background(), s, a, Child)
	if err != nil || len(observed) != 1 || observed[0].Target != b || coverage.Capability != "permission_denied" || coverage.Complete {
		t.Fatal("partial evidence lost")
	}
	if _, err := NormalizeCovered("github", time.Now(), observed, []Coverage{coverage}); err != nil {
		t.Fatal("partial permission evidence rejected")
	}
}

func TestCollectPagesRejectsCyclesAndMismatches(t *testing.T) {
	a, b := Reference{"1", "10"}, Reference{"1", "20"}
	for name, pages := range map[string]map[string]Page{
		"cycle":                     {"": {a, Child, "supported", []Reference{}, "x", false, false}, "x": {a, Child, "supported", []Reference{b}, "x", false, false}},
		"wrong source":              {"": {b, Child, "supported", nil, "", true, false}},
		"unsupported with items":    {"": {a, Child, "unsupported", []Reference{b}, "", false, false}},
		"invalid cursor":            {"": {a, Child, "supported", []Reference{}, "\n", false, false}},
		"missing terminal evidence": {"": {a, Child, "supported", []Reference{}, "", false, false}},
		"missing targets":           {"": {a, Child, "supported", nil, "", true, false}},
	} {
		t.Run(name, func(t *testing.T) {
			if _, _, err := CollectPages(context.Background(), &pageFixture{pages: pages}, a, Child); err != ErrInvalid {
				t.Fatalf("got %v", err)
			}
		})
	}
}

func TestCollectPagesHonorsCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	a := Reference{"1", "10"}
	if _, _, err := CollectPages(ctx, &pageFixture{}, a, Child); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
}

func TestCollectPagesRejectsConflictingTargetsAcrossPages(t *testing.T) {
	a, b, c := Reference{"1", "10"}, Reference{"1", "20"}, Reference{"2", "30"}
	for name, tc := range map[string]struct {
		kind   Kind
		second Reference
	}{
		"multiple parents":     {Parent, c},
		"conflicting identity": {Child, Reference{"2", "20"}},
	} {
		t.Run(name, func(t *testing.T) {
			s := &pageFixture{pages: map[string]Page{
				"":     {a, tc.kind, "supported", []Reference{b}, "next", false, false},
				"next": {a, tc.kind, "supported", []Reference{tc.second}, "", true, false},
			}}
			if _, coverage, err := CollectPages(context.Background(), s, a, tc.kind); err != ErrInvalid || coverage.Complete {
				t.Fatalf("got %#v, %v", coverage, err)
			}
		})
	}
}
