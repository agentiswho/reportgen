package github

import (
	"context"
	"encoding/json"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Every page carries viewer, repository and issue identity for the caller to
// validate, together with pagination evidence. GitHub GraphQL comments do not
// support a since argument; callers must not treat a partial scan as complete.
const commentPageQuery = `query($owner:String!,$repository:String!,$number:Int!,$after:String){
 viewer{databaseId} repository(owner:$owner,name:$repository){databaseId name nameWithOwner owner{login}
 issue(number:$number){databaseId number comments(first:100,after:$after){pageInfo{hasNextPage endCursor} nodes{databaseId body createdAt updatedAt}}}}}`

// CommentGraphQLRequest selects one explicitly allowed issue and page.
type CommentGraphQLRequest struct {
	Owner, Repository string
	IssueNumber       int
	After             string
}

// CommentGraphQL performs one fixed, read-only page request. Its response is
// untrusted: the consumer must check identity, errors and complete pagination.
func (c *Client) CommentGraphQL(ctx context.Context, req CommentGraphQLRequest) (Response, error) {
	if !c.allowed(req.Owner, req.Repository) || req.IssueNumber <= 0 || int64(req.IssueNumber) > 2147483647 || len(req.After) > 2048 || !utf8.ValidString(req.After) || strings.IndexFunc(req.After, unicode.IsControl) >= 0 {
		return Response{ExitCode: -1, Capability: Unknown}, &Error{Code: "GH_SCOPE_DENIED"}
	}
	if !c.config.AllowComments {
		return Response{ExitCode: -1, Capability: Disabled}, &Error{Code: "GH_DISABLED"}
	}
	if !c.config.AllowPrivateComments {
		return Response{ExitCode: -1, Capability: Disabled}, &Error{Code: "GH_COMMENT_PRIVACY_UNVERIFIED"}
	}
	permitted := false
	for _, number := range c.config.CommentIssues[strings.ToLower(req.Repository)] {
		if number == req.IssueNumber {
			permitted = true
			break
		}
	}
	if !permitted {
		return Response{ExitCode: -1, Capability: Unknown}, &Error{Code: "GH_SCOPE_DENIED"}
	}
	var after any
	if req.After != "" {
		after = req.After
	}
	input, err := json.Marshal(struct {
		Query     string         `json:"query"`
		Variables map[string]any `json:"variables"`
	}{Query: commentPageQuery, Variables: map[string]any{"owner": req.Owner, "repository": req.Repository, "number": req.IssueNumber, "after": after}})
	if err != nil {
		return Response{ExitCode: -1, Capability: Unknown}, &Error{Code: "GH_SCOPE_INVALID"}
	}
	args := []string{"api", graphqlEndpoint(c.config.Host), "--hostname", c.config.Host, "--method", "POST", "--include", "--header", "Content-Type: application/json", "--input", "-"}
	return c.requestInput(ctx, args, true, input)
}
