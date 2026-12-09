package projects

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/agentiswho/reportgen/internal/github"
)

type cancelingSource struct {
	pages  []github.Response
	calls  int
	cancel context.CancelFunc
	onCall int
}

func (*cancelingSource) Host() string { return "github.com" }
func (s *cancelingSource) ProjectSchemaGraphQL(_ context.Context, _ github.ProjectSchemaRequest) (github.Response, error) {
	s.calls++
	if s.calls == s.onCall {
		s.cancel()
	}
	return s.pages[s.calls-1], nil // Deliberately ignores context cancellation.
}

func TestCollectCancellationNeverReturnsPartialSnapshot(t *testing.T) {
	scope := Scope{Host: "github.com", Owner: "example", OwnerType: "user", Number: 7}
	first := page("user", "example", "100", "projectA", "["+selectField+"]", true, "next")
	last := page("user", "example", "100", "projectA", "["+iterationField+"]", false, "")
	for _, tc := range []struct {
		name       string
		cancelCall int
		preCancel  bool
		deadline   bool
		wantCalls  int
		wantErr    error
	}{
		{"already canceled", 0, true, false, 0, context.Canceled},
		{"deadline exceeded", 0, false, true, 0, context.DeadlineExceeded},
		{"source ignores cancellation on first page", 1, false, false, 1, context.Canceled},
		{"source ignores cancellation on final page", 2, false, false, 2, context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			if tc.deadline {
				cancel()
				ctx, cancel = context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
			}
			defer cancel()
			if tc.preCancel {
				cancel()
			}
			source := &cancelingSource{pages: []github.Response{first, last}, cancel: cancel, onCall: tc.cancelCall}
			got, err := Collect(ctx, source, scope, "100")
			if !errors.Is(err, tc.wantErr) || source.calls != tc.wantCalls || !reflect.DeepEqual(got, Snapshot{}) {
				t.Fatalf("got error %v and %d calls; snapshot empty=%t", err, source.calls, reflect.DeepEqual(got, Snapshot{}))
			}
		})
	}
}
