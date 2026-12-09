package github

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestClosingIssuesQueryRequestsOnlyTargetNumericIDs(t *testing.T) {
	c, err := newTestClient(Config{Host: "github.com", Owner: "example", Include: []string{"app"}})
	if err != nil {
		t.Fatal(err)
	}
	bodyFile := filepath.Join(t.TempDir(), "body")
	t.Setenv("REPORTGEN_FAKE_BODY", bodyFile)
	c.gh = fakeGH(t, `cat > "$REPORTGEN_FAKE_BODY"; printf 'HTTP/2.0 200 OK\r\n\r\n{"data":{"viewer":{"databaseId":100}}}'`)
	req := ClosingIssuesRequest{Owner: "example", Repository: "app", Number: 10, After: "next+/="}
	if _, err = c.ClosingIssuesGraphQL(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(bodyFile)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Query     string         `json:"query"`
		Variables map[string]any `json:"variables"`
	}
	if json.Unmarshal(b, &doc) != nil {
		t.Fatal("invalid query")
	}
	if !strings.Contains(doc.Query, `closingIssuesReferences(first:100,after:$after){nodes{databaseId} pageInfo{hasNextPage endCursor}}`) || doc.Variables["after"] != req.After {
		t.Fatal("unexpected target fields or cursor")
	}
	for _, field := range []string{"title", "body", "comments(", "url", "issue(number:"} {
		if strings.Contains(doc.Query, field) {
			t.Fatal("unapproved target field requested")
		}
	}
	for _, bad := range []ClosingIssuesRequest{{Owner: "other", Repository: "app", Number: 10}, {Owner: "example", Repository: "other", Number: 10}, {Owner: "example", Repository: "app", Number: 0}, {Owner: "example", Repository: "app", Number: 10, After: "bad\n"}} {
		if _, err = c.ClosingIssuesGraphQL(context.Background(), bad); code(err) != "GH_SCOPE_DENIED" {
			t.Fatal("invalid request accepted")
		}
	}
}
