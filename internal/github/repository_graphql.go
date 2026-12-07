package github

import (
	"context"
	"encoding/json"
	"strings"
	"unicode"
	"unicode/utf8"
)

const orgRepositoriesQuery = `query($owner:String!,$after:String){viewer{databaseId} owner:organization(login:$owner){__typename databaseId login repositories(first:100,after:$after,orderBy:{field:NAME,direction:ASC}){pageInfo{hasNextPage endCursor} nodes{databaseId name}}}}`
const userRepositoriesQuery = `query($owner:String!,$after:String){viewer{databaseId} owner:user(login:$owner){__typename databaseId login repositories(first:100,after:$after,ownerAffiliations:OWNER,orderBy:{field:NAME,direction:ASC}){pageInfo{hasNextPage endCursor} nodes{databaseId name}}}}`
const repositoryDetailsQuery = `query($owner:String!,$name:String!){viewer{databaseId} repository(owner:$owner,name:$name){databaseId name nameWithOwner visibility isArchived url owner{__typename login ... on User{databaseId} ... on Organization{databaseId}}}}`

type RepositoryGraphQLRequest struct{ Owner, Repository, After string }

// RepositoryGraphQL restricts discovery to fixed viewer-bound queries. The
// detail query is permitted only for an explicitly allowed repository name.
func (c *Client) RepositoryGraphQL(ctx context.Context, req RepositoryGraphQLRequest) (Response, error) {
	if !strings.EqualFold(req.Owner, c.config.Owner) || (c.config.OwnerType != "organization" && c.config.OwnerType != "user") || len(req.After) > 2048 || !utf8.ValidString(req.After) || strings.IndexFunc(req.After, unicode.IsControl) >= 0 {
		return Response{ExitCode: -1, Capability: Unknown}, &Error{Code: "GH_SCOPE_DENIED"}
	}
	query := orgRepositoriesQuery
	if c.config.OwnerType == "user" {
		query = userRepositoriesQuery
	}
	variables := map[string]any{"owner": c.config.Owner}
	if req.Repository != "" {
		if req.After != "" || !c.allowed(req.Owner, req.Repository) {
			return Response{ExitCode: -1, Capability: Unknown}, &Error{Code: "GH_SCOPE_DENIED"}
		}
		query = repositoryDetailsQuery
		variables["name"] = req.Repository
	} else {
		if req.After == "" {
			variables["after"] = nil
		} else {
			variables["after"] = req.After
		}
	}
	input, err := json.Marshal(struct {
		Query     string         `json:"query"`
		Variables map[string]any `json:"variables"`
	}{query, variables})
	if err != nil {
		return Response{ExitCode: -1, Capability: Unknown}, &Error{Code: "GH_SCOPE_INVALID"}
	}
	args := []string{"api", graphqlEndpoint(c.config.Host), "--hostname", c.config.Host, "--method", "POST", "--include", "--header", "Content-Type: application/json", "--input", "-"}
	return c.requestInput(ctx, args, true, input)
}
