package github

import (
	"context"
	"encoding/json"
	"strings"
	"unicode"
	"unicode/utf8"
)

type CatalogKind string

const (
	CatalogLabels     CatalogKind = "labels"
	CatalogIssueTypes CatalogKind = "issue_types"
	CatalogMilestones CatalogKind = "milestones"
)
const catalogLabelsQuery = `query($owner:String!,$repository:String!,$after:String){viewer{databaseId} repository(owner:$owner,name:$repository){databaseId name nameWithOwner owner{login} catalog:labels(first:100,after:$after){pageInfo{hasNextPage endCursor} nodes{id name color description isDefault createdAt updatedAt}}}}`
const catalogIssueTypesQuery = `query($owner:String!,$repository:String!,$after:String){viewer{databaseId} repository(owner:$owner,name:$repository){databaseId name nameWithOwner owner{login} catalog:issueTypes(first:100,after:$after){pageInfo{hasNextPage endCursor} nodes{id name color description isEnabled}}}}`
const catalogMilestonesQuery = `query($owner:String!,$repository:String!,$after:String){viewer{databaseId} repository(owner:$owner,name:$repository){databaseId name nameWithOwner owner{login} catalog:milestones(first:100,after:$after,states:[OPEN,CLOSED]){pageInfo{hasNextPage endCursor} nodes{id number title description state createdAt updatedAt closedAt dueOn openIssueCount closedIssueCount}}}}`

type CatalogRequest struct {
	Owner, Repository string
	Kind              CatalogKind
	After             string
}

// CatalogGraphQL issues one fixed catalog query for a configured repository.
// Callers verify viewer, source identity and completeness on every page.
func (c *Client) CatalogGraphQL(ctx context.Context, req CatalogRequest) (Response, error) {
	if !c.allowed(req.Owner, req.Repository) || len(req.After) > 2048 || !utf8.ValidString(req.After) || strings.IndexFunc(req.After, unicode.IsControl) >= 0 {
		return Response{ExitCode: -1, Capability: Unknown}, &Error{Code: "GH_SCOPE_DENIED"}
	}
	var query string
	switch req.Kind {
	case CatalogLabels:
		query = catalogLabelsQuery
	case CatalogIssueTypes:
		query = catalogIssueTypesQuery
	case CatalogMilestones:
		query = catalogMilestonesQuery
	default:
		return Response{ExitCode: -1, Capability: Unknown}, &Error{Code: "GH_SCOPE_DENIED"}
	}
	var after any
	if req.After != "" {
		after = req.After
	}
	payload, err := json.Marshal(struct {
		Query     string         `json:"query"`
		Variables map[string]any `json:"variables"`
	}{query, map[string]any{"owner": req.Owner, "repository": req.Repository, "after": after}})
	if err != nil {
		return Response{ExitCode: -1, Capability: Unknown}, &Error{Code: "GH_SCOPE_INVALID"}
	}
	args := []string{"api", graphqlEndpoint(c.config.Host), "--hostname", c.config.Host, "--method", "POST", "--include", "--header", "Content-Type: application/json", "--input", "-"}
	return c.requestInput(ctx, args, true, payload)
}
