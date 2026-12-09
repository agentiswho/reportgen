package github

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestRelationshipQueryRestrictsTargetFieldsAndScope(t *testing.T) {
	c, err := newTestClient(Config{Host: "github.com", Owner: "example", Include: []string{"app"}})
	if err != nil {
		t.Fatal(err)
	}
	bodyFile := filepath.Join(t.TempDir(), "body")
	t.Setenv("REPORTGEN_FAKE_BODY", bodyFile)
	c.gh = fakeGH(t, `cat > "$REPORTGEN_FAKE_BODY"; printf 'HTTP/2.0 200 OK\r\n\r\n{"data":{"viewer":{"databaseId":100}}}'`)
	for kind, field := range map[string]string{"parent": "parent{databaseId}", "child": "subIssues(first:100,after:$after){pageInfo{hasNextPage endCursor} nodes{databaseId}}", "blocked_by": "blockedBy(first:100,after:$after){pageInfo{hasNextPage endCursor} nodes{databaseId}}", "blocking": "blocking(first:100,after:$after){pageInfo{hasNextPage endCursor} nodes{databaseId}}"} {
		if _, err := c.IssueRelationshipGraphQL(context.Background(), IssueRelationshipRequest{Owner: "example", Repository: "app", Number: 1, Kind: kind}); err != nil {
			t.Fatal(err)
		}
		body, err := os.ReadFile(bodyFile)
		if err != nil {
			t.Fatal(err)
		}
		var doc struct {
			Query string `json:"query"`
		}
		if json.Unmarshal(body, &doc) != nil || !strings.Contains(doc.Query, field) || strings.Contains(doc.Query, "title") || strings.Contains(doc.Query, "body") {
			t.Fatal("unexpected target query")
		}
	}
	for _, req := range []IssueRelationshipRequest{
		{Owner: "other", Repository: "app", Number: 1, Kind: "parent"},
		{Owner: "example", Repository: "app", Number: 0, Kind: "parent"},
		{Owner: "example", Repository: "app", Number: 1, Kind: "parent", After: "next"},
		{Owner: "example", Repository: "app", Number: 1, Kind: "blocking", After: "\n"},
		{Owner: "example", Repository: "app", Number: 1, Kind: "other"},
	} {
		if _, err := c.IssueRelationshipGraphQL(context.Background(), req); code(err) != "GH_SCOPE_DENIED" {
			t.Fatal("invalid request accepted")
		}
	}
	if strconv.IntSize > 32 {
		tooLarge := int64(2147483648)
		_, err := c.IssueRelationshipGraphQL(context.Background(), IssueRelationshipRequest{Owner: "example", Repository: "app", Number: int(tooLarge), Kind: "parent"})
		if code(err) != "GH_SCOPE_DENIED" {
			t.Fatal("out-of-range number accepted")
		}
	}
}
