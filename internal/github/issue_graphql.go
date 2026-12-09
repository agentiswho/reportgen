package github

import (
	"context"
	"encoding/json"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Fixed queries keep viewer and source data in the same authenticated request.
// This is an experimental transport; callers must reject incomplete responses
// and verify viewer, repository identity and every connection cursor.
const issuePageQuery = `query($owner:String!,$repository:String!,$after:String,$includeBody:Boolean!){
 viewer{databaseId} repository(owner:$owner,name:$repository){databaseId name nameWithOwner owner{login}
 issues(first:100,after:$after,orderBy:{field:CREATED_AT,direction:ASC}){pageInfo{hasNextPage endCursor} nodes{
 databaseId number title state stateReason createdAt updatedAt closedAt body @include(if:$includeBody)
 issueType{id name} labels(first:100){pageInfo{hasNextPage endCursor} nodes{id name color}}
 assignees(first:100){pageInfo{hasNextPage endCursor} nodes{databaseId login}}
 milestone{id number title openIssueCount closedIssueCount}
 }}}}`
const issueSincePageQuery = `query($owner:String!,$repository:String!,$after:String,$since:DateTime!,$includeBody:Boolean!){
 viewer{databaseId} repository(owner:$owner,name:$repository){databaseId name nameWithOwner owner{login}
 issues(first:100,after:$after,states:[OPEN,CLOSED],filterBy:{since:$since},orderBy:{field:CREATED_AT,direction:ASC}){pageInfo{hasNextPage endCursor} nodes{
 databaseId number title state stateReason createdAt updatedAt closedAt body @include(if:$includeBody)
 issueType{id name} labels(first:100){pageInfo{hasNextPage endCursor} nodes{id name color}}
 assignees(first:100){pageInfo{hasNextPage endCursor} nodes{databaseId login}}
 milestone{id number title openIssueCount closedIssueCount}
 }}}}`
const issueRelationsQuery = `query($owner:String!,$repository:String!,$number:Int!,$labelsAfter:String,$assigneesAfter:String){
 viewer{databaseId} repository(owner:$owner,name:$repository){databaseId name nameWithOwner owner{login}
 issue(number:$number){databaseId number
 labels(first:100,after:$labelsAfter){pageInfo{hasNextPage endCursor} nodes{id name color}}
 assignees(first:100,after:$assigneesAfter){pageInfo{hasNextPage endCursor} nodes{databaseId login}}
 }}}`

type IssueGraphQLRequest struct {
	Owner, Repository           string
	After                       string
	Since                       string
	Number                      int
	LabelsAfter, AssigneesAfter string
	IncludeBody                 bool
	ExcludeType                 bool
}

// IssueGraphQL issues only the two bounded, read-only issue operations above.
// The result is untrusted until its viewer and repository have been checked.
func (c *Client) IssueGraphQL(ctx context.Context, req IssueGraphQLRequest) (Response, error) {
	if !c.allowed(req.Owner, req.Repository) || req.Number < 0 {
		return Response{ExitCode: -1, Capability: Unknown}, &Error{Code: "GH_SCOPE_DENIED"}
	}
	for _, cursor := range []string{req.After, req.LabelsAfter, req.AssigneesAfter} {
		if len(cursor) > 2048 || !utf8.ValidString(cursor) || strings.IndexFunc(cursor, unicode.IsControl) >= 0 {
			return Response{ExitCode: -1, Capability: Unknown}, &Error{Code: "GH_SCOPE_DENIED"}
		}
	}
	var query string
	vars := map[string]any{"owner": req.Owner, "repository": req.Repository}
	nullable := func(s string) any {
		if s == "" {
			return nil
		}
		return s
	}
	if req.Number == 0 {
		if req.LabelsAfter != "" || req.AssigneesAfter != "" {
			return Response{ExitCode: -1, Capability: Unknown}, &Error{Code: "GH_SCOPE_DENIED"}
		}
		query = issuePageQuery
		if req.Since != "" {
			parsed, err := time.Parse(time.RFC3339Nano, req.Since)
			if err != nil || parsed.IsZero() || parsed.UTC().Year() < 1 || parsed.UTC().Year() > 9999 || parsed.UTC().Format(time.RFC3339Nano) != req.Since {
				return Response{ExitCode: -1, Capability: Unknown}, &Error{Code: "GH_SCOPE_DENIED"}
			}
			query = issueSincePageQuery
			vars["since"] = req.Since
		}
		if req.ExcludeType {
			query = strings.Replace(query, "issueType{id name}", "", 1)
		}
		vars["after"] = nullable(req.After)
		vars["includeBody"] = req.IncludeBody
	} else {
		if req.After != "" || req.Since != "" || req.IncludeBody || req.ExcludeType {
			return Response{ExitCode: -1, Capability: Unknown}, &Error{Code: "GH_SCOPE_DENIED"}
		}
		query = issueRelationsQuery
		vars["number"] = req.Number
		vars["labelsAfter"] = nullable(req.LabelsAfter)
		vars["assigneesAfter"] = nullable(req.AssigneesAfter)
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
