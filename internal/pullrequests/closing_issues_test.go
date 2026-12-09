package pullrequests

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/agentiswho/reportgen/internal/github"
)

type closingSourceFixture struct {
	pages []string
	calls []github.ClosingIssuesRequest
}

func (*closingSourceFixture) Host() string { return "github.com" }
func (f *closingSourceFixture) ClosingIssuesGraphQL(_ context.Context, req github.ClosingIssuesRequest) (github.Response, error) {
	f.calls = append(f.calls, req)
	if len(f.calls) > len(f.pages) {
		return github.Response{}, fmt.Errorf("unexpected page")
	}
	return github.Response{Status: 200, Body: []byte(f.pages[len(f.calls)-1])}, nil
}
func closingPage(viewer, repo, pr, nodes string, next bool, after string) string {
	return `{"viewer":{"databaseId":` + viewer + `},"repository":{"databaseId":` + repo + `,"name":"app","nameWithOwner":"example/app","owner":{"login":"example"},"pullRequest":{"id":"` + pr + `","number":10,"closingIssuesReferences":` + fixtureConnection(nodes, next, after) + `}}}`
}
func TestClosingIssuesResolveOnlyVerifiedRetainedReferences(t *testing.T) {
	source := &closingSourceFixture{pages: []string{
		closingPage("100", "101", "PR_node", `[{"databaseId":201},{"databaseId":999}]`, true, "next"),
		closingPage("100", "101", "PR_node", `[{"databaseId":202}]`, false, ""),
	}}
	scope := Scope{Host: "github.com", Owner: "example", Repository: "app", Include: []string{"app"}}
	retained := []IssueReference{{ID: "201", Number: 1, RepositoryID: "101", Owner: "example", Repository: "app"}, {ID: "202", Number: 2, RepositoryID: "101", Owner: "example", Repository: "app"}}
	got, err := CollectClosingIssues(context.Background(), source, scope, "100", "101", 10, "pr:PR_node", retained)
	if err != nil || len(got.Issues) != 2 || got.Issues[0].ID != "201" || got.Issues[1].ID != "202" || !got.Unresolved || len(source.calls) != 2 || source.calls[1].After != "next" {
		t.Fatalf("unexpected result: %#v %v", got, err)
	}
}
func TestClosingIssuesRejectIdentityChangeAndBrokenPages(t *testing.T) {
	first := closingPage("100", "101", "PR_node", `[{"databaseId":201}]`, true, "next")
	second := closingPage("100", "101", "PR_node", `[{"databaseId":202}]`, false, "")
	for _, page := range []string{strings.Replace(second, `"databaseId":100`, `"databaseId":999`, 1), strings.Replace(second, `"databaseId":101`, `"databaseId":999`, 1), strings.Replace(second, `"id":"PR_node"`, `"id":"other"`, 1), strings.Replace(second, `"databaseId":202`, `"databaseId":201`, 1), strings.Replace(second, `,"endCursor":null`, "", 1)} {
		source := &closingSourceFixture{pages: []string{first, page}}
		got, err := CollectClosingIssues(context.Background(), source, Scope{Host: "github.com", Owner: "example", Repository: "app", Include: []string{"app"}}, "100", "101", 10, "pr:PR_node", nil)
		if err == nil || len(got.Issues) != 0 || got.Unresolved {
			t.Fatal("invalid page returned evidence")
		}
	}
}
func TestClosingIssuesRejectUnpermittedRetainedReferenceBeforeRequest(t *testing.T) {
	source := &closingSourceFixture{}
	scope := Scope{Host: "github.com", Owner: "example", Repository: "app", Include: []string{"app"}}
	_, err := CollectClosingIssues(context.Background(), source, scope, "100", "101", 10, "pr:PR_node", []IssueReference{{ID: "201", Number: 1, RepositoryID: "102", Owner: "other", Repository: "secret"}})
	if err == nil || len(source.calls) != 0 {
		t.Fatal("unpermitted retained reference accepted")
	}
}

func TestClosingIssuesRejectContradictoryRetainedIdentitiesBeforeRequest(t *testing.T) {
	scope := Scope{Host: "github.com", Owner: "example", Repository: "app", Include: []string{"app", "other"}}
	base := IssueReference{ID: "201", Number: 1, RepositoryID: "102", Owner: "example", Repository: "other"}
	cases := []IssueReference{
		{ID: "202", Number: 2, RepositoryID: "103", Owner: "example", Repository: "OTHER"},
		{ID: "202", Number: 2, RepositoryID: "102", Owner: "example", Repository: "app"},
		{ID: "202", Number: 1, RepositoryID: "102", Owner: "example", Repository: "other"},
	}
	if strconv.IntSize == 64 {
		large := uint64(2147483648)
		cases = append(cases, IssueReference{ID: "202", Number: int(large), RepositoryID: "102", Owner: "example", Repository: "other"})
	}
	for _, other := range cases {
		source := &closingSourceFixture{}
		got, err := CollectClosingIssues(context.Background(), source, scope, "100", "101", 10, "pr:PR_node", []IssueReference{base, other})
		if err == nil || len(source.calls) != 0 || got.Issues != nil {
			t.Fatal("contradictory retained identity accepted")
		}
	}
}

func TestClosingIssuesAllowsSameIssueNumberInDifferentRepositories(t *testing.T) {
	source := &closingSourceFixture{pages: []string{closingPage("100", "101", "PR_node", `[{"databaseId":201},{"databaseId":202}]`, false, "")}}
	scope := Scope{Host: "github.com", Owner: "example", Repository: "app", Include: []string{"app", "other"}}
	retained := []IssueReference{{ID: "201", Number: 1, RepositoryID: "101", Owner: "example", Repository: "app"}, {ID: "202", Number: 1, RepositoryID: "102", Owner: "example", Repository: "other"}}
	got, err := CollectClosingIssues(context.Background(), source, scope, "100", "101", 10, "pr:PR_node", retained)
	if err != nil || len(got.Issues) != 2 || got.Unresolved || len(source.calls) != 1 {
		t.Fatal("distinct repository issues were not retained", err)
	}
}

func TestClosingIssuesCancellationDoesNotReturnPartialEvidence(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	source := &closingSourceFixture{pages: []string{closingPage("100", "101", "PR_node", `[{"databaseId":201}]`, false, "")}}
	got, err := CollectClosingIssues(ctx, source, Scope{Host: "github.com", Owner: "example", Repository: "app", Include: []string{"app"}}, "100", "101", 10, "pr:PR_node", nil)
	if err != context.Canceled || len(got.Issues) != 0 || got.Unresolved || len(source.calls) != 0 {
		t.Fatal("cancelled call returned evidence")
	}
}

type closingErrorSource struct{}

func (*closingErrorSource) Host() string { return "github.com" }
func (*closingErrorSource) ClosingIssuesGraphQL(context.Context, github.ClosingIssuesRequest) (github.Response, error) {
	return github.Response{}, fmt.Errorf("synthetic confidential target marker")
}
func TestClosingIssuesDoesNotDiscloseSourceErrors(t *testing.T) {
	got, err := CollectClosingIssues(context.Background(), &closingErrorSource{}, Scope{Host: "github.com", Owner: "example", Repository: "app", Include: []string{"app"}}, "100", "101", 10, "pr:PR_node", nil)
	if err == nil || err.Error() != "SOURCE_INCOMPLETE" || len(got.Issues) != 0 || got.Unresolved {
		t.Fatal("source error was not sanitized")
	}
}
