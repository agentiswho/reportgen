package github

import (
	"context"
	"encoding/json"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Only the numeric Issue identity is requested for potentially out-of-scope targets.
const closingIssuesQuery = `query($owner:String!,$repository:String!,$number:Int!,$after:String){viewer{databaseId} repository(owner:$owner,name:$repository){databaseId name nameWithOwner owner{login} pullRequest(number:$number){id number closingIssuesReferences(first:100,after:$after){nodes{databaseId} pageInfo{hasNextPage endCursor}}}}}`

type ClosingIssuesRequest struct {
	Owner, Repository, After string
	Number                   int
}

// ClosingIssuesGraphQL returns untrusted data; callers verify source identity and scope.
func (c *Client) ClosingIssuesGraphQL(ctx context.Context, req ClosingIssuesRequest) (Response, error) {
	if !c.allowed(req.Owner, req.Repository) || req.Number <= 0 || int64(req.Number) > 2147483647 || len(req.After) > 2048 || !utf8.ValidString(req.After) || strings.IndexFunc(req.After, unicode.IsControl) >= 0 {
		return Response{ExitCode: -1, Capability: Unknown}, &Error{Code: "GH_SCOPE_DENIED"}
	}
	var after any
	if req.After != "" {
		after = req.After
	}
	input, err := json.Marshal(struct {
		Query     string         `json:"query"`
		Variables map[string]any `json:"variables"`
	}{closingIssuesQuery, map[string]any{"owner": req.Owner, "repository": req.Repository, "number": req.Number, "after": after}})
	if err != nil {
		return Response{ExitCode: -1, Capability: Unknown}, &Error{Code: "GH_SCOPE_INVALID"}
	}
	args := []string{"api", graphqlEndpoint(c.config.Host), "--hostname", c.config.Host, "--method", "POST", "--include", "--header", "Content-Type: application/json", "--input", "-"}
	return c.requestInput(ctx, args, true, input)
}
