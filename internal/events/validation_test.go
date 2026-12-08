package events

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/agentiswho/reportgen/internal/github"
)

type cancelDuringValidation struct {
	context.Context
	calls int
}

func (c *cancelDuringValidation) Err() error {
	c.calls++
	if c.calls >= 10 {
		return context.Canceled
	}
	return nil
}

func TestNormalizeContextDiscardsCanceledTimeline(t *testing.T) {
	selected := scope()
	input := Snapshot{RepositoryID: selected.RepositoryID, IssueID: selected.IssueID, IssueNumber: selected.IssueNumber, Coverage: "selected_types_only", Events: []Event{}}
	for i := 0; i < 50; i++ {
		input.Events = append(input.Events, Event{ID: fmt.Sprintf("event%d", i), Type: "closed", OccurredAt: "2026-01-01T00:00:00Z", Origin: "github_timeline", Precision: "exact", SubjectStatus: "not_applicable"})
	}
	ctx := &cancelDuringValidation{Context: context.Background()}
	got, err := NormalizeContext(ctx, input, selected)
	if !errors.Is(err, context.Canceled) || !reflect.DeepEqual(got, Snapshot{}) || ctx.calls < 10 {
		t.Fatal("canceled normalization returned evidence", err)
	}
	deadline, cancel := context.WithDeadline(context.Background(), time.Unix(1, 0))
	defer cancel()
	got, err = NormalizeContext(deadline, input, selected)
	if !errors.Is(err, context.DeadlineExceeded) || !reflect.DeepEqual(got, Snapshot{}) {
		t.Fatal("deadline was not preserved", err)
	}
}

func TestNormalizeDetachesAndRejectsInvalidTimelineEvidence(t *testing.T) {
	selected := scope()
	source, err := Collect(context.Background(), &fakeSource{pages: []github.Response{fixture(assigned+","+closed, false, "")}}, selected, "100")
	if err != nil {
		t.Fatal(err)
	}
	clone, err := Normalize(source, selected)
	if err != nil {
		t.Fatal(err)
	}
	clone.Events[1].Subject.Name = "changed"
	if source.Events[1].Subject.Name != "person" {
		t.Fatal("normalization retained a mutable alias")
	}
	for _, mutate := range []func(*Snapshot){
		func(s *Snapshot) { s.IssueID = "2" },
		func(s *Snapshot) { s.Coverage = "complete" },
		func(s *Snapshot) { s.Events[0].Precision = "observed" },
		func(s *Snapshot) { s.Events[0].OccurredAt = "2026-01-01T01:00:00+01:00" },
		func(s *Snapshot) { s.Events = append(s.Events, s.Events[0]) },
		func(s *Snapshot) { s.Events[1].Subject.ID = "not valid!" },
	} {
		value, err := Normalize(source, selected)
		if err != nil {
			t.Fatal(err)
		}
		mutate(&value)
		if _, err = Normalize(value, selected); err == nil {
			t.Fatal("invalid evidence accepted")
		}
	}
}

func TestIssueNumberGraphQLBoundary(t *testing.T) {
	if strconv.IntSize < 64 {
		t.Skip("upper boundary cannot be represented on this architecture")
	}
	selected := scope()
	selected.IssueNumber = 2147483647
	p := fixture(closed, false, "")
	p.Body = []byte(strings.Replace(string(p.Body), `"number":10`, `"number":2147483647`, 1))
	valid, err := Collect(context.Background(), &fakeSource{pages: []github.Response{p}}, selected, "100")
	if err != nil {
		t.Fatal("maximum number rejected", err)
	}
	if _, err = Normalize(valid, selected); err != nil {
		t.Fatal("maximum number rejected at persistence boundary", err)
	}
	above := int64(2147483648)
	selected.IssueNumber = int(above)
	source := &fakeSource{}
	if _, err = Collect(context.Background(), source, selected, "100"); err == nil || len(source.calls) != 0 {
		t.Fatal("out-of-range number reached source")
	}
	valid.IssueNumber = int(above)
	if _, err = Normalize(valid, selected); err == nil {
		t.Fatal("out-of-range number accepted at persistence boundary")
	}
}

func TestObservedOnlyRequiresObservationAndNoOccurrence(t *testing.T) {
	selected := scope()
	input := Snapshot{RepositoryID: selected.RepositoryID, IssueID: selected.IssueID, IssueNumber: selected.IssueNumber, Coverage: "selected_types_only", Events: []Event{{ID: "observed", Type: "closed", Origin: "snapshot_diff", Precision: "observed_only", ObservedAt: "2026-01-03T00:00:00Z", SubjectStatus: "not_applicable"}}}
	if _, err := Normalize(input, selected); err != nil {
		t.Fatal("observed event rejected", err)
	}
	for _, mutate := range []func(*Event){
		func(e *Event) { e.OccurredAt = "2026-01-02T00:00:00Z" },
		func(e *Event) { e.ObservedAt = "" },
		func(e *Event) { e.Origin = "github_timeline" },
	} {
		item := input
		item.Events = append([]Event(nil), input.Events...)
		mutate(&item.Events[0])
		if _, err := Normalize(item, selected); err == nil {
			t.Fatal("invalid observed event accepted")
		}
	}
}

func TestExactEventSerializationRetainsVersionIdentity(t *testing.T) {
	event := Event{ID: "legacy", Type: "closed", OccurredAt: "2026-01-01T00:00:00Z", Origin: "github_timeline", Precision: "exact", SubjectStatus: "not_applicable"}
	encoded, err := json.Marshal(event)
	if err != nil || string(encoded) != `{"id":"legacy","type":"closed","occurred_at":"2026-01-01T00:00:00Z","origin":"github_timeline","precision":"exact","subject_status":"not_applicable"}` {
		t.Fatal("legacy event serialization changed", err)
	}
}
