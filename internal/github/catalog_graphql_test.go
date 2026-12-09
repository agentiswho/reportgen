//go:build linux

package github

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCatalogGraphQLKeepsRequestsScopedAndSeparate(t *testing.T) {
	c, err := newTestClient(Config{Host: "github.com", Owner: "example", Include: []string{"app"}})
	if err != nil {
		t.Fatal(err)
	}
	bodyFile := filepath.Join(t.TempDir(), "body")
	t.Setenv("REPORTGEN_FAKE_BODY", bodyFile)
	c.gh = fakeGH(t, `cat > "$REPORTGEN_FAKE_BODY"; printf 'HTTP/2.0 200 OK\r\n\r\n{"data":{"viewer":{"databaseId":100}}}'`)
	for _, tc := range []struct {
		kind  CatalogKind
		query string
	}{{CatalogLabels, catalogLabelsQuery}, {CatalogIssueTypes, catalogIssueTypesQuery}, {CatalogMilestones, catalogMilestonesQuery}} {
		_, err = c.CatalogGraphQL(context.Background(), CatalogRequest{Owner: "example", Repository: "app", Kind: tc.kind, After: "a+/="})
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
		if json.Unmarshal(raw, &body) != nil || body.Query != tc.query || body.Variables["after"] != "a+/=" {
			t.Fatal("wrong query or cursor")
		}
		for _, forbidden := range []string{"issues{", "pullRequests", "actor", "body"} {
			if strings.Contains(body.Query, forbidden) {
				t.Fatal("unrelated content requested")
			}
		}
	}
	for _, bad := range []CatalogRequest{{Owner: "other", Repository: "app", Kind: CatalogLabels}, {Owner: "example", Repository: "other", Kind: CatalogLabels}, {Owner: "example", Repository: "app", Kind: "arbitrary"}, {Owner: "example", Repository: "app", Kind: CatalogLabels, After: "bad\n"}} {
		if _, err = c.CatalogGraphQL(context.Background(), bad); code(err) != "GH_SCOPE_DENIED" {
			t.Fatal("unsafe catalog request accepted")
		}
	}
}
func TestRepositoryIssueTypesUnsupportedIsClassified(t *testing.T) {
	raw := `HTTP/2.0 200 OK\r\n\r\n{"errors":[{"extensions":{"code":"undefinedField","typeName":"Repository","fieldName":"issueTypes"}}]}`
	response, err := parseResponse(execution{stdout: []byte(strings.ReplaceAll(raw, `\r\n`, "\r\n"))}, true)
	if err == nil || len(response.GraphQLErrors) != 1 || response.GraphQLErrors[0].Type != "ISSUE_TYPES_UNSUPPORTED" {
		t.Fatal("unsupported capability not classified")
	}
}
