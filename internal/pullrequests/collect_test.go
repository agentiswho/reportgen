package pullrequests

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/agentiswho/reportgen/internal/github"
)

type fakeSource struct {
	pages []string
	calls []github.PullRequestGraphQLRequest
}

func (f *fakeSource) Host() string { return "github.com" }
func (f *fakeSource) PullRequestGraphQL(_ context.Context, req github.PullRequestGraphQLRequest) (github.Response, error) {
	f.calls = append(f.calls, req)
	if len(f.calls) > len(f.pages) {
		return github.Response{}, fmt.Errorf("unexpected page")
	}
	return github.Response{Status: 200, Body: []byte(f.pages[len(f.calls)-1])}, nil
}
func fixtureConnection(nodes string, next bool, cursor string) string {
	end := "null"
	if cursor != "" {
		end = fmt.Sprintf("%q", cursor)
	}
	return fmt.Sprintf(`{"nodes":%s,"pageInfo":{"hasNextPage":%t,"endCursor":%s}}`, nodes, next, end)
}
func fixturePR(relations string) string {
	return `{"id":"PR_node","number":10,"title":"Example","state":"MERGED","isDraft":false,"reviewDecision":"APPROVED","baseRefName":"main","headRefName":"feature","createdAt":"2026-01-01T00:00:00Z","updatedAt":"2026-01-02T00:00:00Z","closedAt":"2026-01-02T00:00:00Z","mergedAt":"2026-01-02T00:00:00Z",` + relations + `}`
}
func relations(reviews string) string {
	return `"labels":` + fixtureConnection(`[]`, false, "") + `,"assignees":` + fixtureConnection(`[]`, false, "") + `,"reviews":` + reviews + `,"reviewRequests":` + fixtureConnection(`[]`, false, "") + `,"timelineItems":` + fixtureConnection(`[]`, false, "")
}
func fixtureEnvelope(viewer, prBlock string) string {
	return `{"viewer":{"databaseId":` + viewer + `},"repository":{"databaseId":101,"name":"app","nameWithOwner":"example/app","owner":{"login":"example"},` + prBlock + `}}`
}
func TestCollectRetainsPRAndPaginatedReviewEvidence(t *testing.T) {
	review1 := `[{"id":"review_a","state":"CHANGES_REQUESTED","createdAt":"2026-01-01T00:00:00Z","submittedAt":"2026-01-01T01:00:00Z","author":{"login":"reviewer","__typename":"User"}}]`
	review2 := `[{"id":"review_b","state":"APPROVED","createdAt":"2026-01-02T00:00:00Z","submittedAt":"2026-01-02T01:00:00Z","author":null}]`
	first := fixtureEnvelope("100", `"pullRequests":`+fixtureConnection(`[`+fixturePR(relations(fixtureConnection(review1, true, "review-next")))+`]`, false, ""))
	more := fixtureEnvelope("100", `"pullRequest":{"id":"PR_node","number":10,`+relations(fixtureConnection(review2, false, ""))+`}`)
	source := &fakeSource{pages: []string{first, more}}
	got, err := Collect(context.Background(), source, Scope{Host: "github.com", Owner: "example", Repository: "app", Include: []string{"app"}}, "100")
	if err != nil || len(got.PullRequests) != 1 || len(got.PullRequests[0].Reviews) != 2 || got.PullRequests[0].State != "merged" || got.PullRequests[0].ReviewDecision == nil || *got.PullRequests[0].ReviewDecision != "APPROVED" || source.calls[1].ReviewsAfter != "review-next" {
		t.Fatalf("review collection failed: %v", err)
	}
	if got.PullRequests[0].ID == got.PullRequests[0].Reviews[0].ID || got.PullRequests[0].Reviews[1].Author != nil {
		t.Fatal("review identity or deleted author lost")
	}
}
func TestCollectRejectsChangedViewerOrMissingCursor(t *testing.T) {
	first := fixtureEnvelope("101", `"pullRequests":`+fixtureConnection(`[]`, false, ""))
	missing := strings.Replace(fixtureEnvelope("100", `"pullRequests":`+fixtureConnection(`[]`, false, "")), `,"endCursor":null`, "", 1)
	for _, page := range []string{first, missing} {
		source := &fakeSource{pages: []string{page}}
		if _, err := Collect(context.Background(), source, Scope{Host: "github.com", Owner: "example", Repository: "app", Include: []string{"app"}}, "100"); err == nil {
			t.Fatal("incomplete or unauthorized PR page accepted")
		}
	}
}

func TestReviewRequestsAndUncollectedClosingIssuesAreExplicit(t *testing.T) {
	empty := fixtureConnection(`[]`, false, "")
	requests := fixtureConnection(`[{"id":"request_a","requestedReviewer":{"__typename":"User","id":"user_a","login":"reviewer"}}]`, false, "")
	rel := `"labels":` + empty + `,"assignees":` + empty + `,"reviews":` + empty + `,"reviewRequests":` + requests + `,"timelineItems":` + empty
	source := &fakeSource{pages: []string{fixtureEnvelope("100", `"pullRequests":`+fixtureConnection(`[`+fixturePR(rel)+`]`, false, ""))}}
	got, err := Collect(context.Background(), source, Scope{Host: "github.com", Owner: "example", Repository: "app", Include: []string{"app"}}, "100")
	if err != nil || len(got.PullRequests) != 1 {
		t.Fatalf("collection failed: %v", err)
	}
	pr := got.PullRequests[0]
	if len(pr.ReviewRequests) != 1 || pr.ReviewRequests[0].Reviewer == nil || pr.ReviewRequests[0].RequestedAt != nil || pr.ReviewRequests[0].TimeStatus != "not_collected" || len(pr.ClosingIssues) != 0 || pr.ClosingIssuesStatus != "not_collected" || pr.OutOfScopeClosingIssues != nil {
		t.Fatal("uncollected relation or request time was reported as known")
	}
}
func TestIncompleteReviewPageFailsCollection(t *testing.T) {
	review := `[{"id":"review_a","state":"APPROVED","createdAt":"2026-01-01T00:00:00Z","submittedAt":null}]`
	page := fixtureEnvelope("100", `"pullRequests":`+fixtureConnection(`[`+fixturePR(relations(fixtureConnection(review, false, "")))+`]`, false, ""))
	source := &fakeSource{pages: []string{page}}
	if _, err := Collect(context.Background(), source, Scope{Host: "github.com", Owner: "example", Repository: "app", Include: []string{"app"}}, "100"); err == nil {
		t.Fatal("review missing requested field accepted")
	}
}

func TestContradictoryStateAndTimesFail(t *testing.T) {
	reviews := fixtureConnection(`[]`, false, "")
	node := fixturePR(relations(reviews))
	for _, broken := range []string{strings.Replace(node, `"state":"MERGED"`, `"state":"OPEN"`, 1), strings.Replace(node, `"state":"MERGED"`, `"state":"CLOSED"`, 1), strings.Replace(node, `"updatedAt":"2026-01-02T00:00:00Z"`, `"updatedAt":"2025-01-01T00:00:00Z"`, 1)} {
		source := &fakeSource{pages: []string{fixtureEnvelope("100", `"pullRequests":`+fixtureConnection(`[`+broken+`]`, false, ""))}}
		if _, err := Collect(context.Background(), source, Scope{Host: "github.com", Owner: "example", Repository: "app", Include: []string{"app"}}, "100"); err == nil {
			t.Fatal("contradictory state or dates accepted")
		}
	}
}

func TestReviewSubmittedBeforeCreationIsInconsistent(t *testing.T) {
	review := `[{"id":"review_a","state":"APPROVED","createdAt":"2026-01-02T00:00:00Z","submittedAt":"2026-01-01T00:00:00Z","author":null}]`
	page := fixtureEnvelope("100", `"pullRequests":`+fixtureConnection(`[`+fixturePR(relations(fixtureConnection(review, false, "")))+`]`, false, ""))
	source := &fakeSource{pages: []string{page}}
	if _, err := Collect(context.Background(), source, Scope{Host: "github.com", Owner: "example", Repository: "app", Include: []string{"app"}}, "100"); err == nil {
		t.Fatal("review submitted before creation accepted")
	}
}

func TestReviewCreatedBeforePullRequestIsInconsistent(t *testing.T) {
	review := `[{"id":"review_a","state":"APPROVED","createdAt":"2025-12-31T23:59:59Z","submittedAt":"2026-01-01T01:00:00Z","author":null}]`
	page := fixtureEnvelope("100", `"pullRequests":`+fixtureConnection(`[`+fixturePR(relations(fixtureConnection(review, false, "")))+`]`, false, ""))
	source := &fakeSource{pages: []string{page}}
	got, err := Collect(context.Background(), source, Scope{Host: "github.com", Owner: "example", Repository: "app", Include: []string{"app"}}, "100")
	var sourceErr *Error
	if !errors.As(err, &sourceErr) || sourceErr.Code != "SOURCE_INCONSISTENT" || len(got.PullRequests) != 0 {
		t.Fatal("review created before its PR did not reject the snapshot")
	}
}

func TestRequestEventsPaginateAndReconcile(t *testing.T) {
	empty := fixtureConnection(`[]`, false, "")
	requests := fixtureConnection(`[{"id":"request_a","requestedReviewer":{"__typename":"User","id":"user_a","login":"reviewer"}}]`, false, "")
	event1 := fixtureConnection(`[{"__typename":"ReviewRequestedEvent","id":"event_a","createdAt":"2026-01-01T01:00:00Z","requestedReviewer":{"__typename":"User","id":"user_a","login":"reviewer"}}]`, true, "next-events")
	event2 := fixtureConnection(`[{"__typename":"ReviewRequestRemovedEvent","id":"event_b","createdAt":"2026-01-01T02:00:00Z","requestedReviewer":{"__typename":"User","id":"user_a","login":"reviewer"}},{"__typename":"ReviewRequestedEvent","id":"event_c","createdAt":"2026-01-01T03:00:00Z","requestedReviewer":{"__typename":"User","id":"user_a","login":"reviewer"}}]`, false, "")
	rel := func(events string) string {
		return `"labels":` + empty + `,"assignees":` + empty + `,"reviews":` + empty + `,"reviewRequests":` + requests + `,"timelineItems":` + events
	}
	first := fixtureEnvelope("100", `"pullRequests":`+fixtureConnection(`[`+fixturePR(rel(event1))+`]`, false, ""))
	more := fixtureEnvelope("100", `"pullRequest":{"id":"PR_node","number":10,`+rel(event2)+`}`)
	source := &fakeSource{pages: []string{first, more}}
	got, err := Collect(context.Background(), source, Scope{Host: "github.com", Owner: "example", Repository: "app", Include: []string{"app"}}, "100")
	if err != nil {
		t.Fatal(err)
	}
	pr := got.PullRequests[0]
	if source.calls[1].EventsAfter != "next-events" || len(pr.ReviewRequestEvents) != 3 || pr.ReviewRequests[0].TimeStatus != "not_collected" || pr.ReviewRequests[0].RequestedAt != nil {
		t.Fatal("timeline evidence lost")
	}
	for _, page := range []string{strings.Replace(more, `"databaseId":100`, `"databaseId":102`, 1), strings.Replace(more, event2, strings.Replace(event2, `,"endCursor":null`, "", 1), 1)} {
		src := &fakeSource{pages: []string{first, page}}
		if _, err := Collect(context.Background(), src, Scope{Host: "github.com", Owner: "example", Repository: "app", Include: []string{"app"}}, "100"); err == nil {
			t.Fatal("invalid event page accepted")
		}
	}
}

func TestRequestEventBeforePRFails(t *testing.T) {
	empty := fixtureConnection(`[]`, false, "")
	events := fixtureConnection(`[{"__typename":"ReviewRequestedEvent","id":"event_a","createdAt":"2025-01-01T00:00:00Z","requestedReviewer":null}]`, false, "")
	rel := `"labels":` + empty + `,"assignees":` + empty + `,"reviews":` + empty + `,"reviewRequests":` + empty + `,"timelineItems":` + events
	source := &fakeSource{pages: []string{fixtureEnvelope("100", `"pullRequests":`+fixtureConnection(`[`+fixturePR(rel)+`]`, false, ""))}}
	if _, err := Collect(context.Background(), source, Scope{Host: "github.com", Owner: "example", Repository: "app", Include: []string{"app"}}, "100"); err == nil {
		t.Fatal("event predating PR accepted")
	}
}

func TestDismissalEventsPreserveEvidenceAcrossPages(t *testing.T) {
	empty := fixtureConnection(`[]`, false, "")
	rel := func(events string) string {
		return `"labels":` + empty + `,"assignees":` + empty + `,"reviews":` + empty + `,"reviewRequests":` + empty + `,"timelineItems":` + events
	}
	firstEvents := fixtureConnection(`[{"__typename":"ReviewDismissedEvent","id":"dismiss_a","createdAt":"2026-01-01T04:00:00Z","previousReviewState":"CHANGES_REQUESTED","review":{"id":"review_a"}}]`, true, "next")
	moreEvents := fixtureConnection(`[{"__typename":"ReviewDismissedEvent","id":"dismiss_b","createdAt":"2026-01-01T05:00:00Z","previousReviewState":"APPROVED","review":null}]`, false, "")
	first := fixtureEnvelope("100", `"pullRequests":`+fixtureConnection(`[`+fixturePR(rel(firstEvents))+`]`, false, ""))
	more := fixtureEnvelope("100", `"pullRequest":{"id":"PR_node","number":10,`+rel(moreEvents)+`}`)
	collect := func(page string) (Snapshot, error) {
		return Collect(context.Background(), &fakeSource{pages: []string{first, page}}, Scope{Host: "github.com", Owner: "example", Repository: "app", Include: []string{"app"}}, "100")
	}
	got, err := collect(more)
	if err != nil {
		t.Fatal(err)
	}
	pr := got.PullRequests[0]
	if len(pr.ReviewDismissalEvents) != 2 || pr.ReviewDismissalHistoryStatus != "collected" || pr.ReviewDecisionTimeStatus != "not_collected" || pr.ReviewDismissalEvents[0].CreatedAt != "2026-01-01T04:00:00Z" || pr.ReviewDismissalEvents[0].ReviewID == nil || *pr.ReviewDismissalEvents[0].ReviewID != "review:review_a" || pr.ReviewDismissalEvents[1].ReviewID != nil {
		t.Fatal("dismissal evidence lost or decision time inferred")
	}
	for _, broken := range []string{
		strings.Replace(more, `"id":"dismiss_b"`, `"id":"dismiss_a"`, 1),
		strings.Replace(more, `"createdAt":"2026-01-01T05:00:00Z"`, `"createdAt":"invalid"`, 1),
		strings.Replace(more, `,"review":null`, "", 1),
	} {
		if _, err := collect(broken); err == nil {
			t.Fatal("invalid dismissal event accepted")
		}
	}
}
