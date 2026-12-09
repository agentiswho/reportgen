package github

import (
	"context"
	"strings"
	"unicode"
	"unicode/utf8"
)

// This query records the identity and pagination fields needed by a future
// public-only source. It is not executed while that boundary is unverified.
const commentPageQuery = `query($owner:String!,$repository:String!,$number:Int!,$after:String){
 viewer{databaseId} repository(owner:$owner,name:$repository){databaseId name nameWithOwner owner{login}
 issue(number:$number){databaseId number comments(first:100,after:$after){pageInfo{hasNextPage endCursor} nodes{databaseId body createdAt updatedAt}}}}}`

// CommentGraphQLRequest selects one explicitly allowed issue and page.
type CommentGraphQLRequest struct {
	Owner, Repository string
	IssueNumber       int
	After             string
}

// CommentGraphQL fails closed until a public-only request can be guaranteed.
func (c *Client) CommentGraphQL(ctx context.Context, req CommentGraphQLRequest) (Response, error) {
	if !c.allowed(req.Owner, req.Repository) || req.IssueNumber <= 0 || int64(req.IssueNumber) > 2147483647 || len(req.After) > 2048 || !utf8.ValidString(req.After) || strings.IndexFunc(req.After, unicode.IsControl) >= 0 {
		return Response{ExitCode: -1, Capability: Unknown}, &Error{Code: "GH_SCOPE_DENIED"}
	}
	if !c.config.AllowComments {
		return Response{ExitCode: -1, Capability: Disabled}, &Error{Code: "GH_DISABLED"}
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
	return Response{ExitCode: -1, Capability: Disabled}, &Error{Code: "GH_COMMENT_PRIVACY_UNVERIFIED"}
}
