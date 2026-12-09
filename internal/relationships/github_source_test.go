package relationships

import (
	"context"
	"fmt"
	"testing"

	"github.com/agentiswho/reportgen/internal/github"
)

type relationGraphFake struct {
	calls []github.IssueRelationshipRequest
	pages []string
}

func (f *relationGraphFake) Host() string { return "github.com" }
func (f *relationGraphFake) IssueRelationshipGraphQL(_ context.Context, req github.IssueRelationshipRequest) (github.Response, error) {
	f.calls = append(f.calls, req)
	return github.Response{Status: 200, Body: []byte(f.pages[len(f.calls)-1])}, nil
}
func graphFixture(relation string) string {
	return fmt.Sprintf(`{"viewer":{"databaseId":10},"repository":{"databaseId":20,"name":"repo","nameWithOwner":"owner/repo","owner":{"login":"owner"},"issue":{"databaseId":30,"number":4,%s}}}`, relation)
}
func sourceFixture(f *relationGraphFake) *GitHubSource {
	return &GitHubSource{Client: f, Host: "github.com", Owner: "owner", Repository: "repo", Principal: "10", Source: Reference{"20", "30"}, Number: 4, Targets: map[string]Reference{"31": {"20", "31"}, "32": {"21", "32"}}}
}
func TestGitHubSourceCollectsPagesWithoutFollowingTargets(t *testing.T) {
	f := &relationGraphFake{pages: []string{
		graphFixture(`"subIssues":{"pageInfo":{"hasNextPage":true,"endCursor":"next"},"nodes":[{"databaseId":31}]}`),
		graphFixture(`"subIssues":{"pageInfo":{"hasNextPage":false,"endCursor":null},"nodes":[{"databaseId":32}]}`),
	}}
	s := sourceFixture(f)
	obs, coverage, err := CollectPages(context.Background(), s, s.Source, Child)
	if err != nil || len(obs) != 2 || !coverage.Complete || obs[1].Target.RepositoryID != "21" {
		t.Fatalf("collection failed: %v", err)
	}
	if len(f.calls) != 2 || f.calls[1].After != "next" || f.calls[1].Repository != "repo" {
		t.Fatal("unexpected request")
	}
}
func TestGitHubSourceUnknownTargetKeepsKnownEdgesAndIncompleteCoverage(t *testing.T) {
	f := &relationGraphFake{pages: []string{
		graphFixture(`"subIssues":{"pageInfo":{"hasNextPage":true,"endCursor":"next"},"nodes":[{"databaseId":31},{"databaseId":987654}]}`),
		graphFixture(`"subIssues":{"pageInfo":{"hasNextPage":false,"endCursor":null},"nodes":[{"databaseId":32}]}`),
	}}
	s := sourceFixture(f)
	obs, coverage, err := CollectPages(context.Background(), s, s.Source, Child)
	if err != nil || len(obs) != 2 || obs[0].Target.IssueID != "31" || obs[1].Target.IssueID != "32" || coverage.Complete {
		t.Fatal("known target or incomplete coverage lost")
	}
}
func TestGitHubSourceRejectsIncompleteAndMismatchedData(t *testing.T) {
	for _, relation := range []string{
		`"subIssues":{"pageInfo":{"hasNextPage":true,"endCursor":""},"nodes":[{"databaseId":31}]}`,
		`"subIssues":{"pageInfo":{"hasNextPage":false},"nodes":[]}`,
		`"subIssues":{"pageInfo":{"hasNextPage":false,"endCursor":null},"nodes":[null]}`,
		`"subIssues":{"pageInfo":{"hasNextPage":false,"endCursor":null},"nodes":[{"databaseId":null}]}`,
	} {
		f := &relationGraphFake{pages: []string{graphFixture(relation)}}
		s := sourceFixture(f)
		if _, _, err := CollectPages(context.Background(), s, s.Source, Child); err == nil {
			t.Fatal("incomplete page accepted")
		}
	}
	f := &relationGraphFake{pages: []string{graphFixture(`"parent":null`)}}
	s := sourceFixture(f)
	s.Principal = "11"
	if _, _, err := CollectPages(context.Background(), s, s.Source, Parent); err == nil {
		t.Fatal("principal mismatch accepted")
	}
}
