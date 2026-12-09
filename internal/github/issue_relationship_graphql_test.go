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

func TestRelationshipUnsupportedFieldsAreClassifiedWithoutMessages(t *testing.T) {
	for _, field := range []string{"parent", "subIssues", "blockedBy", "blocking", "unrelated"} {
		raw := `HTTP/2.0 200 OK\r\n\r\n{"errors":[{"message":"synthetic private detail","extensions":{"code":"undefinedField","typeName":"Issue","fieldName":"` + field + `"}}]}`
		response, err := parseResponse(execution{stdout: []byte(strings.ReplaceAll(raw, `\r\n`, "\r\n"))}, true)
		if err == nil || len(response.GraphQLErrors) != 1 {
			t.Fatal("missing schema failure")
		}
		want := "RELATIONSHIP_FIELD_UNSUPPORTED:" + field
		if field == "unrelated" {
			want = "UNKNOWN"
		}
		if response.GraphQLErrors[0].Type != want {
			t.Fatal("schema failure classified incorrectly")
		}
	}
}

func TestRelationshipPermissionPathIsRetainedSafely(t *testing.T) {
	raw := `HTTP/2.0 200 OK\r\n\r\n{"data":{"viewer":{"databaseId":10}},"errors":[{"type":"FORBIDDEN","path":["repository","issue","parent"],"message":"synthetic private detail"}]}`
	response, err := parseResponse(execution{stdout: []byte(strings.ReplaceAll(raw, `\r\n`, "\r\n"))}, true)
	if code(err) != "GH_PARTIAL" || len(response.GraphQLErrors) != 1 || strings.Join(response.GraphQLErrors[0].Path, "/") != "repository/issue/parent" {
		t.Fatal("permission path lost")
	}
}

func TestRelationshipSchemaQueryIsFixedAndScoped(t *testing.T) {
	c, err := newTestClient(Config{Host: "github.com", Owner: "example", Include: []string{"app"}})
	if err != nil {
		t.Fatal(err)
	}
	bodyFile := filepath.Join(t.TempDir(), "body")
	t.Setenv("REPORTGEN_FAKE_BODY", bodyFile)
	c.gh = fakeGH(t, `cat > "$REPORTGEN_FAKE_BODY"; printf 'HTTP/2.0 200 OK\r\n\r\n{"data":{"viewer":{"databaseId":100}}}'`)
	request := IssueRelationshipRequest{Owner: "example", Repository: "app", Number: 1, Kind: "child"}
	if _, err := c.IssueRelationshipSchemaGraphQL(context.Background(), request); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(bodyFile)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Query     string         `json:"query"`
		Variables map[string]any `json:"variables"`
	}
	if json.Unmarshal(body, &doc) != nil || doc.Query != relationshipSchemaQuery || !strings.Contains(doc.Query, `fields(includeDeprecated:true){name}`) || len(doc.Variables) != 3 || doc.Variables["owner"] != "example" || doc.Variables["repository"] != "app" || doc.Variables["number"] != float64(1) {
		t.Fatal("unexpected schema request")
	}
	for _, req := range []IssueRelationshipRequest{
		{Owner: "other", Repository: "app", Number: 1, Kind: "child"},
		{Owner: "example", Repository: "app", Number: 0, Kind: "child"},
		{Owner: "example", Repository: "app", Number: 1, Kind: "child", After: "next"},
		{Owner: "example", Repository: "app", Number: 1, Kind: "other"},
	} {
		if _, err := c.IssueRelationshipSchemaGraphQL(context.Background(), req); code(err) != "GH_SCOPE_DENIED" {
			t.Fatal("invalid schema request accepted")
		}
	}
}
