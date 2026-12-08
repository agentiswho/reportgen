package comments

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/agentiswho/reportgen/internal/github"
)

// GraphQLSource executes the fixed read-only comment query. Each response is
// untrusted until the viewer, repository, issue and connection are validated.
type GraphQLSource interface {
	Host() string
	CommentGraphQL(context.Context, github.CommentGraphQLRequest) (github.Response, error)
}

type graphSource struct{ source GraphQLSource }

// CollectVerified collects comments only from responses that bind the viewer,
// repository and issue identity on every page. GraphQL does not expose a since
// argument for this connection, so it reads the entire connection and returns
// the current full observation. Failed scans retain the supplied previous data.
func CollectVerified(ctx context.Context, source GraphQLSource, scope Scope, previous []Comment) (Result, error) {
	if !scope.Enabled {
		return Collect(ctx, nil, scope, previous)
	}
	if source == nil || !strings.EqualFold(source.Host(), scope.Host) {
		return Result{}, ErrInvalid
	}
	return collect(ctx, graphSource{source}, scope, previous, true)
}

func (g graphSource) CommentPage(ctx context.Context, scope Scope, number int, cursor string) (Page, error) {
	response, err := g.source.CommentGraphQL(ctx, github.CommentGraphQLRequest{Owner: scope.Owner, Repository: scope.Repository, IssueNumber: scope.IssueNumber, After: cursor})
	if err != nil {
		return Page{}, ErrSource
	}
	if response.Status != 200 || response.Capability != github.Supported || response.Partial || len(response.GraphQLErrors) > 0 || len(response.Body) > 16<<20 || !github.ValidSourceJSON(response.Body) {
		return Page{}, ErrSource
	}
	var envelope struct {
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
				ID       json.Number `json:"databaseId"`
				Number   int         `json:"number"`
				Comments *struct {
					PageInfo *struct {
						HasNext *bool           `json:"hasNextPage"`
						End     json.RawMessage `json:"endCursor"`
					} `json:"pageInfo"`
					Nodes []struct {
						ID      json.Number `json:"databaseId"`
						Body    *string     `json:"body"`
						Created string      `json:"createdAt"`
						Updated string      `json:"updatedAt"`
					} `json:"nodes"`
				} `json:"comments"`
			} `json:"issue"`
		} `json:"repository"`
	}
	if json.Unmarshal(response.Body, &envelope) != nil || envelope.Viewer == nil || envelope.Repository == nil || envelope.Repository.Owner == nil || envelope.Repository.Issue == nil || envelope.Repository.Issue.Comments == nil {
		return Page{}, ErrSource
	}
	r := envelope.Repository
	issue := r.Issue
	conn := issue.Comments
	if string(envelope.Viewer.ID) != scope.PrincipalID || string(r.ID) != scope.RepositoryID || !strings.EqualFold(r.Name, scope.Repository) || !strings.EqualFold(r.Owner.Login, scope.Owner) || !strings.EqualFold(r.FullName, scope.Owner+"/"+scope.Repository) || string(issue.ID) != scope.IssueID || issue.Number != scope.IssueNumber || conn.Nodes == nil || len(conn.Nodes) > 100 || conn.PageInfo == nil || conn.PageInfo.HasNext == nil || len(conn.PageInfo.End) == 0 {
		return Page{}, ErrSource
	}
	next := ""
	if string(conn.PageInfo.End) != "null" {
		if json.Unmarshal(conn.PageInfo.End, &next) != nil || !validCursor(next) {
			return Page{}, ErrSource
		}
	}
	if *conn.PageInfo.HasNext && next == "" {
		return Page{}, ErrSource
	}
	if !*conn.PageInfo.HasNext {
		next = ""
	}
	items := make([]Comment, 0, len(conn.Nodes))
	for _, node := range conn.Nodes {
		if node.Body == nil {
			return Page{}, ErrSource
		}
		created, e1 := time.Parse(time.RFC3339Nano, node.Created)
		updated, e2 := time.Parse(time.RFC3339Nano, node.Updated)
		if e1 != nil || e2 != nil {
			return Page{}, ErrSource
		}
		comment, e := NewComment(string(node.ID), scope.IssueID, created, updated, *node.Body)
		if e != nil {
			return Page{}, ErrSource
		}
		items = append(items, comment)
	}
	return Page{Host: scope.Host, Owner: r.Owner.Login, Repository: r.Name, RepositoryID: string(r.ID), IssueID: string(issue.ID), IssueNumber: issue.Number, PrincipalID: string(envelope.Viewer.ID), Page: number, Capability: "supported", Items: items, HasNext: conn.PageInfo.HasNext, NextCursor: next}, nil
}
