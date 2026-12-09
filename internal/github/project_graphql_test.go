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

func TestProjectScopeRejectsNumbersOutsideGraphQLInt(t *testing.T) {
	maximum := int64(2147483647)
	if _, err := New(Config{Host: "github.com", Owner: "example", OwnerType: "user", Projects: []int{int(maximum)}}); err != nil {
		t.Fatal("maximum rejected", err)
	}
	if strconv.IntSize < 64 {
		t.Skip("out-of-range value cannot be represented by int")
	}
	if _, err := New(Config{Host: "github.com", Owner: "example", OwnerType: "user", Projects: []int{int(maximum + 1)}}); code(err) != "GH_SCOPE_INVALID" {
		t.Fatal("out-of-range project accepted", err)
	}
}

func TestProjectSchemaQueryIsBoundedToConfiguredProject(t *testing.T) {
	c, err := newTestClient(Config{Host: "github.com", Owner: "example", OwnerType: "user", Projects: []int{7}})
	if err != nil {
		t.Fatal(err)
	}
	body := filepath.Join(t.TempDir(), "body")
	t.Setenv("REPORTGEN_FAKE_BODY", body)
	c.gh = fakeGH(t, `cat > "$REPORTGEN_FAKE_BODY"; printf 'HTTP/2.0 200 OK\r\n\r\n{"data":{"viewer":{"databaseId":100}}}'`)
	if _, err = c.ProjectSchemaGraphQL(context.Background(), ProjectSchemaRequest{Owner: "example", Number: 7, After: "next+/="}); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(body)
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
	if !strings.Contains(doc.Query, "user(login:$owner)") || !strings.Contains(doc.Query, "fields(first:100,after:$after)") || !strings.Contains(doc.Query, "... on ProjectV2FieldCommon{id name dataType createdAt updatedAt}") || !strings.Contains(doc.Query, "... on ProjectV2MultiSelectField{multiSelectOptions{id name color description}}") || strings.Contains(doc.Query, "items(") || doc.Variables["after"] != "next+/=" {
		t.Fatal("unbounded or malformed query")
	}
	for _, req := range []ProjectSchemaRequest{{Owner: "other", Number: 7}, {Owner: "example", Number: 8}, {Owner: "example", Number: 7, After: "bad\n"}} {
		if _, err = c.ProjectSchemaGraphQL(context.Background(), req); code(err) != "GH_SCOPE_DENIED" {
			t.Fatal("out-of-scope request accepted")
		}
	}
}

func TestEnterpriseProjectQueryDoesNotAssumeCommonInterface(t *testing.T) {
	c, err := newTestClient(Config{Host: "github.example", Owner: "example", OwnerType: "user", Projects: []int{7}})
	if err != nil {
		t.Fatal(err)
	}
	body := filepath.Join(t.TempDir(), "body")
	t.Setenv("REPORTGEN_FAKE_BODY", body)
	c.gh = fakeGH(t, `cat > "$REPORTGEN_FAKE_BODY"; printf 'HTTP/2.0 200 OK\r\n\r\n{"data":{"viewer":{"databaseId":100}}}'`)
	if _, err = c.ProjectSchemaGraphQL(context.Background(), ProjectSchemaRequest{Owner: "example", Number: 7}); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(body)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Query string `json:"query"`
	}
	if json.Unmarshal(b, &doc) != nil || strings.Contains(doc.Query, "ProjectV2FieldCommon") || strings.Contains(doc.Query, "ProjectV2MultiSelectField") || strings.Contains(doc.Query, "COMMON") {
		t.Fatal("unverified host capability assumed")
	}
}

func TestProjectScopeDenialIsExplicit(t *testing.T) {
	c, err := newTestClient(Config{Host: "github.com", Owner: "example", OwnerType: "user", Projects: []int{7}})
	if err != nil {
		t.Fatal(err)
	}
	c.gh = fakeGH(t, `cat >/dev/null; printf 'HTTP/2.0 200 OK\r\n\r\n{"errors":[{"type":"INSUFFICIENT_SCOPES","message":"synthetic private diagnostic"}]}'`)
	response, err := c.ProjectSchemaGraphQL(context.Background(), ProjectSchemaRequest{Owner: "example", Number: 7})
	if code(err) != "GH_PERMISSION_DENIED" || response.Capability != PermissionDenied || len(response.GraphQLErrors) != 1 || response.GraphQLErrors[0].Type != "INSUFFICIENT_SCOPES" {
		t.Fatal("scope denial was not classified")
	}
}
