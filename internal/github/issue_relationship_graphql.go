package github

import (
	"context"
	"encoding/json"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Relationship requests select only the target's database ID. Callers must
// validate the source and principal and must not follow target repositories.
type IssueRelationshipRequest struct {
	Owner, Repository string
	Number            int
	Kind              string
	After             string
}

const relationshipPrefix = `query($owner:String!,$repository:String!,$number:Int!`
const relationshipSource = `viewer{databaseId} repository(owner:$owner,name:$repository){databaseId name nameWithOwner owner{login} issue(number:$number){databaseId number `
const relationshipSchemaQuery = `query($owner:String!,$repository:String!,$number:Int!){viewer{databaseId} repository(owner:$owner,name:$repository){databaseId name nameWithOwner owner{login} issue(number:$number){databaseId number}} __type(name:"Issue"){name fields(includeDeprecated:true){name}}}`

// IssueRelationshipSchemaGraphQL obtains only field names and the source
// identities needed to verify a missing relation field. Schema field names
// are untrusted host metadata and must not be logged or persisted by callers.
func (c *Client) IssueRelationshipSchemaGraphQL(ctx context.Context, req IssueRelationshipRequest) (Response, error) {
	if !c.allowed(req.Owner, req.Repository) || req.Number < 1 || int64(req.Number) > 2147483647 || req.After != "" {
		return Response{ExitCode: -1, Capability: Unknown}, &Error{Code: "GH_SCOPE_DENIED"}
	}
	switch req.Kind {
	case "parent", "child", "blocked_by", "blocking":
	default:
		return Response{ExitCode: -1, Capability: Unknown}, &Error{Code: "GH_SCOPE_DENIED"}
	}
	input, err := json.Marshal(struct {
		Query     string         `json:"query"`
		Variables map[string]any `json:"variables"`
	}{relationshipSchemaQuery, map[string]any{"owner": req.Owner, "repository": req.Repository, "number": req.Number}})
	if err != nil {
		return Response{ExitCode: -1, Capability: Unknown}, &Error{Code: "GH_SCOPE_INVALID"}
	}
	args := []string{"api", graphqlEndpoint(c.config.Host), "--hostname", c.config.Host, "--method", "POST", "--include", "--header", "Content-Type: application/json", "--input", "-"}
	return c.requestInput(ctx, args, true, input)
}

// IssueRelationshipGraphQL makes a fixed, read-only request against the source.
// A response must be verified before its contents are used.
func (c *Client) IssueRelationshipGraphQL(ctx context.Context, req IssueRelationshipRequest) (Response, error) {
	if !c.allowed(req.Owner, req.Repository) || req.Number < 1 || int64(req.Number) > 2147483647 || len(req.After) > 2048 || !utf8.ValidString(req.After) || strings.IndexFunc(req.After, unicode.IsControl) >= 0 {
		return Response{ExitCode: -1, Capability: Unknown}, &Error{Code: "GH_SCOPE_DENIED"}
	}
	var query string
	vars := map[string]any{"owner": req.Owner, "repository": req.Repository, "number": req.Number}
	switch req.Kind {
	case "parent":
		if req.After != "" {
			return Response{ExitCode: -1, Capability: Unknown}, &Error{Code: "GH_SCOPE_DENIED"}
		}
		query = relationshipPrefix + `){` + relationshipSource + `parent{databaseId}}}}`
	case "child", "blocked_by", "blocking":
		field := map[string]string{"child": "subIssues", "blocked_by": "blockedBy", "blocking": "blocking"}[req.Kind]
		query = relationshipPrefix + `,$after:String){` + relationshipSource + field + `(first:100,after:$after){pageInfo{hasNextPage endCursor} nodes{databaseId}}}}}`
		if req.After == "" {
			vars["after"] = nil
		} else {
			vars["after"] = req.After
		}
	default:
		return Response{ExitCode: -1, Capability: Unknown}, &Error{Code: "GH_SCOPE_DENIED"}
	}
	input, err := json.Marshal(struct {
		Query     string         `json:"query"`
		Variables map[string]any `json:"variables"`
	}{query, vars})
	if err != nil {
		return Response{ExitCode: -1, Capability: Unknown}, &Error{Code: "GH_SCOPE_INVALID"}
	}
	args := []string{"api", graphqlEndpoint(c.config.Host), "--hostname", c.config.Host, "--method", "POST", "--include", "--header", "Content-Type: application/json", "--input", "-"}
	return c.requestInput(ctx, args, true, input)
}
