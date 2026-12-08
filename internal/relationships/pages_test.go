package relationships

import (
	"context"
	"errors"
	"testing"
)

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
	s := &pageFixture{pages: map[string]Page{"": {a, Child, "supported", []Reference{b}, "cursor", false}, "cursor": {a, Child, "supported", []Reference{c}, "", true}}}
	observed, coverage, err := CollectPages(context.Background(), s, a, Child)
	if err != nil || len(observed) != 2 || observed[0].Target != b || observed[1].Target != c || !coverage.Complete || len(s.calls) != 2 {
		t.Fatalf("got %#v %#v %v", observed, coverage, err)
	}
}

func TestCollectPagesUnavailableIsNotComplete(t *testing.T) {
	a := Reference{"1", "10"}
	s := &pageFixture{pages: map[string]Page{"": {a, Parent, "permission_denied", nil, "", false}}}
	observed, coverage, err := CollectPages(context.Background(), s, a, Parent)
	if err != nil || len(observed) != 0 || coverage.Capability != "permission_denied" || coverage.Complete {
		t.Fatalf("got %#v %#v %v", observed, coverage, err)
	}
}

func TestCollectPagesRejectsCyclesAndMismatches(t *testing.T) {
	a, b := Reference{"1", "10"}, Reference{"1", "20"}
	for name, pages := range map[string]map[string]Page{
		"cycle":                     {"": {a, Child, "supported", []Reference{}, "x", false}, "x": {a, Child, "supported", []Reference{b}, "x", false}},
		"wrong source":              {"": {b, Child, "supported", nil, "", true}},
		"unsupported with items":    {"": {a, Child, "unsupported", []Reference{b}, "", false}},
		"invalid cursor":            {"": {a, Child, "supported", []Reference{}, "\n", false}},
		"missing terminal evidence": {"": {a, Child, "supported", []Reference{}, "", false}},
		"missing targets":           {"": {a, Child, "supported", nil, "", true}},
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
				"":     {a, tc.kind, "supported", []Reference{b}, "next", false},
				"next": {a, tc.kind, "supported", []Reference{tc.second}, "", true},
			}}
			if _, coverage, err := CollectPages(context.Background(), s, a, tc.kind); err != ErrInvalid || coverage.Complete {
				t.Fatalf("got %#v, %v", coverage, err)
			}
		})
	}
}
