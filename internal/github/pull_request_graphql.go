package github

import (
	"context"
	"encoding/json"
	"strings"
	"unicode"
	"unicode/utf8"
)

const pullRequestFields = `id number title state isDraft reviewDecision baseRefName headRefName createdAt updatedAt closedAt mergedAt`
const reviewEventFields = `__typename ... on ReviewDismissedEvent{id createdAt previousReviewState review{id}} ... on ReviewRequestedEvent{id createdAt requestedReviewer{__typename ... on User{id login} ... on Bot{id login} ... on Mannequin{id login} ... on Team{id slug} ... on EnterpriseTeam{id slug}}} ... on ReviewRequestRemovedEvent{id createdAt requestedReviewer{__typename ... on User{id login} ... on Bot{id login} ... on Mannequin{id login} ... on Team{id slug} ... on EnterpriseTeam{id slug}}}`
const pullRequestRelations = `labels(first:100){nodes{id name color} pageInfo{hasNextPage endCursor}}
 assignees(first:100){nodes{databaseId login} pageInfo{hasNextPage endCursor}}
 reviews(first:100){nodes{id state createdAt submittedAt author{login __typename}} pageInfo{hasNextPage endCursor}}
 reviewRequests(first:100){nodes{id requestedReviewer{__typename ... on User{id login} ... on Bot{id login} ... on Mannequin{id login} ... on Team{id slug} ... on EnterpriseTeam{id slug}}} pageInfo{hasNextPage endCursor}}
 timelineItems(first:100,itemTypes:[REVIEW_REQUESTED_EVENT,REVIEW_REQUEST_REMOVED_EVENT,REVIEW_DISMISSED_EVENT]){nodes{` + reviewEventFields + `} pageInfo{hasNextPage endCursor}}`
const pullRequestRelationsMore = `labels(first:100,after:$labelsAfter){nodes{id name color} pageInfo{hasNextPage endCursor}}
 assignees(first:100,after:$assigneesAfter){nodes{databaseId login} pageInfo{hasNextPage endCursor}}
 reviews(first:100,after:$reviewsAfter){nodes{id state createdAt submittedAt author{login __typename}} pageInfo{hasNextPage endCursor}}
 reviewRequests(first:100,after:$requestsAfter){nodes{id requestedReviewer{__typename ... on User{id login} ... on Bot{id login} ... on Mannequin{id login} ... on Team{id slug} ... on EnterpriseTeam{id slug}}} pageInfo{hasNextPage endCursor}}
 timelineItems(first:100,after:$eventsAfter,itemTypes:[REVIEW_REQUESTED_EVENT,REVIEW_REQUEST_REMOVED_EVENT,REVIEW_DISMISSED_EVENT]){nodes{` + reviewEventFields + `} pageInfo{hasNextPage endCursor}}`
const pullRequestPageQuery = `query($owner:String!,$repository:String!,$after:String){viewer{databaseId} repository(owner:$owner,name:$repository){databaseId name nameWithOwner owner{login} pullRequests(first:100,after:$after,states:[OPEN,CLOSED,MERGED],orderBy:{field:CREATED_AT,direction:ASC}){nodes{` + pullRequestFields + ` ` + pullRequestRelations + `} pageInfo{hasNextPage endCursor}}}}`
const pullRequestMoreQuery = `query($owner:String!,$repository:String!,$number:Int!,$labelsAfter:String,$assigneesAfter:String,$reviewsAfter:String,$requestsAfter:String,$eventsAfter:String){viewer{databaseId} repository(owner:$owner,name:$repository){databaseId name nameWithOwner owner{login} pullRequest(number:$number){id number ` + pullRequestRelationsMore + `}}}`

type PullRequestGraphQLRequest struct {
	Owner, Repository, After                                              string
	Number                                                                int
	LabelsAfter, AssigneesAfter, ReviewsAfter, RequestsAfter, EventsAfter string
}

// PullRequestGraphQL permits only fixed viewer-bound PR and relation queries.
// Heavy commit, file, diff and comment data is not requested.
func (c *Client) PullRequestGraphQL(ctx context.Context, req PullRequestGraphQLRequest) (Response, error) {
	if !c.allowed(req.Owner, req.Repository) || req.Number < 0 {
		return Response{ExitCode: -1, Capability: Unknown}, &Error{Code: "GH_SCOPE_DENIED"}
	}
	for _, cursor := range []string{req.After, req.LabelsAfter, req.AssigneesAfter, req.ReviewsAfter, req.RequestsAfter, req.EventsAfter} {
		if len(cursor) > 2048 || !utf8.ValidString(cursor) || strings.IndexFunc(cursor, unicode.IsControl) >= 0 {
			return Response{ExitCode: -1, Capability: Unknown}, &Error{Code: "GH_SCOPE_DENIED"}
		}
	}
	nullable := func(s string) any {
		if s == "" {
			return nil
		}
		return s
	}
	variables := map[string]any{"owner": req.Owner, "repository": req.Repository}
	var query string
	if req.Number == 0 {
		if req.LabelsAfter != "" || req.AssigneesAfter != "" || req.ReviewsAfter != "" || req.RequestsAfter != "" || req.EventsAfter != "" {
			return Response{ExitCode: -1, Capability: Unknown}, &Error{Code: "GH_SCOPE_DENIED"}
		}
		query = pullRequestPageQuery
		variables["after"] = nullable(req.After)
	} else {
		if req.After != "" {
			return Response{ExitCode: -1, Capability: Unknown}, &Error{Code: "GH_SCOPE_DENIED"}
		}
		query = pullRequestMoreQuery
		variables["number"] = req.Number
		variables["labelsAfter"] = nullable(req.LabelsAfter)
		variables["assigneesAfter"] = nullable(req.AssigneesAfter)
		variables["reviewsAfter"] = nullable(req.ReviewsAfter)
		variables["requestsAfter"] = nullable(req.RequestsAfter)
		variables["eventsAfter"] = nullable(req.EventsAfter)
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
