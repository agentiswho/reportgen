package relationships

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/agentiswho/reportgen/internal/github"
)

type issuePageFixture struct {
	ref     Reference
	calls   []Kind
	failure Kind
}

type missingParentGraph struct{ calls int }

func (s *missingParentGraph) Host() string { return "github.com" }
func (s *missingParentGraph) IssueRelationshipGraphQL(_ context.Context, req github.IssueRelationshipRequest) (github.Response, error) {
	s.calls++
	if req.Owner != "owner" || req.Repository != "repo" || req.Number != 4 {
		return github.Response{}, ErrInvalid
	}
	if req.Kind == "parent" {
		return github.Response{Status: 200, GraphQLErrors: []github.GraphQLError{{Type: "RELATIONSHIP_FIELD_UNSUPPORTED:parent"}}}, &github.Error{Code: "GH_REQUEST_FAILED"}
	}
	fields := map[string]string{"child": "subIssues", "blocked_by": "blockedBy", "blocking": "blocking"}
	field, ok := fields[req.Kind]
	if !ok {
		return github.Response{}, ErrInvalid
	}
	return github.Response{Status: 200, Body: []byte(graphFixture(`"` + field + `":{"pageInfo":{"hasNextPage":false,"endCursor":null},"nodes":[]}`))}, nil
}

func TestCollectIssueUnknownCoverageUsesVerifiedGitHubSource(t *testing.T) {
	f := &missingParentGraph{}
	s := sourceFixture(&relationGraphFake{})
	s.Client = f
	result, err := CollectIssue(context.Background(), s, s.Source, time.Now())
	if err != nil || len(result.Coverage) != 4 || f.calls != 4 {
		t.Fatal("verified directions were not retained")
	}
	for _, c := range result.Coverage {
		if c.Kind == Parent && (c.Capability != "unknown" || c.Complete) {
			t.Fatal("unsupported source was treated as verified")
		}
	}
}

type unavailableFieldFixture struct {
	ref  Reference
	all  bool
	fail bool
}

func (s *unavailableFieldFixture) RelationshipPage(_ context.Context, ref Reference, kind Kind, cursor string) (Page, error) {
	if s.all || kind == Parent {
		return Page{}, ErrRelationshipUnsupported
	}
	if s.fail && kind == BlockedBy {
		return Page{}, errors.New("synthetic failure")
	}
	page := Page{Source: ref, Kind: kind, Capability: "supported", Targets: []Reference{}, Complete: true}
	if kind == Child {
		page.Targets = append(page.Targets, Reference{"1", "11"})
	}
	return page, nil
}

func TestCollectIssuePreservesOtherDirectionsWhenSchemaIsUnavailable(t *testing.T) {
	ref := Reference{"1", "10"}
	result, err := CollectIssue(context.Background(), &unavailableFieldFixture{ref: ref}, ref, time.Now())
	if err != nil || len(result.Coverage) != 4 || len(result.Edges) != 1 || result.Edges[0].Source != ref || result.Edges[0].Target.IssueID != "11" {
		t.Fatal("other directions were discarded")
	}
	for _, coverage := range result.Coverage {
		if coverage.Kind == Parent && (coverage.Capability != "unknown" || coverage.Complete) {
			t.Fatal("unverified source marked unsupported or complete")
		}
		if coverage.Kind != Parent && (coverage.Capability != "supported" || !coverage.Complete) {
			t.Fatal("verified evidence lost")
		}
	}
	if _, err := CollectIssue(context.Background(), &unavailableFieldFixture{ref: ref, all: true}, ref, time.Now()); !errors.Is(err, ErrRelationshipUnsupported) {
		t.Fatal("unverified source produced a snapshot")
	}
	if got, err := CollectIssue(context.Background(), &unavailableFieldFixture{ref: ref, fail: true}, ref, time.Now()); err == nil || len(got.Coverage) != 0 || len(got.Edges) != 0 {
		t.Fatal("later failure produced a partial snapshot")
	}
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
