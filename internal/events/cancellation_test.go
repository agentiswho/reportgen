package events

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/agentiswho/reportgen/internal/github"
)

type cancellationSource struct {
	pages  []github.Response
	calls  int
	cancel context.CancelFunc
	onCall int
}

func (*cancellationSource) Host() string { return "github.com" }
func (s *cancellationSource) IssueTimelineGraphQL(_ context.Context, _ github.IssueTimelineRequest) (github.Response, error) {
	s.calls++
	if s.calls == s.onCall {
		s.cancel()
	}
	return s.pages[s.calls-1], nil // Intentionally ignores cancellation.
}

func TestCollectCancellationNeverReturnsPartialSnapshot(t *testing.T) {
	first, last := fixture(closed, true, "cursor"), fixture(reopened, false, "")
	for _, tc := range []struct {
		name      string
		onCall    int
		preCancel bool
		deadline  bool
		wantCalls int
		wantErr   error
	}{
		{"already canceled", 0, true, false, 0, context.Canceled},
		{"deadline exceeded", 0, false, true, 0, context.DeadlineExceeded},
		{"canceled on first page", 1, false, false, 1, context.Canceled},
		{"canceled on final page", 2, false, false, 2, context.Canceled},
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
			source := &cancellationSource{pages: []github.Response{first, last}, cancel: cancel, onCall: tc.onCall}
			got, err := Collect(ctx, source, scope(), "100")
			if !errors.Is(err, tc.wantErr) || source.calls != tc.wantCalls || !reflect.DeepEqual(got, Snapshot{}) {
				t.Fatalf("got error %v and %d calls; snapshot empty=%t", err, source.calls, reflect.DeepEqual(got, Snapshot{}))
			}
		})
	}
}
