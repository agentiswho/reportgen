package relationships

import (
	"context"
	"errors"
	"testing"
	"time"
)

type issuePageFixture struct {
	ref     Reference
	calls   []Kind
	failure Kind
}

func (s *issuePageFixture) RelationshipPage(_ context.Context, ref Reference, kind Kind, cursor string) (Page, error) {
	s.calls = append(s.calls, kind)
	if s.failure == kind {
		return Page{}, errors.New("synthetic failure")
	}
	if ref != s.ref || cursor != "" {
		return Page{}, ErrInvalid
	}
	page := Page{Source: ref, Kind: kind, Capability: "supported", Targets: []Reference{}, Complete: true}
	switch kind {
	case Parent:
		page.Targets = append(page.Targets, Reference{"1", "11"})
	case Child:
		page.Targets = append(page.Targets, Reference{"2", "12"})
	case BlockedBy:
		page.Capability = "permission_denied"
		page.Targets = nil
		page.Complete = false
	case Blocking:
		page.MissingTargets = true
	}
	return page, nil
}

func TestCollectIssueNormalizesAllDirectionsAndCoverage(t *testing.T) {
	ref := Reference{"1", "10"}
	source := &issuePageFixture{ref: ref}
	observed := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	result, err := CollectIssue(context.Background(), source, ref, observed)
	if err != nil || len(source.calls) != 4 || len(result.Edges) != 2 || len(result.Coverage) != 4 || result.ObservedAt != observed.Format(time.RFC3339Nano) {
		t.Fatalf("collection failed: %v", err)
	}
	if result.Edges[1] != (Edge{Source: Reference{"1", "11"}, Target: ref, Kind: "parent_child"}) || result.Edges[0] != (Edge{Source: ref, Target: Reference{"2", "12"}, Kind: "parent_child"}) {
		t.Fatal("hierarchy direction is incorrect")
	}
	for _, c := range result.Coverage {
		if c.Kind == BlockedBy && (c.Capability != "permission_denied" || c.Complete) || c.Kind == Blocking && (c.Capability != "supported" || c.Complete) {
			t.Fatal("incomplete evidence lost")
		}
	}
}

func TestCollectIssueFailureNeverReturnsPartialSnapshot(t *testing.T) {
	ref := Reference{"1", "10"}
	source := &issuePageFixture{ref: ref, failure: Child}
	result, err := CollectIssue(context.Background(), source, ref, time.Now())
	if err == nil || len(result.Edges) != 0 || len(result.Coverage) != 0 || len(source.calls) != 2 {
		t.Fatal("partial result returned on failure")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := CollectIssue(ctx, source, ref, time.Now()); !errors.Is(err, context.Canceled) {
		t.Fatal("cancellation ignored")
	}
	before := len(source.calls)
	if _, err := CollectIssue(context.Background(), source, ref, time.Time{}); err == nil || len(source.calls) != before {
		t.Fatal("invalid timestamp triggered collection")
	}
}

func TestCollectIssueUsesScopedGitHubSource(t *testing.T) {
	f := &relationGraphFake{pages: []string{
		graphFixture(`"parent":{"databaseId":31}`),
		graphFixture(`"subIssues":{"pageInfo":{"hasNextPage":true,"endCursor":"next"},"nodes":[{"databaseId":32}]}`),
		graphFixture(`"subIssues":{"pageInfo":{"hasNextPage":false,"endCursor":null},"nodes":[]}`),
		graphFixture(`"blockedBy":{"pageInfo":{"hasNextPage":false,"endCursor":null},"nodes":[]}`),
		graphFixture(`"blocking":{"pageInfo":{"hasNextPage":false,"endCursor":null},"nodes":[]}`),
	}}
	s := sourceFixture(f)
	result, err := CollectIssue(context.Background(), s, s.Source, time.Now())
	if err != nil || len(result.Edges) != 2 || len(result.Coverage) != 4 || len(f.calls) != 5 {
		t.Fatal("source collection failed")
	}
	for _, req := range f.calls {
		if req.Owner != "owner" || req.Repository != "repo" || req.Number != 4 {
			t.Fatal("unexpected target request")
		}
	}
	if f.calls[2].After != "next" {
		t.Fatal("continuation not followed")
	}
}
