package relationships

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/agentiswho/reportgen/internal/github"
)

type RelationshipGraphSource interface {
	Host() string
	IssueRelationshipGraphQL(context.Context, github.IssueRelationshipRequest) (github.Response, error)
}

// ErrRelationshipUnsupported identifies a missing schema field. A schema
// failure does not establish access to, or capability for, a particular issue.
var ErrRelationshipUnsupported = errors.New("RELATIONSHIP_UNSUPPORTED")

// GitHubSource binds requests to one retained source and a known principal.
// Targets maps already retained issue IDs to their repository identities; it
// must not be populated by fetching target repositories for this operation.
type GitHubSource struct {
	Client                             RelationshipGraphSource
	Host, Owner, Repository, Principal string
	Source                             Reference
	Number                             int
	Targets                            map[string]Reference
}

func (s *GitHubSource) RelationshipPage(ctx context.Context, ref Reference, kind Kind, after string) (Page, error) {
	if s == nil || s.Client == nil || !strings.EqualFold(s.Client.Host(), s.Host) || !validID(s.Principal) || !validRef(s.Source) || ref != s.Source || !validKind(kind) || !validCursor(after) || kind == Parent && after != "" {
		return Page{}, ErrInvalid
	}
	response, err := s.Client.IssueRelationshipGraphQL(ctx, github.IssueRelationshipRequest{Owner: s.Owner, Repository: s.Repository, Number: s.Number, Kind: string(kind), After: after})
	field := map[Kind]string{Parent: "parent", Child: "subIssues", BlockedBy: "blockedBy", Blocking: "blocking"}[kind]
	denied := false
	if err != nil {
		if ctx.Err() != nil {
			return Page{}, ctx.Err()
		}
		var transport *github.Error
		if errors.As(err, &transport) && transport.Code == "GH_REQUEST_FAILED" && response.Status == 200 && !response.Partial && len(response.GraphQLErrors) > 0 {
			unsupported := true
			for _, problem := range response.GraphQLErrors {
				if problem.Type != "RELATIONSHIP_FIELD_UNSUPPORTED:"+field {
					unsupported = false
				}
			}
			if unsupported {
				if after == "" {
					if schema, ok := s.Client.(relationshipSchemaSource); ok {
						return s.verifyUnsupported(ctx, schema, ref, kind, field)
					}
				}
				return Page{}, ErrRelationshipUnsupported
			}
		}
		if errors.As(err, &transport) && transport.Code == "GH_PARTIAL" && response.Status == 200 && response.Partial && len(response.GraphQLErrors) > 0 {
			denied = true
			for _, problem := range response.GraphQLErrors {
				if problem.Type != "FORBIDDEN" || strings.Join(problem.Path, "/") != "repository/issue/"+field {
					denied = false
				}
			}
		}
		// Return only fixed transport codes. An arbitrary source error might
		// contain repository data and must never escape this boundary.
		if safe := safeTransportError(err); safe != ErrInvalid {
			return Page{}, safe
		}
		if !denied {
			return Page{}, ErrInvalid
		}
	}
	if response.Status != 200 || !denied && (response.Partial || len(response.GraphQLErrors) != 0) || !utf8.Valid(response.Body) {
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
				ID        json.Number     `json:"databaseId"`
				Number    int             `json:"number"`
				Parent    json.RawMessage `json:"parent"`
				SubIssues json.RawMessage `json:"subIssues"`
				BlockedBy json.RawMessage `json:"blockedBy"`
				Blocking  json.RawMessage `json:"blocking"`
			} `json:"issue"`
		} `json:"repository"`
	}
	if json.Unmarshal(response.Body, &data) != nil || data.Viewer == nil || data.Repository == nil || data.Repository.Owner == nil || data.Repository.Issue == nil {
		return Page{}, ErrInvalid
	}
	r := data.Repository
	if string(data.Viewer.ID) != s.Principal || string(r.ID) != ref.RepositoryID || string(r.Issue.ID) != ref.IssueID || r.Issue.Number != s.Number || !strings.EqualFold(r.Name, s.Repository) || !strings.EqualFold(r.Owner.Login, s.Owner) || !strings.EqualFold(r.FullName, s.Owner+"/"+s.Repository) {
		return Page{}, ErrInvalid
	}
	page := Page{Source: ref, Kind: kind, Capability: "supported", Targets: []Reference{}}
	add := func(raw json.RawMessage) error {
		var target *struct {
			ID json.Number `json:"databaseId"`
		}
		if json.Unmarshal(raw, &target) != nil || target == nil || !validID(string(target.ID)) {
			return ErrInvalid
		}
		resolved, ok := s.Targets[string(target.ID)]
		if !ok {
			page.MissingTargets = true
			return nil
		}
		if !validRef(resolved) || resolved.IssueID != string(target.ID) {
			return ErrInvalid
		}
		page.Targets = append(page.Targets, resolved)
		return nil
	}
	var raw json.RawMessage
	switch kind {
	case Parent:
		raw = r.Issue.Parent
	case Child:
		raw = r.Issue.SubIssues
	case BlockedBy:
		raw = r.Issue.BlockedBy
	case Blocking:
		raw = r.Issue.Blocking
	}
	if denied {
		if string(raw) != "null" {
			return Page{}, ErrInvalid
		}
		return Page{Source: ref, Kind: kind, Capability: "permission_denied"}, nil
	}
	if len(raw) == 0 {
		return Page{}, ErrInvalid
	}
	if kind == Parent {
		if string(raw) != "null" {
			if err := add(raw); err != nil {
				return Page{}, err
			}
		}
		page.Complete = true
		return page, nil
	}
	var connection struct {
		PageInfo *struct {
			HasNext *bool           `json:"hasNextPage"`
			End     json.RawMessage `json:"endCursor"`
		} `json:"pageInfo"`
		Nodes []json.RawMessage `json:"nodes"`
	}
	if json.Unmarshal(raw, &connection) != nil || connection.PageInfo == nil || connection.PageInfo.HasNext == nil || len(connection.PageInfo.End) == 0 || connection.Nodes == nil || len(connection.Nodes) > 100 {
		return Page{}, ErrInvalid
	}
	for _, node := range connection.Nodes {
		if err := add(node); err != nil {
			return Page{}, err
		}
	}
	if *connection.PageInfo.HasNext {
		if len(connection.Nodes) == 0 || json.Unmarshal(connection.PageInfo.End, &page.Next) != nil || page.Next == "" || !validCursor(page.Next) {
			return Page{}, ErrInvalid
		}
	} else {
		var end *string
		if json.Unmarshal(connection.PageInfo.End, &end) != nil || end != nil && !validCursor(*end) {
			return Page{}, ErrInvalid
		}
		page.Complete = true
	}
	return page, nil
}

func safeTransportError(err error) error {
	var transport *github.Error
	if errors.As(err, &transport) {
		switch transport.Code {
		case "GH_AUTH_REQUIRED", "GH_PERMISSION_DENIED", "GH_RATE_LIMITED", "GH_DISABLED":
			return &github.Error{Code: transport.Code}
		}
	}
	return ErrInvalid
}
