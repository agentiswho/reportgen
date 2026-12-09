//go:build linux

package github

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCommentGraphQLDisabledAndOutOfScopeNeverExecute(t *testing.T) {
	cases := []struct {
		config  Config
		request CommentGraphQLRequest
		want    string
	}{
		{Config{Host: "github.com", Owner: "example", Include: []string{"app"}}, CommentGraphQLRequest{Owner: "example", Repository: "app", IssueNumber: 5}, "GH_DISABLED"},
		{Config{Host: "github.com", Owner: "example", Include: []string{"app"}, AllowComments: true, CommentIssues: map[string][]int{"app": {5}}}, CommentGraphQLRequest{Owner: "example", Repository: "app", IssueNumber: 5}, "GH_COMMENT_PRIVACY_UNVERIFIED"},
		{Config{Host: "github.com", Owner: "example", Include: []string{"app"}, AllowComments: true, AllowPrivateComments: true, CommentIssues: map[string][]int{"app": {5}}}, CommentGraphQLRequest{Owner: "other", Repository: "app", IssueNumber: 5}, "GH_SCOPE_DENIED"},
		{Config{Host: "github.com", Owner: "example", Include: []string{"app"}, AllowComments: true, AllowPrivateComments: true, CommentIssues: map[string][]int{"app": {5}}}, CommentGraphQLRequest{Owner: "example", Repository: "other", IssueNumber: 5}, "GH_SCOPE_DENIED"},
		{Config{Host: "github.com", Owner: "example", Include: []string{"app"}, AllowComments: true, AllowPrivateComments: true, CommentIssues: map[string][]int{"app": {5}}}, CommentGraphQLRequest{Owner: "example", Repository: "app", IssueNumber: 6}, "GH_SCOPE_DENIED"},
		{Config{Host: "github.com", Owner: "example", Include: []string{"app"}, AllowComments: true, AllowPrivateComments: true, CommentIssues: map[string][]int{"app": {5}}}, CommentGraphQLRequest{Owner: "example", Repository: "app", IssueNumber: 5, After: "invalid\n"}, "GH_SCOPE_DENIED"},
		{Config{Host: "github.com", Owner: "example", Include: []string{"app"}, AllowComments: true, AllowPrivateComments: true, CommentIssues: map[string][]int{"app": {5}}}, CommentGraphQLRequest{Owner: "example", Repository: "app", IssueNumber: 5, After: strings.Repeat("a", 2049)}, "GH_SCOPE_DENIED"},
		{Config{Host: "github.com", Owner: "example", Include: []string{"app"}, AllowComments: true, AllowPrivateComments: true, CommentIssues: map[string][]int{"app": {5}}}, CommentGraphQLRequest{Owner: "example", Repository: "app", IssueNumber: 5, After: string([]byte{0xff})}, "GH_SCOPE_DENIED"},
		{Config{Host: "github.com", Owner: "example", Include: []string{"app"}, AllowComments: true, AllowPrivateComments: true, CommentIssues: map[string][]int{"app": {5}}}, CommentGraphQLRequest{Owner: "example", Repository: "app", IssueNumber: 0}, "GH_SCOPE_DENIED"},
	}
	for _, tc := range cases {
		c, err := newTestClient(tc.config)
		if err != nil {
			t.Fatal(err)
		}
		marker := filepath.Join(t.TempDir(), "called")
		t.Setenv("REPORTGEN_FAKE_MARKER", marker)
		c.gh = fakeGH(t, `printf called > "$REPORTGEN_FAKE_MARKER"; printf 'HTTP/2.0 200 OK\r\n\r\n{"data":{}}'`)
		_, err = c.CommentGraphQL(context.Background(), tc.request)
		if code(err) != tc.want {
			t.Fatalf("got %s, want %s", code(err), tc.want)
		}
		if _, err := os.Stat(marker); !os.IsNotExist(err) {
			t.Fatal("denied request executed gh")
		}
	}
}

func TestCommentGraphQLNeverExecutesWithoutPublicOnlyGuarantee(t *testing.T) {
	for _, privateFlag := range []bool{false, true} {
		c, err := newTestClient(Config{Host: "github.com", Owner: "example", Include: []string{"app"}, AllowComments: true, AllowPrivateComments: privateFlag, CommentIssues: map[string][]int{"app": {5}}})
		if err != nil {
			t.Fatal(err)
		}
		marker := filepath.Join(t.TempDir(), "called")
		t.Setenv("REPORTGEN_FAKE_MARKER", marker)
		c.gh = fakeGH(t, `printf called > "$REPORTGEN_FAKE_MARKER"; printf 'HTTP/2.0 200 OK\r\n\r\n{"data":{}}'`)
		_, err = c.CommentGraphQL(context.Background(), CommentGraphQLRequest{Owner: "example", Repository: "app", IssueNumber: 5})
		if code(err) != "GH_COMMENT_PRIVACY_UNVERIFIED" {
			t.Fatalf("private flag %v: %v", privateFlag, err)
		}
		if _, err := os.Stat(marker); !os.IsNotExist(err) {
			t.Fatal("comment request invoked gh without a public-only guarantee")
		}
	}
}

func TestCommentGraphQLQueryRetainsIdentityAndPaginationFields(t *testing.T) {
	for _, field := range []string{"viewer{databaseId}", "repository(owner:$owner,name:$repository)", "issue(number:$number)", "comments(first:100,after:$after)", "pageInfo{hasNextPage endCursor}", "databaseId body createdAt updatedAt"} {
		if !strings.Contains(commentPageQuery, field) {
			t.Fatalf("missing required field %s", field)
		}
	}
}

func TestCommentGraphQLDoesNotReadUnverifiedErrorResponse(t *testing.T) {
	c, err := newTestClient(Config{Host: "github.com", Owner: "example", Include: []string{"app"}, AllowComments: true, AllowPrivateComments: true, CommentIssues: map[string][]int{"app": {5}}})
	if err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(t.TempDir(), "called")
	t.Setenv("REPORTGEN_FAKE_MARKER", marker)
	c.gh = fakeGH(t, `printf called > "$REPORTGEN_FAKE_MARKER"; printf 'HTTP/2.0 200 OK\r\n\r\n{"errors":[{"message":"synthetic confidential error"}]}'`)
	response, err := c.CommentGraphQL(context.Background(), CommentGraphQLRequest{Owner: "example", Repository: "app", IssueNumber: 5})
	if code(err) != "GH_COMMENT_PRIVACY_UNVERIFIED" || len(response.Body) != 0 {
		t.Fatal("unverified comment response was accessed")
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("comment source executed without a public-only guarantee")
	}
}
