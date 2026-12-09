//go:build linux

package github

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestCommentRequestsRequireExplicitEnable(t *testing.T) {
	c, err := newTestClient(Config{Host: "github.com", Owner: "example", Include: []string{"app"}})
	if err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(t.TempDir(), "called")
	t.Setenv("REPORTGEN_FAKE_MARKER", marker)
	c.gh = fakeGH(t, `printf called > "$REPORTGEN_FAKE_MARKER"; printf 'HTTP/2.0 200 OK\r\n\r\n[]'`)
	_, err = c.Fetch(context.Background(), Request{Resource: Comments, Owner: "example", Repository: "app", IssueNumber: 5, Page: 1})
	if code(err) != "GH_DISABLED" {
		t.Fatalf("got %v", err)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("disabled request invoked gh")
	}
}

func TestCommentBodyRequestsRequireVerifiedPrivacyPermission(t *testing.T) {
	c, err := newTestClient(Config{Host: "github.com", Owner: "example", Include: []string{"app"}, AllowComments: true, CommentIssues: map[string][]int{"app": {5}}})
	if err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(t.TempDir(), "called")
	t.Setenv("REPORTGEN_FAKE_MARKER", marker)
	c.gh = fakeGH(t, `printf called > "$REPORTGEN_FAKE_MARKER"; printf 'HTTP/2.0 200 OK\r\n\r\n[]'`)
	_, err = c.Fetch(context.Background(), Request{Resource: Comments, Owner: "example", Repository: "app", IssueNumber: 5, Page: 1})
	if code(err) != "GH_COMMENT_PRIVACY_UNVERIFIED" {
		t.Fatalf("got %v", err)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("privacy guard invoked gh")
	}
}

func TestCommentBodyRequestsNeverExecuteWithoutPublicOnlyGuarantee(t *testing.T) {
	for _, privateFlag := range []bool{false, true} {
		c, err := newTestClient(Config{Host: "github.com", Owner: "example", Include: []string{"app"}, AllowComments: true, AllowPrivateComments: privateFlag, CommentIssues: map[string][]int{"app": {5}}})
		if err != nil {
			t.Fatal(err)
		}
		marker := filepath.Join(t.TempDir(), "called")
		t.Setenv("REPORTGEN_FAKE_MARKER", marker)
		c.gh = fakeGH(t, `printf called > "$REPORTGEN_FAKE_MARKER"; printf 'HTTP/2.0 200 OK\r\n\r\n[]'`)
		_, err = c.Fetch(context.Background(), Request{Resource: Comments, Owner: "example", Repository: "app", IssueNumber: 5, Page: 1})
		if code(err) != "GH_COMMENT_PRIVACY_UNVERIFIED" {
			t.Fatalf("private flag %v: %v", privateFlag, err)
		}
		if _, err := os.Stat(marker); !os.IsNotExist(err) {
			t.Fatal("comment request invoked gh without a public-only guarantee")
		}
	}
}

func TestCommentRequestBlocksBeforeExecutingGH(t *testing.T) {
	c, err := newTestClient(Config{Host: "github.com", Owner: "example", Include: []string{"app"}, AllowComments: true, AllowPrivateComments: true, CommentIssues: map[string][]int{"app": {5}}})
	if err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(t.TempDir(), "called")
	t.Setenv("REPORTGEN_FAKE_MARKER", marker)
	c.gh = fakeGH(t, `printf called > "$REPORTGEN_FAKE_MARKER"; printf 'HTTP/2.0 200 OK\r\n\r\n[]'`)
	_, err = c.Fetch(context.Background(), Request{Resource: Comments, Owner: "example", Repository: "app", IssueNumber: 5, Page: 2, Since: "2026-01-02T03:04:05Z"})
	if code(err) != "GH_COMMENT_PRIVACY_UNVERIFIED" {
		t.Fatalf("got %v", err)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("comment source executed without a public-only guarantee")
	}
}

func TestCommentRequestRejectsScopeAndMalformedArguments(t *testing.T) {
	c, err := newTestClient(Config{Host: "github.com", Owner: "example", Include: []string{"app"}, AllowComments: true, AllowPrivateComments: true, CommentIssues: map[string][]int{"app": {1}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, req := range []Request{
		{Resource: Comments, Owner: "example", Repository: "other", IssueNumber: 1, Page: 1},
		{Resource: Comments, Owner: "example", Repository: "app", IssueNumber: 0, Page: 1},
		{Resource: Comments, Owner: "example", Repository: "app", IssueNumber: 1, Page: 0},
		{Resource: Comments, Owner: "example", Repository: "app", IssueNumber: 1, Page: 10001},
		{Resource: Comments, Owner: "example", Repository: "app", IssueNumber: 1, Page: 1, Since: "bad"},
		{Resource: Comments, Owner: "example", Repository: "app", IssueNumber: 2, Page: 1},
		{Resource: Issues, Owner: "example", Repository: "app", Page: 1, IssueNumber: 2},
	} {
		if _, err := c.Fetch(context.Background(), req); code(err) != "GH_SCOPE_DENIED" {
			t.Fatalf("request %#v: %v", req, err)
		}
	}
}

func TestCommentIssueAllowlistIsCopied(t *testing.T) {
	allowed := map[string][]int{"app": {5}}
	c, err := newTestClient(Config{Host: "github.com", Owner: "example", Include: []string{"app"}, AllowComments: true, AllowPrivateComments: true, CommentIssues: allowed})
	if err != nil {
		t.Fatal(err)
	}
	allowed["app"][0] = 6
	c.gh = fakeGH(t, `printf 'HTTP/2.0 200 OK\r\n\r\n[]'`)
	if _, err := c.Fetch(context.Background(), Request{Resource: Comments, Owner: "example", Repository: "app", IssueNumber: 5, Page: 1}); code(err) != "GH_COMMENT_PRIVACY_UNVERIFIED" {
		t.Fatalf("got %v", err)
	}
	if _, err := c.Fetch(context.Background(), Request{Resource: Comments, Owner: "example", Repository: "app", IssueNumber: 6, Page: 1}); code(err) != "GH_SCOPE_DENIED" {
		t.Fatalf("got %v", err)
	}
}
