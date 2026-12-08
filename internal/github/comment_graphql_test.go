//go:build linux

package github

import (
	"context"
	"encoding/json"
	"fmt"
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

func TestCommentGraphQLUsesFixedQueryAndVariables(t *testing.T) {
	c, err := newTestClient(Config{Host: "github.com", Owner: "example", Include: []string{"app"}, AllowComments: true, AllowPrivateComments: true, CommentIssues: map[string][]int{"app": {5}}})
	if err != nil {
		t.Fatal(err)
	}
	inputFile := filepath.Join(t.TempDir(), "input")
	argsFile := filepath.Join(t.TempDir(), "args")
	t.Setenv("REPORTGEN_FAKE_BODY", inputFile)
	t.Setenv("REPORTGEN_FAKE_ARGS", argsFile)
	c.gh = fakeGH(t, `cat > "$REPORTGEN_FAKE_BODY"; printf '%s\n' "$@" > "$REPORTGEN_FAKE_ARGS"; printf 'HTTP/2.0 200 OK\r\n\r\n{"data":{"viewer":{"databaseId":100}}}'`)
	for _, cursor := range []string{"", "cursor+/="} {
		_, err = c.CommentGraphQL(context.Background(), CommentGraphQLRequest{Owner: "example", Repository: "app", IssueNumber: 5, After: cursor})
		if err != nil {
			t.Fatal(err)
		}
		input, err := os.ReadFile(inputFile)
		if err != nil {
			t.Fatal(err)
		}
		var doc struct {
			Query     string         `json:"query"`
			Variables map[string]any `json:"variables"`
		}
		if json.Unmarshal(input, &doc) != nil || doc.Query != commentPageQuery || doc.Variables["owner"] != "example" || doc.Variables["repository"] != "app" || doc.Variables["number"] != float64(5) {
			t.Fatal("fixed query or scope variables changed")
		}
		if cursor == "" && doc.Variables["after"] != nil || cursor != "" && doc.Variables["after"] != cursor {
			t.Fatal("cursor not encoded correctly")
		}
		for _, field := range []string{"viewer{databaseId}", "repository(owner:$owner,name:$repository)", "issue(number:$number)", "comments(first:100,after:$after)", "pageInfo{hasNextPage endCursor}", "databaseId body createdAt updatedAt"} {
			if !strings.Contains(doc.Query, field) {
				t.Fatalf("missing required field %s", field)
			}
		}
		args, err := os.ReadFile(argsFile)
		if err != nil {
			t.Fatal(err)
		}
		for _, arg := range []string{"https://api.github.com/graphql", "--hostname\ngithub.com", "--method\nPOST", "--input\n-"} {
			if !strings.Contains(string(args), arg) {
				t.Fatalf("missing argument %s", arg)
			}
		}
	}
}

func TestCommentGraphQLPartialErrorsDoNotReturnSourceErrorText(t *testing.T) {
	c, err := newTestClient(Config{Host: "github.com", Owner: "example", Include: []string{"app"}, AllowComments: true, AllowPrivateComments: true, CommentIssues: map[string][]int{"app": {5}}})
	if err != nil {
		t.Fatal(err)
	}
	const sentinel = "synthetic confidential error"
	c.gh = fakeGH(t, `cat >/dev/null; printf 'HTTP/2.0 200 OK\r\n\r\n{"data":{"viewer":{"databaseId":100}},"errors":[{"type":"FORBIDDEN","message":"synthetic confidential error"}]}'`)
	response, err := c.CommentGraphQL(context.Background(), CommentGraphQLRequest{Owner: "example", Repository: "app", IssueNumber: 5})
	if code(err) != "GH_PARTIAL" || !response.Partial || len(response.GraphQLErrors) != 1 {
		t.Fatal("partial evidence lost")
	}
	if strings.Contains(fmt.Sprint(response.GraphQLErrors, err), sentinel) || strings.Contains(string(response.Body), sentinel) {
		t.Fatal("error text leaked")
	}
}
