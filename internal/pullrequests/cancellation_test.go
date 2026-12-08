package pullrequests

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/agentiswho/reportgen/internal/github"
)

type cancelingSource struct {
	fakeSource
	cancel   context.CancelFunc
	cancelAt int
}

// Deliberately ignores the context like a misbehaving transport, to verify
// that the collector itself never accepts data after cancellation.
func (s *cancelingSource) PullRequestGraphQL(ctx context.Context, req github.PullRequestGraphQLRequest) (github.Response, error) {
	r, err := s.fakeSource.PullRequestGraphQL(ctx, req)
	if len(s.calls) == s.cancelAt {
		s.cancel()
	}
	return r, err
}

func TestCollectCancellationDoesNotReturnPartialSnapshot(t *testing.T) {
	scope := Scope{Host: "github.com", Owner: "example", Repository: "app", Include: []string{"app"}}
	empty := fixtureConnection(`[]`, false, "")
	firstMain := fixtureEnvelope("100", `"pullRequests":`+fixtureConnection(`[`+fixturePR(relations(empty))+`]`, true, "next"))
	lastMain := fixtureEnvelope("100", `"pullRequests":`+fixtureConnection(`[]`, false, ""))
	review := `[{"id":"review_a","state":"APPROVED","createdAt":"2026-01-01T00:00:00Z","submittedAt":null,"author":null}]`
	nestedFirst := fixtureEnvelope("100", `"pullRequests":`+fixtureConnection(`[`+fixturePR(relations(fixtureConnection(review, true, "reviews-next")))+`]`, false, ""))
	nestedLast := fixtureEnvelope("100", `"pullRequest":{"id":"PR_node","number":10,`+relations(empty)+`}`)
	for _, tt := range []struct {
		name                string
		pages               []string
		cancelAt, wantCalls int
		before              bool
	}{
		{"before first request", []string{lastMain}, 0, 0, true},
		{"after main page", []string{firstMain, lastMain}, 1, 1, false},
		{"after nested page", []string{nestedFirst, nestedLast}, 2, 2, false},
		{"after final page", []string{lastMain}, 1, 1, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if tt.before {
				cancel()
			}
			s := &cancelingSource{fakeSource: fakeSource{pages: tt.pages}, cancel: cancel, cancelAt: tt.cancelAt}
			got, err := Collect(ctx, s, scope, "100")
			if !errors.Is(err, context.Canceled) || !reflect.DeepEqual(got, Snapshot{}) || len(s.calls) != tt.wantCalls {
				t.Fatalf("cancellation: err=%v calls=%d snapshot=%#v", err, len(s.calls), got)
			}
		})
	}
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	s := &fakeSource{pages: []string{lastMain}}
	got, err := Collect(ctx, s, scope, "100")
	if !errors.Is(err, context.DeadlineExceeded) || !reflect.DeepEqual(got, Snapshot{}) || len(s.calls) != 0 {
		t.Fatal("deadline was not respected")
	}
}
