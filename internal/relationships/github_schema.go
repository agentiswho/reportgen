package relationships

import (
	"context"
	"encoding/json"
	"strings"
	"unicode/utf8"

	"github.com/agentiswho/reportgen/internal/github"
)

type relationshipSchemaSource interface {
	IssueRelationshipSchemaGraphQL(context.Context, github.IssueRelationshipRequest) (github.Response, error)
}

// verifyUnsupported inspects schema field names only in memory. It does not
// return or retain them and it never requests a target issue or repository.
func (s *GitHubSource) verifyUnsupported(ctx context.Context, source relationshipSchemaSource, ref Reference, kind Kind, missing string) (Page, error) {
	if err := ctx.Err(); err != nil {
		return Page{}, err
	}
	if !strings.EqualFold(s.Client.Host(), s.Host) {
		return Page{}, ErrInvalid
	}
	response, err := source.IssueRelationshipSchemaGraphQL(ctx, github.IssueRelationshipRequest{Owner: s.Owner, Repository: s.Repository, Number: s.Number, Kind: string(kind)})
	if canceled := ctx.Err(); canceled != nil {
		return Page{}, canceled
	}
	if err != nil {
		return Page{}, safeTransportError(err)
	}
	if !strings.EqualFold(s.Client.Host(), s.Host) || response.Status != 200 || response.Partial || len(response.GraphQLErrors) != 0 || !utf8.Valid(response.Body) {
		return Page{}, ErrInvalid
	}
	var data struct {
		Viewer *struct {
			ID json.Number `json:"databaseId"`
		} `json:"viewer"`
		Repository *struct {
			ID       json.Number `json:"databaseId"`
			Name     string      `json:"name"`
			FullName string      `json:"nameWithOwner"`
			Owner    *struct {
				Login string `json:"login"`
			} `json:"owner"`
			Issue *struct {
				ID     json.Number `json:"databaseId"`
				Number int         `json:"number"`
			} `json:"issue"`
		} `json:"repository"`
		Type *struct {
			Name   string `json:"name"`
			Fields []*struct {
				Name *string `json:"name"`
			} `json:"fields"`
		} `json:"__type"`
	}
	if json.Unmarshal(response.Body, &data) != nil || data.Viewer == nil || data.Repository == nil || data.Repository.Owner == nil || data.Repository.Issue == nil || data.Type == nil || data.Type.Name != "Issue" || len(data.Type.Fields) < 2 || len(data.Type.Fields) > 4096 {
		return Page{}, ErrInvalid
	}
	r := data.Repository
	if string(data.Viewer.ID) != s.Principal || string(r.ID) != ref.RepositoryID || string(r.Issue.ID) != ref.IssueID || r.Issue.Number != s.Number || !strings.EqualFold(r.Name, s.Repository) || !strings.EqualFold(r.Owner.Login, s.Owner) || !strings.EqualFold(r.FullName, s.Owner+"/"+s.Repository) {
		return Page{}, ErrInvalid
	}
	seen := make(map[string]bool, len(data.Type.Fields))
	for _, entry := range data.Type.Fields {
		if err := ctx.Err(); err != nil {
			return Page{}, err
		}
		if entry == nil || entry.Name == nil || !graphFieldName(*entry.Name) || seen[*entry.Name] {
			return Page{}, ErrInvalid
		}
		seen[*entry.Name] = true
	}
	if !seen["databaseId"] || !seen["number"] || seen[missing] {
		return Page{}, ErrInvalid
	}
	return Page{Source: ref, Kind: kind, Capability: "unsupported"}, nil
}

func graphFieldName(name string) bool {
	if len(name) == 0 || len(name) > 256 {
		return false
	}
	for i, c := range name {
		if c == '_' || c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || i > 0 && c >= '0' && c <= '9' {
			continue
		}
		return false
	}
	return true
}
