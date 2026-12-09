package issues

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/agentiswho/reportgen/internal/github"
)

type fakeVerified struct {
	responses []string
	requests  []github.IssueGraphQLRequest
}

func (f *fakeVerified) Host() string { return "github.com" }
func (f *fakeVerified) IssueGraphQL(_ context.Context, req github.IssueGraphQLRequest) (github.Response, error) {
	f.requests = append(f.requests, req)
	i := len(f.requests) - 1
	if i >= len(f.responses) {
		return github.Response{}, fmt.Errorf("unexpected request")
	}
	return github.Response{Status: 200, Body: []byte(f.responses[i])}, nil
}
func graphFixture(viewer, repository, issues string) string {
	return `{"viewer":{"databaseId":` + viewer + `},"repository":{"databaseId":101,"name":"` + repository + `","nameWithOwner":"example/` + repository + `","owner":{"login":"example"},` + issues + `}}`
}
func issueNode(number int, labels string) string {
	return fmt.Sprintf(`{"databaseId":%d,"number":%d,"title":"Example","state":"OPEN","stateReason":null,"createdAt":"2026-01-01T00:00:00Z","updatedAt":"2026-01-02T00:00:00Z","closedAt":null,"issueType":null,"milestone":null,"labels":%s,"assignees":{"nodes":[],"pageInfo":{"hasNextPage":false,"endCursor":null}}}`, number, number, labels)
}

const labelsPage1 = `{"nodes":[{"id":"label_a","name":"first","color":"abcdef"}],"pageInfo":{"hasNextPage":true,"endCursor":"labels-next"}}`
const labelsPage2 = `{"nodes":[{"id":"label_b","name":"second","color":"123456"}],"pageInfo":{"hasNextPage":false,"endCursor":null}}`

func TestVerifiedCollectionChecksEachPageAndRelation(t *testing.T) {
	first := graphFixture("100", "app", `"issues":{"nodes":[`+issueNode(1, labelsPage1)+`],"pageInfo":{"hasNextPage":true,"endCursor":"page-next"}}`)
	rel := graphFixture("100", "app", `"issue":{"databaseId":1,"number":1,"labels":`+labelsPage2+`,"assignees":{"nodes":[],"pageInfo":{"hasNextPage":false,"endCursor":null}}}`)
	second := graphFixture("100", "app", `"issues":{"nodes":[],"pageInfo":{"hasNextPage":false,"endCursor":null}}`)
	source := &fakeVerified{responses: []string{first, rel, second}}
	got, err := CollectVerified(context.Background(), source, Scope{Host: "github.com", Owner: "example", Repository: "app"}, "100")
	if err != nil || len(got.Issues) != 1 || len(got.Issues[0].Labels) != 2 || len(source.requests) != 3 || source.requests[1].LabelsAfter != "labels-next" || source.requests[2].After != "page-next" {
		t.Fatalf("verified pagination failed: %v", err)
	}
	if got.Issues[0].Labels[0].ID != "node:label_a" || got.Issues[0].Labels[1].ID != "node:label_b" {
		t.Fatal("stable label IDs missing")
	}
}
func TestVerifiedCollectionRejectsChangingPrincipalOrRepository(t *testing.T) {
	initial := graphFixture("100", "app", `"issues":{"nodes":[`+issueNode(1, `{"nodes":[],"pageInfo":{"hasNextPage":false,"endCursor":null}}`)+`],"pageInfo":{"hasNextPage":true,"endCursor":"page-next"}}`)
	for _, next := range []string{graphFixture("101", "app", `"issues":{"nodes":[],"pageInfo":{"hasNextPage":false,"endCursor":null}}`), graphFixture("100", "other", `"issues":{"nodes":[],"pageInfo":{"hasNextPage":false,"endCursor":null}}`), strings.Replace(initial, `"viewer":{"databaseId":100}`, `"viewer":null`, 1)} {
		source := &fakeVerified{responses: []string{initial, next}}
		if _, err := CollectVerified(context.Background(), source, Scope{Host: "github.com", Owner: "example", Repository: "app"}, "100"); err == nil {
			t.Fatal("changed or missing source identity accepted")
		}
	}
}

func TestVerifiedCollectionBindsRepositoryBeforeNextPage(t *testing.T) {
	first := graphFixture("100", "app", `"issues":{"nodes":[`+issueNode(1, `{"nodes":[],"pageInfo":{"hasNextPage":false,"endCursor":null}}`)+`],"pageInfo":{"hasNextPage":true,"endCursor":"next"}}`)
	first = strings.Replace(first, `"repository":{"databaseId":101`, `"repository":{"databaseId":102`, 1)
	for _, incremental := range []bool{false, true} {
		source := &fakeVerified{responses: []string{first, first}}
		scope := Scope{Host: "github.com", Owner: "example", Repository: "app"}
		var err error
		if incremental {
			_, err = CollectVerifiedSinceRepository(context.Background(), source, scope, "100", "101", time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
		} else {
			_, err = CollectVerifiedRepository(context.Background(), source, scope, "100", "101")
		}
		if problem, ok := err.(*Error); !ok || problem.Code != "SOURCE_SCOPE_MISMATCH" || len(source.requests) != 1 {
			t.Fatal("mismatched repository was not rejected on its first page", err)
		}
	}
	source := &fakeVerified{}
	if _, err := CollectVerifiedRepository(context.Background(), source, Scope{Host: "github.com", Owner: "example", Repository: "app"}, "100", "invalid"); err == nil || len(source.requests) != 0 {
		t.Fatal("invalid expected repository ID reached network", err)
	}
}
func TestVerifiedCollectionRejectsIncompleteRelationsAndMissingBody(t *testing.T) {
	node := issueNode(1, labelsPage1)
	page := graphFixture("100", "app", `"issues":{"nodes":[`+node+`],"pageInfo":{"hasNextPage":false,"endCursor":null}}`)
	source := &fakeVerified{responses: []string{page}}
	if _, err := CollectVerified(context.Background(), source, Scope{Host: "github.com", Owner: "example", Repository: "app", IncludeBodies: true}, "100"); err == nil {
		t.Fatal("missing data accepted")
	}
	malformed := strings.Replace(page, `"hasNextPage":true`, `"hasNextPage":null`, 1)
	source = &fakeVerified{responses: []string{malformed}}
	if _, err := CollectVerified(context.Background(), source, Scope{Host: "github.com", Owner: "example", Repository: "app"}, "100"); err == nil {
		t.Fatal("incomplete cursor accepted")
	}
}

func TestVerifiedCollectionRejectsOmittedRelationFields(t *testing.T) {
	node := issueNode(1, labelsPage1)
	page := graphFixture("100", "app", `"issues":{"nodes":[`+node+`],"pageInfo":{"hasNextPage":false,"endCursor":null}}`)
	for _, broken := range []string{
		strings.Replace(page, `,"color":"abcdef"`, "", 1),
		strings.Replace(page, `,"endCursor":null`, "", 2),
		strings.Replace(page, `"milestone":null`, `"milestone":{"id":"milestone_a","number":1,"title":"Release","openIssueCount":1}`, 1),
		strings.Replace(page, `"milestone":null`, `"milestone":{"id":"milestone_a","number":1,"title":"Release","openIssueCount":null,"closedIssueCount":2}`, 1),
	} {
		source := &fakeVerified{responses: []string{broken}}
		if _, err := CollectVerified(context.Background(), source, Scope{Host: "github.com", Owner: "example", Repository: "app"}, "100"); err == nil {
			t.Fatal("omitted selected field accepted")
		}
	}
}
func TestExplicitIssueTypeFallback(t *testing.T) {
	issue := Issue{Labels: []Label{{ID: "1", Name: "bug"}}, TypeStatus: "unknown"}
	if err := ApplyTypeFallback(&issue, nil); err != nil || issue.MappedType != nil {
		t.Fatal("type inferred without mapping")
	}
	if err := ApplyTypeFallback(&issue, map[string]string{"bug": "defect"}); err != nil || issue.MappedType == nil || *issue.MappedType != "defect" || issue.Type != nil || issue.TypeStatus != "unknown" {
		t.Fatal("explicit mapping did not preserve raw type")
	}
	issue.Labels = append(issue.Labels, Label{ID: "2", Name: "feature"})
	if err := ApplyTypeFallback(&issue, map[string]string{"bug": "defect", "feature": "feature"}); err == nil {
		t.Fatal("ambiguous mapping accepted")
	}
}

func TestVerifiedRejectsEmptyProgressAndRepeatedIssues(t *testing.T) {
	scope := Scope{Host: "github.com", Owner: "example", Repository: "app"}
	emptyProgress := graphFixture("100", "app", `"issues":{"nodes":[],"pageInfo":{"hasNextPage":true,"endCursor":"next"}}`)
	source := &fakeVerified{responses: []string{emptyProgress}}
	if _, err := CollectVerified(context.Background(), source, scope, "100"); err == nil {
		t.Fatal("empty advancing issue page accepted")
	}
	labels := `{"nodes":[],"pageInfo":{"hasNextPage":true,"endCursor":"next-label"}}`
	badRelation := graphFixture("100", "app", `"issues":{"nodes":[`+issueNode(1, labels)+`],"pageInfo":{"hasNextPage":false,"endCursor":null}}`)
	source = &fakeVerified{responses: []string{badRelation}}
	if _, err := CollectVerified(context.Background(), source, scope, "100"); err == nil {
		t.Fatal("empty advancing relation page accepted")
	}
	labels = `{"nodes":[],"pageInfo":{"hasNextPage":false,"endCursor":null}}`
	node := issueNode(1, labels)
	first := graphFixture("100", "app", `"issues":{"nodes":[`+node+`],"pageInfo":{"hasNextPage":true,"endCursor":"next"}}`)
	second := graphFixture("100", "app", `"issues":{"nodes":[`+node+`],"pageInfo":{"hasNextPage":false,"endCursor":null}}`)
	source = &fakeVerified{responses: []string{first, second}}
	if _, err := CollectVerified(context.Background(), source, scope, "100"); err == nil {
		t.Fatal("repeated issue page accepted")
	}
}

type failedVerified struct {
	response github.Response
	err      error
}

func (f failedVerified) Host() string { return "github.com" }
func (f failedVerified) IssueGraphQL(context.Context, github.IssueGraphQLRequest) (github.Response, error) {
	return f.response, f.err
}
func TestVerifiedReportsUnsupportedIssueType(t *testing.T) {
	source := failedVerified{response: github.Response{GraphQLErrors: []github.GraphQLError{{Type: "ISSUE_TYPE_UNSUPPORTED"}}}, err: fmt.Errorf("synthetic failure")}
	_, err := CollectVerified(context.Background(), source, Scope{Host: "github.com", Owner: "example", Repository: "app"}, "100")
	if problem, ok := err.(*Error); !ok || problem.Code != "SOURCE_ISSUE_TYPE_UNSUPPORTED" {
		t.Fatal("unsupported type was not explicit")
	}
}

type retryVerified struct {
	problem  github.GraphQLError
	partial  string
	body     string
	requests []github.IssueGraphQLRequest
}

func (f *retryVerified) Host() string { return "github.com" }
func (f *retryVerified) IssueGraphQL(_ context.Context, req github.IssueGraphQLRequest) (github.Response, error) {
	f.requests = append(f.requests, req)
	if len(f.requests) == 1 {
		return github.Response{Status: 200, Partial: true, Body: []byte(f.partial), GraphQLErrors: []github.GraphQLError{f.problem}}, fmt.Errorf("synthetic failure")
	}
	return github.Response{Status: 200, Body: []byte(f.body)}, nil
}
func TestVerifiedRetriesAfterBoundPermissionFailure(t *testing.T) {
	labels := `{"nodes":[{"id":"label_a","name":"bug","color":"abcdef"}],"pageInfo":{"hasNextPage":false,"endCursor":null}}`
	node := strings.Replace(issueNode(1, labels), `,"issueType":null`, "", 1)
	page := graphFixture("100", "app", `"issues":{"nodes":[`+node+`],"pageInfo":{"hasNextPage":false,"endCursor":null}}`)
	problem := github.GraphQLError{Type: "FORBIDDEN", Path: []string{"repository", "issues", "nodes", "*", "issueType"}}
	source := &retryVerified{problem: problem, partial: page, body: page}
	scope := Scope{Host: "github.com", Owner: "example", Repository: "app", TypeFallback: map[string]string{"bug": "defect"}}
	result, err := CollectVerified(context.Background(), source, scope, "100")
	if err != nil || len(result.Issues) != 1 || result.TypeCapability != "permission_denied" || result.Issues[0].TypeStatus != "unknown" || result.Issues[0].MappedType == nil || *result.Issues[0].MappedType != "defect" || len(source.requests) != 2 || !source.requests[1].ExcludeType {
		t.Fatal("permission retry did not preserve evidence")
	}
	source = &retryVerified{problem: problem, partial: page, body: page}
	delta, err := CollectVerifiedSince(context.Background(), source, scope, "100", time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC))
	if err != nil || len(delta.Issues) != 1 || len(source.requests) != 2 || source.requests[0].Since != delta.Since || source.requests[1].Since != delta.Since || !source.requests[1].ExcludeType {
		t.Fatal("permission retry changed incremental scope", err)
	}
	for _, tc := range []struct{ partial, body string }{
		{strings.Replace(page, `"databaseId":100`, `"databaseId":101`, 1), page},
		{page, strings.Replace(page, `"databaseId":100`, `"databaseId":101`, 1)},
		{page, strings.Replace(page, `"databaseId":101`, `"databaseId":102`, 1)},
	} {
		source = &retryVerified{problem: problem, partial: tc.partial, body: tc.body}
		if _, err := CollectVerified(context.Background(), source, scope, "100"); err == nil {
			t.Fatal("permission retry accepted changed identity")
		}
	}
}
func TestVerifiedRejectsNullGraphQLBody(t *testing.T) {
	labels := `{"nodes":[],"pageInfo":{"hasNextPage":false,"endCursor":null}}`
	node := strings.Replace(issueNode(1, labels), `"milestone":null`, `"milestone":null,"body":null`, 1)
	page := graphFixture("100", "app", `"issues":{"nodes":[`+node+`],"pageInfo":{"hasNextPage":false,"endCursor":null}}`)
	source := &fakeVerified{responses: []string{page}}
	if _, err := CollectVerified(context.Background(), source, Scope{Host: "github.com", Owner: "example", Repository: "app", IncludeBodies: true}, "100"); err == nil {
		t.Fatal("null GraphQL body accepted")
	}
}

func TestVerifiedRejectsMixedTypeAndUnrelatedErrors(t *testing.T) {
	problem := github.GraphQLError{Type: "FORBIDDEN", Path: []string{"repository", "issues", "nodes", "*", "issueType"}}
	partial := graphFixture("100", "app", `"issues":{"nodes":[],"pageInfo":{"hasNextPage":false,"endCursor":null}}`)
	source := failedVerified{response: github.Response{Status: 200, Partial: true, Body: []byte(partial), GraphQLErrors: []github.GraphQLError{problem, {Type: "RATE_LIMITED"}}}, err: fmt.Errorf("synthetic failure")}
	if _, err := CollectVerified(context.Background(), source, Scope{Host: "github.com", Owner: "example", Repository: "app"}, "100"); err == nil {
		t.Fatal("unrelated partial error was discarded")
	}
}

func TestVerifiedIncrementalCollectionRetainsSinceAcrossPages(t *testing.T) {
	initial := graphFixture("100", "app", `"issues":{"nodes":[`+issueNode(1, labelsPage1)+`],"pageInfo":{"hasNextPage":true,"endCursor":"next-page"}}`)
	related := graphFixture("100", "app", `"issue":{"databaseId":1,"number":1,"labels":`+labelsPage2+`,"assignees":{"nodes":[],"pageInfo":{"hasNextPage":false,"endCursor":null}}}`)
	last := graphFixture("100", "app", `"issues":{"nodes":[],"pageInfo":{"hasNextPage":false,"endCursor":null}}`)
	source := &fakeVerified{responses: []string{initial, related, last}}
	since := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	delta, err := CollectVerifiedSince(context.Background(), source, Scope{Host: "github.com", Owner: "example", Repository: "app"}, "100", since)
	if err != nil || len(delta.Issues) != 1 || delta.Since != "2026-01-02T00:00:00Z" || delta.Repository.ID != "101" || delta.Status != "pages_complete" || delta.Consistency != "non_atomic" {
		t.Fatal("incremental observation lost", err)
	}
	if len(source.requests) != 3 || source.requests[0].Since != delta.Since || source.requests[1].Since != "" || source.requests[2].Since != delta.Since {
		t.Fatal("since or relation scope was not preserved")
	}
	old := graphFixture("100", "app", `"issues":{"nodes":[`+issueNode(1, `{"nodes":[],"pageInfo":{"hasNextPage":false,"endCursor":null}}`)+`],"pageInfo":{"hasNextPage":false,"endCursor":null}}`)
	if got, err := CollectVerifiedSince(context.Background(), &fakeVerified{responses: []string{old}}, Scope{Host: "github.com", Owner: "example", Repository: "app"}, "100", since.Add(time.Nanosecond)); err == nil || len(got.Issues) != 0 {
		t.Fatal("older source result accepted")
	}
	if _, err := CollectVerifiedSince(context.Background(), &fakeVerified{}, Scope{Host: "github.com", Owner: "example", Repository: "app"}, "100", time.Time{}); err == nil {
		t.Fatal("zero lower bound accepted")
	}
}
