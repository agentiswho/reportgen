package relationships

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/agentiswho/reportgen/internal/github"
)

type relationGraphFake struct {
	calls    []github.IssueRelationshipRequest
	pages    []string
	err      error
	response github.Response
}

type relationGraphPermissionLost struct{ calls int }

func (f *relationGraphPermissionLost) Host() string { return "github.com" }
func (f *relationGraphPermissionLost) IssueRelationshipGraphQL(_ context.Context, req github.IssueRelationshipRequest) (github.Response, error) {
	f.calls++
	if f.calls == 1 && req.After == "" {
		return github.Response{Status: 200, Body: []byte(graphFixture(`"subIssues":{"pageInfo":{"hasNextPage":true,"endCursor":"next"},"nodes":[{"databaseId":31}]}`))}, nil
	}
	if f.calls == 2 && req.After == "next" {
		return github.Response{Status: 200, Partial: true, Body: []byte(graphFixture(`"subIssues":null`)), GraphQLErrors: []github.GraphQLError{{Type: "FORBIDDEN", Path: []string{"repository", "issue", "subIssues"}}}}, &github.Error{Code: "GH_PARTIAL"}
	}
	return github.Response{}, errors.New("unexpected request")
}

func TestGitHubSourceKeepsPriorPagesWhenPermissionIsLost(t *testing.T) {
	f := &relationGraphPermissionLost{}
	s := sourceFixture(&relationGraphFake{})
	s.Client = f
	obs, coverage, err := CollectPages(context.Background(), s, s.Source, Child)
	if err != nil || len(obs) != 1 || obs[0].Target.IssueID != "31" || coverage.Capability != "permission_denied" || coverage.Complete || f.calls != 2 {
		t.Fatal("partial evidence lost")
	}
}

func (f *relationGraphFake) Host() string { return "github.com" }
func (f *relationGraphFake) IssueRelationshipGraphQL(_ context.Context, req github.IssueRelationshipRequest) (github.Response, error) {
	f.calls = append(f.calls, req)
	if f.err != nil {
		return f.response, f.err
	}
	return github.Response{Status: 200, Body: []byte(f.pages[len(f.calls)-1])}, nil
}

func TestGitHubSourceUnsupportedIsSpecificToRequestedField(t *testing.T) {
	for _, tc := range []struct {
		field   string
		partial bool
		want    error
	}{
		{"parent", false, ErrRelationshipUnsupported},
		{"blocking", false, ErrInvalid},
		{"parent", true, ErrInvalid},
	} {
		f := &relationGraphFake{err: &github.Error{Code: "GH_REQUEST_FAILED"}, response: github.Response{Status: 200, Partial: tc.partial, GraphQLErrors: []github.GraphQLError{{Type: "RELATIONSHIP_FIELD_UNSUPPORTED:" + tc.field}}}}
		s := sourceFixture(f)
		_, _, err := CollectPages(context.Background(), s, s.Source, Parent)
		if err != tc.want {
			t.Fatal("incorrect unsupported classification")
		}
	}
}

func TestGitHubSourcePartialPermissionRequiresVerifiedSource(t *testing.T) {
	for _, tc := range []struct {
		name, principal, relation string
		path                      []string
		want                      string
	}{
		{"verified denial", "10", `"parent":null`, []string{"repository", "issue", "parent"}, "permission_denied"},
		{"wrong principal", "11", `"parent":null`, []string{"repository", "issue", "parent"}, ""},
		{"wrong field", "10", `"parent":null`, []string{"repository", "issue", "blocking"}, ""},
		{"data alongside denial", "10", `"parent":{"databaseId":31}`, []string{"repository", "issue", "parent"}, ""},
		{"missing field", "10", `"other":null`, []string{"repository", "issue", "parent"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &relationGraphFake{err: &github.Error{Code: "GH_PARTIAL"}, response: github.Response{Status: 200, Partial: true, Body: []byte(graphFixture(tc.relation)), GraphQLErrors: []github.GraphQLError{{Type: "FORBIDDEN", Path: tc.path}}}}
			s := sourceFixture(f)
			s.Principal = tc.principal
			obs, coverage, err := CollectPages(context.Background(), s, s.Source, Parent)
			if tc.want == "" {
				if err == nil {
					t.Fatal("invalid denial accepted")
				}
				return
			}
			if err != nil || len(obs) != 0 || coverage.Capability != tc.want || coverage.Complete {
				t.Fatal("verified denial lost")
			}
		})
	}
}

func TestGitHubSourcePartialPermissionRejectsMixedErrors(t *testing.T) {
	response := github.Response{Status: 200, Partial: true, Body: []byte(graphFixture(`"subIssues":null`)), GraphQLErrors: []github.GraphQLError{{Type: "FORBIDDEN", Path: []string{"repository", "issue", "subIssues"}}, {Type: "UNKNOWN"}}}
	f := &relationGraphFake{err: &github.Error{Code: "GH_PARTIAL"}, response: response}
	s := sourceFixture(f)
	if _, err := s.RelationshipPage(context.Background(), s.Source, Child, ""); err == nil {
		t.Fatal("mixed errors accepted")
	}
	f.response.GraphQLErrors = f.response.GraphQLErrors[:1]
	page, err := s.RelationshipPage(context.Background(), s.Source, Child, "next")
	if err != nil || page.Capability != "permission_denied" || page.Complete {
		t.Fatal("verified later-page denial lost")
	}
}

func TestGitHubSourceClassifiesTransportFailureWithoutLeakingMessages(t *testing.T) {
	for _, code := range []string{"GH_AUTH_REQUIRED", "GH_PERMISSION_DENIED", "GH_RATE_LIMITED", "GH_DISABLED"} {
		f := &relationGraphFake{err: &github.Error{Code: code}}
		s := sourceFixture(f)
		_, _, err := CollectPages(context.Background(), s, s.Source, Parent)
		var got *github.Error
		if !errors.As(err, &got) || got.Code != code {
			t.Fatal("transport classification lost")
		}
	}
	f := &relationGraphFake{err: errors.New("synthetic private detail")}
	s := sourceFixture(f)
	_, _, err := CollectPages(context.Background(), s, s.Source, Parent)
	if err != ErrInvalid {
		t.Fatal("untrusted error escaped")
	}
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
