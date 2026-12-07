//go:build linux

package github

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestIssueTimelineUsesFixedQueryAndValidatesBoundary(t *testing.T) {
	c, err := newTestClient(Config{Host: "github.com", Owner: "example", Include: []string{"app"}})
	if err != nil {
		t.Fatal(err)
	}
	bodyFile := filepath.Join(t.TempDir(), "body")
	t.Setenv("REPORTGEN_FAKE_BODY", bodyFile)
	c.gh = fakeGH(t, `cat > "$REPORTGEN_FAKE_BODY"; printf 'HTTP/2.0 200 OK\r\n\r\n{"data":{"viewer":{"databaseId":100}}}'`)
	since := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	_, err = c.IssueTimelineGraphQL(context.Background(), IssueTimelineRequest{Owner: "example", Repository: "app", Number: 7, After: "abc+/=", Since: &since})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(bodyFile)
	if err != nil {
		t.Fatal(err)
	}
	var body struct {
		Query     string         `json:"query"`
		Variables map[string]any `json:"variables"`
	}
	if json.Unmarshal(raw, &body) != nil || body.Query != issueTimelineQuery || body.Variables["after"] != "abc+/=" || body.Variables["since"] != "2026-01-01T00:00:00Z" || body.Variables["number"] != float64(7) {
		t.Fatal("query or variables changed")
	}
	for _, term := range []string{"closer{", "actor{", "body", "comments", "crossReferenced"} {
		if strings.Contains(body.Query, term) {
			t.Fatal("out-of-scope field requested")
		}
	}
	zero := time.Time{}
	for _, bad := range []IssueTimelineRequest{{Owner: "other", Repository: "app", Number: 1}, {Owner: "example", Repository: "other", Number: 1}, {Owner: "example", Repository: "app", Number: 0}, {Owner: "example", Repository: "app", Number: 1, After: "bad\n"}, {Owner: "example", Repository: "app", Number: 1, Since: &zero}} {
		if _, err = c.IssueTimelineGraphQL(context.Background(), bad); code(err) != "GH_SCOPE_DENIED" {
			t.Fatal("unsafe request accepted")
		}
	}
}

func TestIssueTimelineGraphQLNumberBoundary(t *testing.T) {
	if strconv.IntSize < 64 {
		t.Skip("upper boundary cannot be represented on this architecture")
	}
	c, err := newTestClient(Config{Host: "github.com", Owner: "example", Include: []string{"app"}})
	if err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(t.TempDir(), "called")
	t.Setenv("REPORTGEN_FAKE_BODY", marker)
	c.gh = fakeGH(t, `cat > "$REPORTGEN_FAKE_BODY"; printf 'HTTP/2.0 200 OK\r\n\r\n{"data":{"viewer":{"databaseId":100}}}'`)
	above := int64(2147483648)
	if _, err = c.IssueTimelineGraphQL(context.Background(), IssueTimelineRequest{Owner: "example", Repository: "app", Number: int(above)}); code(err) != "GH_SCOPE_DENIED" {
		t.Fatal("out-of-range number accepted")
	}
	if _, err = os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("invalid number executed gh")
	}
	if _, err = c.IssueTimelineGraphQL(context.Background(), IssueTimelineRequest{Owner: "example", Repository: "app", Number: 2147483647}); err != nil {
		t.Fatal("maximum number rejected", err)
	}
}
