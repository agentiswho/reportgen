// Package pullrequests collects complete PR and review evidence without bodies.
package pullrequests

import (
	"context"
	"encoding/json"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/agentiswho/reportgen/internal/github"
	"github.com/agentiswho/reportgen/internal/issues"
)

type Source interface {
	Host() string
	PullRequestGraphQL(context.Context, github.PullRequestGraphQLRequest) (github.Response, error)
}
type Scope struct {
	Host, Owner, Repository string
	Include, Exclude        []string
}
type Actor struct {
	Type  string `json:"type"`
	Login string `json:"login"`
}
type Review struct {
	ID          string  `json:"id"`
	State       string  `json:"state"`
	CreatedAt   string  `json:"created_at"`
	SubmittedAt *string `json:"submitted_at"`
	Author      *Actor  `json:"author"`
}
type Reviewer struct {
	ID   string `json:"id"`
	Type string `json:"type"`
	Name string `json:"name"`
}
type ReviewRequest struct {
	ID          string    `json:"id"`
	Reviewer    *Reviewer `json:"reviewer"`
	RequestedAt *string   `json:"requested_at"`
	TimeStatus  string    `json:"time_status"`
}
type ReviewRequestEvent struct {
	ID        string    `json:"id"`
	Action    string    `json:"action"`
	CreatedAt string    `json:"created_at"`
	Reviewer  *Reviewer `json:"reviewer"`
}
type ReviewDismissalEvent struct {
	ID                  string  `json:"id"`
	CreatedAt           string  `json:"created_at"`
	PreviousReviewState string  `json:"previous_review_state"`
	ReviewID            *string `json:"review_id"`
}
type IssueReference struct {
	ID           string `json:"id"`
	Number       int    `json:"number"`
	RepositoryID string `json:"repository_id"`
	Owner        string `json:"owner"`
	Repository   string `json:"repository"`
}
type PullRequest struct {
	ID                           string                 `json:"id"`
	Number                       int                    `json:"number"`
	Title                        string                 `json:"title"`
	State                        string                 `json:"state"`
	Draft                        bool                   `json:"draft"`
	ReviewDecision               *string                `json:"review_decision"`
	ReviewDecisionTimeStatus     string                 `json:"review_decision_time_status"`
	BaseBranch                   string                 `json:"base_branch"`
	HeadBranch                   string                 `json:"head_branch"`
	CreatedAt                    string                 `json:"created_at"`
	UpdatedAt                    string                 `json:"updated_at"`
	ClosedAt                     *string                `json:"closed_at"`
	MergedAt                     *string                `json:"merged_at"`
	Labels                       []issues.Label         `json:"labels"`
	Assignees                    []issues.Assignee      `json:"assignees"`
	Reviews                      []Review               `json:"reviews"`
	ReviewRequests               []ReviewRequest        `json:"review_requests"`
	ReviewRequestEvents          []ReviewRequestEvent   `json:"review_request_events"`
	ReviewRequestHistoryStatus   string                 `json:"review_request_history_status"`
	ReviewDismissalEvents        []ReviewDismissalEvent `json:"review_dismissal_events"`
	ReviewDismissalHistoryStatus string                 `json:"review_dismissal_history_status"`
	ClosingIssues                []IssueReference       `json:"closing_issues"`
	ClosingIssuesStatus          string                 `json:"closing_issues_status"`
	OutOfScopeClosingIssues      *int                   `json:"out_of_scope_closing_issues"`
}
type Snapshot struct {
	Repository   issues.Repository `json:"repository"`
	PullRequests []PullRequest     `json:"pull_requests"`
}
type Error struct{ Code string }

func (e *Error) Error() string { return e.Code }
func fail(code string) error   { return &Error{Code: code} }
func numericID(n json.Number) (string, error) {
	s := string(n)
	if s == "" || len(s) > 19 || s[0] == '0' {
		return "", fail("SOURCE_INVALID")
	}
	if _, err := strconv.ParseUint(s, 10, 63); err != nil {
		return "", fail("SOURCE_INVALID")
	}
	return s, nil
}
func opaqueID(prefix, value string) (string, error) {
	if value == "" || len(value) > 256 {
		return "", fail("SOURCE_INVALID")
	}
	for _, r := range value {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-' || r == '=' || r == '+' || r == '/') {
			return "", fail("SOURCE_INVALID")
		}
	}
	return prefix + value, nil
}
func validText(s string, max int) bool { return s != "" && len(s) <= max && utf8.ValidString(s) }
func validTime(s string) bool          { _, err := time.Parse(time.RFC3339Nano, s); return err == nil }
func hasFields(raw json.RawMessage, keys ...string) bool {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || fields == nil {
		return false
	}
	for _, key := range keys {
		if _, ok := fields[key]; !ok {
			return false
		}
	}
	return true
}

func isNullField(raw json.RawMessage, key string) bool {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return true
	}
	return string(fields[key]) == "null"
}

type pageInfo struct {
	HasNext  *bool   `json:"hasNextPage"`
	End      *string `json:"endCursor"`
	complete bool
}

func (p *pageInfo) UnmarshalJSON(data []byte) error {
	type plain pageInfo
	var v plain
	if err := json.Unmarshal(data, &v); err != nil {
		return err
	}
	*p = pageInfo(v)
	p.complete = hasFields(data, "hasNextPage", "endCursor")
	return nil
}

type connection struct {
	Nodes    []json.RawMessage `json:"nodes"`
	PageInfo *pageInfo         `json:"pageInfo"`
}

func cursor(c *connection, seen map[string]bool) (string, error) {
	if c == nil || c.Nodes == nil || len(c.Nodes) > 100 || c.PageInfo == nil || !c.PageInfo.complete || c.PageInfo.HasNext == nil {
		return "", fail("SOURCE_INCOMPLETE")
	}
	if !*c.PageInfo.HasNext {
		return "", nil
	}
	if len(c.Nodes) == 0 || c.PageInfo.End == nil {
		return "", fail("SOURCE_INCOMPLETE")
	}
	v := *c.PageInfo.End
	if v == "" || len(v) > 2048 || !utf8.ValidString(v) || strings.IndexFunc(v, unicode.IsControl) >= 0 {
		return "", fail("SOURCE_INCOMPLETE")
	}
	if seen[v] {
		return "", fail("SOURCE_INCONSISTENT")
	}
	seen[v] = true
	return v, nil
}

type rawPR struct {
	ID           string      `json:"id"`
	Number       int         `json:"number"`
	Title        string      `json:"title"`
	State        string      `json:"state"`
	Draft        *bool       `json:"isDraft"`
	Decision     *string     `json:"reviewDecision"`
	Base         string      `json:"baseRefName"`
	Head         string      `json:"headRefName"`
	Created      string      `json:"createdAt"`
	Updated      string      `json:"updatedAt"`
	Closed       *string     `json:"closedAt"`
	Merged       *string     `json:"mergedAt"`
	Labels       *connection `json:"labels"`
	Assignees    *connection `json:"assignees"`
	Reviews      *connection `json:"reviews"`
	Requests     *connection `json:"reviewRequests"`
	Events       *connection `json:"timelineItems"`
	coreComplete bool
}

func (p *rawPR) UnmarshalJSON(data []byte) error {
	type plain rawPR
	var v plain
	if err := json.Unmarshal(data, &v); err != nil {
		return err
	}
	*p = rawPR(v)
	p.coreComplete = hasFields(data, "id", "number", "title", "state", "isDraft", "reviewDecision", "baseRefName", "headRefName", "createdAt", "updatedAt", "closedAt", "mergedAt", "labels", "assignees", "reviews", "reviewRequests", "timelineItems")
	return nil
}

type graphEnvelope struct {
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
		PullRequests *connection `json:"pullRequests"`
		PullRequest  *rawPR      `json:"pullRequest"`
	} `json:"repository"`
}

func fetch(ctx context.Context, source Source, request github.PullRequestGraphQLRequest, scope Scope, principal, expectedRepo string) (graphEnvelope, error) {
	if err := ctx.Err(); err != nil {
		return graphEnvelope{}, err
	}
	response, err := source.PullRequestGraphQL(ctx, request)
	if canceled := ctx.Err(); canceled != nil {
		return graphEnvelope{}, canceled
	}
	if err != nil {
		return graphEnvelope{}, err
	}
	if response.Status != 200 || response.Partial || len(response.GraphQLErrors) > 0 || !utf8.Valid(response.Body) {
		return graphEnvelope{}, fail("SOURCE_INCOMPLETE")
	}
	var envelope graphEnvelope
	if json.Unmarshal(response.Body, &envelope) != nil || envelope.Viewer == nil || envelope.Repository == nil || envelope.Repository.Owner == nil {
		return graphEnvelope{}, fail("SOURCE_INCOMPLETE")
	}
	viewer, err := numericID(envelope.Viewer.ID)
	if err != nil || viewer != principal {
		return graphEnvelope{}, fail("SOURCE_PRINCIPAL_MISMATCH")
	}
	r := envelope.Repository
	id, err := numericID(r.ID)
	if err != nil || expectedRepo != "" && id != expectedRepo || !strings.EqualFold(r.Name, scope.Repository) || !strings.EqualFold(r.Owner.Login, scope.Owner) || !strings.EqualFold(r.FullName, scope.Owner+"/"+scope.Repository) {
		return graphEnvelope{}, fail("SOURCE_SCOPE_MISMATCH")
	}
	return envelope, nil
}

type accumulator struct {
	item PullRequest
	seen [5]map[string]bool
}

func newAccumulator(raw rawPR) (*accumulator, error) {
	id, err := opaqueID("pr:", raw.ID)
	if err != nil {
		return nil, err
	}
	if !raw.coreComplete || raw.Number <= 0 || !validText(raw.Title, 4096) || raw.Draft == nil || raw.State != "OPEN" && raw.State != "CLOSED" && raw.State != "MERGED" || !validText(raw.Base, 1024) || !validText(raw.Head, 1024) || !validTime(raw.Created) || !validTime(raw.Updated) || raw.Closed != nil && !validTime(*raw.Closed) || raw.Merged != nil && !validTime(*raw.Merged) {
		return nil, fail("SOURCE_INVALID")
	}
	if raw.State == "MERGED" && (raw.Merged == nil || raw.Closed == nil) || raw.State == "CLOSED" && (raw.Closed == nil || raw.Merged != nil) || raw.State == "OPEN" && (raw.Closed != nil || raw.Merged != nil) {
		return nil, fail("SOURCE_INCOMPLETE")
	}
	created, _ := time.Parse(time.RFC3339Nano, raw.Created)
	updated, _ := time.Parse(time.RFC3339Nano, raw.Updated)
	if updated.Before(created) {
		return nil, fail("SOURCE_INCONSISTENT")
	}
	for _, value := range []*string{raw.Closed, raw.Merged} {
		if value != nil {
			stamp, _ := time.Parse(time.RFC3339Nano, *value)
			if stamp.Before(created) || stamp.After(updated) {
				return nil, fail("SOURCE_INCONSISTENT")
			}
		}
	}
	if raw.Decision != nil && *raw.Decision != "APPROVED" && *raw.Decision != "CHANGES_REQUESTED" && *raw.Decision != "REVIEW_REQUIRED" {
		return nil, fail("SOURCE_INVALID")
	}
	a := &accumulator{item: PullRequest{ID: id, Number: raw.Number, Title: raw.Title, State: strings.ToLower(raw.State), Draft: *raw.Draft, ReviewDecision: raw.Decision, ReviewDecisionTimeStatus: "not_collected", BaseBranch: raw.Base, HeadBranch: raw.Head, CreatedAt: raw.Created, UpdatedAt: raw.Updated, ClosedAt: raw.Closed, MergedAt: raw.Merged, Labels: []issues.Label{}, Assignees: []issues.Assignee{}, Reviews: []Review{}, ReviewRequests: []ReviewRequest{}, ReviewRequestEvents: []ReviewRequestEvent{}, ReviewRequestHistoryStatus: "collected", ReviewDismissalEvents: []ReviewDismissalEvent{}, ReviewDismissalHistoryStatus: "collected", ClosingIssues: []IssueReference{}, ClosingIssuesStatus: "not_collected"}}
	for i := range a.seen {
		a.seen[i] = map[string]bool{}
	}
	return a, nil
}
func (a *accumulator) add(kind int, nodes []json.RawMessage) error {
	for _, raw := range nodes {
		var key string
		switch kind {
		case 0:
			if !hasFields(raw, "id", "name", "color") || isNullField(raw, "color") {
				return fail("SOURCE_INCOMPLETE")
			}
			var v struct{ ID, Name, Color string }
			if json.Unmarshal(raw, &v) != nil {
				return fail("SOURCE_INVALID")
			}
			id, err := opaqueID("node:", v.ID)
			if err != nil || !validText(v.Name, 512) || len(v.Color) > 32 || !utf8.ValidString(v.Color) {
				return fail("SOURCE_INVALID")
			}
			key = id
			a.item.Labels = append(a.item.Labels, issues.Label{ID: id, Name: v.Name, Color: v.Color})
		case 1:
			if !hasFields(raw, "databaseId", "login") {
				return fail("SOURCE_INCOMPLETE")
			}
			var v struct {
				ID    json.Number `json:"databaseId"`
				Login string      `json:"login"`
			}
			if json.Unmarshal(raw, &v) != nil {
				return fail("SOURCE_INVALID")
			}
			id, err := numericID(v.ID)
			if err != nil || !validText(v.Login, 256) {
				return fail("SOURCE_INVALID")
			}
			key = id
			a.item.Assignees = append(a.item.Assignees, issues.Assignee{ID: id, Login: v.Login})
		case 2:
			if !hasFields(raw, "id", "state", "createdAt", "submittedAt", "author") {
				return fail("SOURCE_INCOMPLETE")
			}
			var v struct {
				ID, State string
				Created   string          `json:"createdAt"`
				Submitted *string         `json:"submittedAt"`
				Author    json.RawMessage `json:"author"`
			}
			if json.Unmarshal(raw, &v) != nil {
				return fail("SOURCE_INVALID")
			}
			id, err := opaqueID("review:", v.ID)
			if err != nil || !validTime(v.Created) || v.Submitted != nil && !validTime(*v.Submitted) {
				return fail("SOURCE_INVALID")
			}
			created, _ := time.Parse(time.RFC3339Nano, v.Created)
			prCreated, _ := time.Parse(time.RFC3339Nano, a.item.CreatedAt)
			if created.Before(prCreated) {
				return fail("SOURCE_INCONSISTENT")
			}
			if v.Submitted != nil {
				submitted, _ := time.Parse(time.RFC3339Nano, *v.Submitted)
				if submitted.Before(created) {
					return fail("SOURCE_INCONSISTENT")
				}
			}
			switch v.State {
			case "PENDING", "COMMENTED", "APPROVED", "CHANGES_REQUESTED", "DISMISSED":
			default:
				return fail("SOURCE_INVALID")
			}
			var author *Actor
			if string(v.Author) != "null" {
				if !hasFields(v.Author, "login", "__typename") {
					return fail("SOURCE_INCOMPLETE")
				}
				var av struct {
					Login string `json:"login"`
					Type  string `json:"__typename"`
				}
				if json.Unmarshal(v.Author, &av) != nil || !validText(av.Login, 256) || !validText(av.Type, 64) {
					return fail("SOURCE_INVALID")
				}
				author = &Actor{Type: av.Type, Login: av.Login}
			}
			key = id
			a.item.Reviews = append(a.item.Reviews, Review{ID: id, State: v.State, CreatedAt: v.Created, SubmittedAt: v.Submitted, Author: author})
		case 3:
			if !hasFields(raw, "id", "requestedReviewer") {
				return fail("SOURCE_INCOMPLETE")
			}
			var v struct {
				ID       string          `json:"id"`
				Reviewer json.RawMessage `json:"requestedReviewer"`
			}
			if json.Unmarshal(raw, &v) != nil {
				return fail("SOURCE_INVALID")
			}
			id, err := opaqueID("request:", v.ID)
			if err != nil {
				return err
			}
			reviewer, err := parseReviewer(v.Reviewer)
			if err != nil {
				return err
			}
			key = id
			a.item.ReviewRequests = append(a.item.ReviewRequests, ReviewRequest{ID: id, Reviewer: reviewer, TimeStatus: "not_collected"})
		case 4:
			var kind struct {
				Type string `json:"__typename"`
			}
			if json.Unmarshal(raw, &kind) != nil {
				return fail("SOURCE_INVALID")
			}
			if kind.Type == "ReviewDismissedEvent" {
				if !hasFields(raw, "id", "createdAt", "previousReviewState", "review") {
					return fail("SOURCE_INCOMPLETE")
				}
				var v struct {
					ID       string          `json:"id"`
					Created  string          `json:"createdAt"`
					Previous string          `json:"previousReviewState"`
					Review   json.RawMessage `json:"review"`
				}
				if json.Unmarshal(raw, &v) != nil {
					return fail("SOURCE_INVALID")
				}
				id, err := opaqueID("dismissal-event:", v.ID)
				if err != nil || !validTime(v.Created) {
					return fail("SOURCE_INVALID")
				}
				switch v.Previous {
				case "PENDING", "COMMENTED", "APPROVED", "CHANGES_REQUESTED", "DISMISSED":
				default:
					return fail("SOURCE_INVALID")
				}
				eventTime, _ := time.Parse(time.RFC3339Nano, v.Created)
				created, _ := time.Parse(time.RFC3339Nano, a.item.CreatedAt)
				if eventTime.Before(created) {
					return fail("SOURCE_INCONSISTENT")
				}
				var reviewID *string
				if string(v.Review) != "null" {
					var review struct {
						ID string `json:"id"`
					}
					if !hasFields(v.Review, "id") || json.Unmarshal(v.Review, &review) != nil {
						return fail("SOURCE_INCOMPLETE")
					}
					rid, err := opaqueID("review:", review.ID)
					if err != nil {
						return err
					}
					reviewID = &rid
				}
				key = id
				a.item.ReviewDismissalEvents = append(a.item.ReviewDismissalEvents, ReviewDismissalEvent{ID: id, CreatedAt: v.Created, PreviousReviewState: v.Previous, ReviewID: reviewID})
				break
			}
			if !hasFields(raw, "__typename", "id", "createdAt", "requestedReviewer") {
				return fail("SOURCE_INCOMPLETE")
			}
			var v struct {
				Type     string          `json:"__typename"`
				ID       string          `json:"id"`
				Created  string          `json:"createdAt"`
				Reviewer json.RawMessage `json:"requestedReviewer"`
			}
			if json.Unmarshal(raw, &v) != nil {
				return fail("SOURCE_INVALID")
			}
			id, err := opaqueID("request-event:", v.ID)
			if err != nil || !validTime(v.Created) {
				return fail("SOURCE_INVALID")
			}
			eventTime, _ := time.Parse(time.RFC3339Nano, v.Created)
			created, _ := time.Parse(time.RFC3339Nano, a.item.CreatedAt)
			if eventTime.Before(created) {
				return fail("SOURCE_INCONSISTENT")
			}
			action := ""
			switch v.Type {
			case "ReviewRequestedEvent":
				action = "requested"
			case "ReviewRequestRemovedEvent":
				action = "removed"
			default:
				return fail("SOURCE_INVALID")
			}
			reviewer, err := parseReviewer(v.Reviewer)
			if err != nil {
				return err
			}
			key = id
			a.item.ReviewRequestEvents = append(a.item.ReviewRequestEvents, ReviewRequestEvent{ID: id, Action: action, CreatedAt: v.Created, Reviewer: reviewer})
		default:
			return fail("SOURCE_INVALID")
		}
		if a.seen[kind][key] {
			return fail("SOURCE_INCONSISTENT")
		}
		a.seen[kind][key] = true
		if len(a.seen[kind]) > 10000 {
			return fail("SOURCE_LIMIT")
		}
	}
	return nil
}
func connections(raw rawPR) []*connection {
	return []*connection{raw.Labels, raw.Assignees, raw.Reviews, raw.Requests, raw.Events}
}

// Collect verifies the viewer and repository in every response and returns
// data only after every requested PR and relation page is complete.
func Collect(ctx context.Context, source Source, scope Scope, principal string) (Snapshot, error) {
	if err := ctx.Err(); err != nil {
		return Snapshot{}, err
	}
	if source == nil || !strings.EqualFold(source.Host(), scope.Host) {
		return Snapshot{}, fail("SCOPE_INVALID")
	}
	policy, err := github.New(github.Config{Host: scope.Host, Owner: scope.Owner, Include: scope.Include, Exclude: scope.Exclude})
	if err != nil || !policy.AllowsRepository(scope.Owner, scope.Repository) {
		return Snapshot{}, fail("SCOPE_INVALID")
	}
	if _, err = numericID(json.Number(principal)); err != nil {
		return Snapshot{}, fail("SOURCE_PRINCIPAL_MISMATCH")
	}
	result := Snapshot{PullRequests: []PullRequest{}}
	repoID, after := "", ""
	seenPages := map[string]bool{}
	seenPR := map[string]bool{}
	seenNumber := map[int]bool{}
	size := int64(0)
	for page := 0; page < 10000; page++ {
		envelope, err := fetch(ctx, source, github.PullRequestGraphQLRequest{Owner: scope.Owner, Repository: scope.Repository, After: after}, scope, principal, repoID)
		if err != nil {
			return Snapshot{}, err
		}
		if repoID == "" {
			repoID, _ = numericID(envelope.Repository.ID)
			result.Repository = issues.Repository{ID: repoID, Name: envelope.Repository.Name, Owner: envelope.Repository.Owner.Login}
		}
		prs := envelope.Repository.PullRequests
		next, err := cursor(prs, seenPages)
		if err != nil {
			return Snapshot{}, err
		}
		for _, node := range prs.Nodes {
			if err := ctx.Err(); err != nil {
				return Snapshot{}, err
			}
			var raw rawPR
			if json.Unmarshal(node, &raw) != nil {
				return Snapshot{}, fail("SOURCE_INVALID")
			}
			acc, err := newAccumulator(raw)
			if err != nil {
				return Snapshot{}, err
			}
			if seenPR[acc.item.ID] || seenNumber[acc.item.Number] {
				return Snapshot{}, fail("SOURCE_INCONSISTENT")
			}
			seenPR[acc.item.ID], seenNumber[acc.item.Number] = true, true
			var positions [5]string
			var seenCursors [5]map[string]bool
			for i, con := range connections(raw) {
				if err := ctx.Err(); err != nil {
					return Snapshot{}, err
				}
				seenCursors[i] = map[string]bool{}
				positions[i], err = cursor(con, seenCursors[i])
				if err != nil {
					return Snapshot{}, err
				}
				if err = acc.add(i, con.Nodes); err != nil {
					return Snapshot{}, err
				}
			}
			for pages := 0; positions != [5]string{}; pages++ {
				if pages >= 10000 {
					return Snapshot{}, fail("SOURCE_LIMIT")
				}
				req := github.PullRequestGraphQLRequest{Owner: scope.Owner, Repository: scope.Repository, Number: raw.Number, LabelsAfter: positions[0], AssigneesAfter: positions[1], ReviewsAfter: positions[2], RequestsAfter: positions[3], EventsAfter: positions[4]}
				more, err := fetch(ctx, source, req, scope, principal, repoID)
				if err != nil {
					return Snapshot{}, err
				}
				r := more.Repository.PullRequest
				if r == nil || r.ID != raw.ID || r.Number != raw.Number {
					return Snapshot{}, fail("SOURCE_INCOMPLETE")
				}
				for i, con := range connections(*r) {
					if err := ctx.Err(); err != nil {
						return Snapshot{}, err
					}
					if positions[i] == "" {
						continue
					}
					positions[i], err = cursor(con, seenCursors[i])
					if err != nil {
						return Snapshot{}, err
					}
					if err = acc.add(i, con.Nodes); err != nil {
						return Snapshot{}, err
					}
				}
			}
			sort.Slice(acc.item.ReviewDismissalEvents, func(i, j int) bool {
				return acc.item.ReviewDismissalEvents[i].ID < acc.item.ReviewDismissalEvents[j].ID
			})
			sort.Slice(acc.item.ReviewRequestEvents, func(i, j int) bool { return acc.item.ReviewRequestEvents[i].ID < acc.item.ReviewRequestEvents[j].ID })
			sort.Slice(acc.item.Labels, func(i, j int) bool { return acc.item.Labels[i].ID < acc.item.Labels[j].ID })
			sort.Slice(acc.item.Assignees, func(i, j int) bool { return acc.item.Assignees[i].ID < acc.item.Assignees[j].ID })
			sort.Slice(acc.item.Reviews, func(i, j int) bool { return acc.item.Reviews[i].ID < acc.item.Reviews[j].ID })
			sort.Slice(acc.item.ReviewRequests, func(i, j int) bool { return acc.item.ReviewRequests[i].ID < acc.item.ReviewRequests[j].ID })
			sort.Slice(acc.item.ClosingIssues, func(i, j int) bool {
				a, b := acc.item.ClosingIssues[i], acc.item.ClosingIssues[j]
				if a.RepositoryID != b.RepositoryID {
					return a.RepositoryID < b.RepositoryID
				}
				return a.ID < b.ID
			})
			encoded, err := json.Marshal(acc.item)
			if err != nil {
				return Snapshot{}, fail("SOURCE_INVALID")
			}
			size += int64(len(encoded))
			if size > 64<<20 || len(result.PullRequests) >= 100000 {
				return Snapshot{}, fail("SOURCE_LIMIT")
			}
			result.PullRequests = append(result.PullRequests, acc.item)
		}
		if next == "" {
			sort.Slice(result.PullRequests, func(i, j int) bool { return result.PullRequests[i].Number < result.PullRequests[j].Number })
			if err := ctx.Err(); err != nil {
				return Snapshot{}, err
			}
			return result, nil
		}
		after = next
	}
	return Snapshot{}, fail("SOURCE_LIMIT")
}

func parseReviewer(raw json.RawMessage) (*Reviewer, error) {
	var reviewer *Reviewer
	if string(raw) != "null" {
		if !hasFields(raw, "__typename", "id") {
			return nil, fail("SOURCE_INCOMPLETE")
		}
		var rv struct {
			Type  string `json:"__typename"`
			ID    string `json:"id"`
			Login string `json:"login"`
			Slug  string `json:"slug"`
		}
		if json.Unmarshal(raw, &rv) != nil {
			return nil, fail("SOURCE_INVALID")
		}
		name := rv.Login
		switch rv.Type {
		case "User", "Bot", "Mannequin":
			if !hasFields(raw, "login") {
				return nil, fail("SOURCE_INCOMPLETE")
			}
		case "Team", "EnterpriseTeam":
			if !hasFields(raw, "slug") {
				return nil, fail("SOURCE_INCOMPLETE")
			}
			name = rv.Slug
		default:
			return nil, fail("SOURCE_INVALID")
		}
		reviewerID, err := opaqueID("node:", rv.ID)
		if err != nil || !validText(name, 256) {
			return nil, fail("SOURCE_INVALID")
		}
		reviewer = &Reviewer{ID: reviewerID, Type: rv.Type, Name: name}
	}
	return reviewer, nil
}
