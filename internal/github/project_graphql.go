package github

import (
	"context"
	"encoding/json"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Project fields are paginated; GitHub exposes option and iteration
// configuration as lists. Unknown union members may expose common fields.
const projectSchemaSelection = `viewer{databaseId} OWNER(login:$owner){projectV2(number:$number){
 id number title shortDescription url closed createdAt updatedAt
 owner{__typename ... on Organization{login} ... on User{login}}
 fields(first:100,after:$after){pageInfo{hasNextPage endCursor} nodes{__typename COMMON
 ... on ProjectV2Field{id name dataType createdAt updatedAt}
 ... on ProjectV2SingleSelectField{id name dataType createdAt updatedAt options{id name color description}}
 ... on ProjectV2IterationField{id name dataType createdAt updatedAt configuration{duration startDay iterations{id title startDate duration} completedIterations{id title startDate duration}}}
 }}}}`

type ProjectSchemaRequest struct {
	Owner  string
	Number int
	After  string
}

// ProjectSchemaGraphQL only requests explicitly configured projects. Callers
// verify the authenticated viewer, project owner and identity on every page.
func (c *Client) ProjectSchemaGraphQL(ctx context.Context, req ProjectSchemaRequest) (Response, error) {
	if !strings.EqualFold(req.Owner, c.config.Owner) || req.Number < 1 || c.config.OwnerType == "" {
		return Response{ExitCode: -1, Capability: Unknown}, &Error{Code: "GH_SCOPE_DENIED"}
	}
	allowed := false
	for _, n := range c.config.Projects {
		if n == req.Number {
			allowed = true
			break
		}
	}
	if !allowed || len(req.After) > 2048 || !utf8.ValidString(req.After) || strings.IndexFunc(req.After, unicode.IsControl) >= 0 {
		return Response{ExitCode: -1, Capability: Unknown}, &Error{Code: "GH_SCOPE_DENIED"}
	}
	root := "organization"
	if c.config.OwnerType == "user" {
		root = "user"
	}
	selection := strings.Replace(projectSchemaSelection, "OWNER", root, 1)
	// The public GitHub schema exposes this shared interface. Other hosts keep
	// the established query until their interface capability is verified.
	common := ""
	if strings.EqualFold(c.config.Host, "github.com") {
		common = "... on ProjectV2FieldCommon{id name dataType createdAt updatedAt} ... on ProjectV2MultiSelectField{multiSelectOptions{id name color description}}"
	}
	selection = strings.Replace(selection, "COMMON", common, 1)
	query := `query($owner:String!,$number:Int!,$after:String){` + selection + `}`
	var after any
	if req.After != "" {
		after = req.After
	}
	input, err := json.Marshal(struct {
		Query     string         `json:"query"`
		Variables map[string]any `json:"variables"`
	}{query, map[string]any{"owner": req.Owner, "number": req.Number, "after": after}})
	if err != nil {
		return Response{ExitCode: -1, Capability: Unknown}, &Error{Code: "GH_SCOPE_INVALID"}
	}
	args := []string{"api", graphqlEndpoint(c.config.Host), "--hostname", c.config.Host, "--method", "POST", "--include", "--header", "Content-Type: application/json", "--input", "-"}
	return c.requestInput(ctx, args, true, input)
}
