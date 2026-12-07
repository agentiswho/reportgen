package github

import (
	"context"
	"encoding/json"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Only timeline types belonging to the selected Issue are requested. Closer,
// cross-repository references, comments, bodies and actors are not selected.
const issueTimelineQuery = `query($owner:String!,$repository:String!,$number:Int!,$after:String,$since:DateTime){
 viewer{databaseId} repository(owner:$owner,name:$repository){databaseId name nameWithOwner owner{login}
 issue(number:$number){databaseId number timelineItems(first:100,after:$after,since:$since,itemTypes:[CLOSED_EVENT,REOPENED_EVENT,ASSIGNED_EVENT,UNASSIGNED_EVENT,LABELED_EVENT,UNLABELED_EVENT,MILESTONED_EVENT,DEMILESTONED_EVENT]){pageInfo{hasNextPage endCursor} nodes{__typename
 ... on ClosedEvent{id createdAt}
 ... on ReopenedEvent{id createdAt}
 ... on AssignedEvent{id createdAt assignee{__typename ... on User{id login} ... on Bot{id login} ... on Mannequin{id login} ... on Organization{id login}}}
 ... on UnassignedEvent{id createdAt assignee{__typename ... on User{id login} ... on Bot{id login} ... on Mannequin{id login} ... on Organization{id login}}}
 ... on LabeledEvent{id createdAt label{id name color}}
 ... on UnlabeledEvent{id createdAt label{id name color}}
 ... on MilestonedEvent{id createdAt milestoneTitle}
 ... on DemilestonedEvent{id createdAt milestoneTitle}
 }}}}}`

type IssueTimelineRequest struct {
	Owner, Repository string
	Number            int
	After             string
	Since             *time.Time
}

// IssueTimelineGraphQL permits one configured Issue and a validated cursor.
// Its consumer must verify the viewer, repository and Issue on every page.
func (c *Client) IssueTimelineGraphQL(ctx context.Context, req IssueTimelineRequest) (Response, error) {
	if !c.allowed(req.Owner, req.Repository) || req.Number < 1 || int64(req.Number) > 2147483647 || len(req.After) > 2048 || !utf8.ValidString(req.After) || strings.IndexFunc(req.After, unicode.IsControl) >= 0 || req.Since != nil && (req.Since.IsZero() || req.Since.UTC().Year() < 1 || req.Since.UTC().Year() > 9999) {
		return Response{ExitCode: -1, Capability: Unknown}, &Error{Code: "GH_SCOPE_DENIED"}
	}
	var after, since any
	if req.After != "" {
		after = req.After
	}
	if req.Since != nil {
		since = req.Since.UTC().Format(time.RFC3339Nano)
	}
	payload, err := json.Marshal(struct {
		Query     string         `json:"query"`
		Variables map[string]any `json:"variables"`
	}{issueTimelineQuery, map[string]any{"owner": req.Owner, "repository": req.Repository, "number": req.Number, "after": after, "since": since}})
	if err != nil {
		return Response{ExitCode: -1, Capability: Unknown}, &Error{Code: "GH_SCOPE_INVALID"}
	}
	args := []string{"api", graphqlEndpoint(c.config.Host), "--hostname", c.config.Host, "--method", "POST", "--include", "--header", "Content-Type: application/json", "--input", "-"}
	return c.requestInput(ctx, args, true, payload)
}
