package issues

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/agentiswho/reportgen/internal/github"
)

// VerifiedSource returns fixed GraphQL responses containing both viewer and data.
type VerifiedSource interface {
	Host() string
	IssueGraphQL(context.Context, github.IssueGraphQLRequest) (github.Response, error)
}

// Delta is a bounded, non-atomic incremental observation, not a complete
// repository snapshot or proof of deletion. A coordinator must merge it with
// verified prior state and use a conservative run-start cutoff and overlap;
// later reconciliation is still needed for changes missed during pagination.
type Delta struct {
	Repository     Repository
	TypeCapability string
	Since          string
	Status         string
	Consistency    string
	Issues         []Issue
}
type graphPageInfo struct {
	HasNext  *bool   `json:"hasNextPage"`
	End      *string `json:"endCursor"`
	complete bool
}

func (p *graphPageInfo) UnmarshalJSON(data []byte) error {
	type alias graphPageInfo
	var parsed alias
	if err := json.Unmarshal(data, &parsed); err != nil {
		return err
	}
	*p = graphPageInfo(parsed)
	p.complete = fieldsPresent(data, []string{"hasNextPage", "endCursor"}, false)
	return nil
}

type graphLabel struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Color string `json:"color"`
}
type graphPerson struct {
	ID    json.Number `json:"databaseId"`
	Login string      `json:"login"`
}
type graphLabels struct {
	PageInfo *graphPageInfo `json:"pageInfo"`
	Nodes    []graphLabel   `json:"nodes"`
}
type graphPeople struct {
	PageInfo *graphPageInfo `json:"pageInfo"`
	Nodes    []graphPerson  `json:"nodes"`
}
type graphIssue struct {
	ID          json.Number     `json:"databaseId"`
	Number      int             `json:"number"`
	Title       string          `json:"title"`
	State       string          `json:"state"`
	StateReason *string         `json:"stateReason"`
	Created     string          `json:"createdAt"`
	Updated     string          `json:"updatedAt"`
	Closed      *string         `json:"closedAt"`
	Body        json.RawMessage `json:"body"`
	Type        *struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"issueType"`
	Labels            *graphLabels `json:"labels"`
	Assignees         *graphPeople `json:"assignees"`
	complete          bool
	typePresent       bool
	relationsComplete bool
	Milestone         *struct {
		ID     string `json:"id"`
		Number int    `json:"number"`
		Title  string `json:"title"`
		Open   *int   `json:"openIssueCount"`
		Closed *int   `json:"closedIssueCount"`
	} `json:"milestone"`
}

func (n *graphIssue) UnmarshalJSON(data []byte) error {
	type alias graphIssue
	var parsed alias
	if err := json.Unmarshal(data, &parsed); err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	complete := true
	for _, key := range []string{"databaseId", "number", "title", "state", "stateReason", "createdAt", "updatedAt", "closedAt", "labels", "assignees", "milestone"} {
		if _, ok := fields[key]; !ok {
			complete = false
		}
	}
	relationsComplete := connectionComplete(fields["labels"], []string{"id", "name", "color"}) && connectionComplete(fields["assignees"], []string{"databaseId", "login"})
	if raw, present := fields["issueType"]; present && string(raw) != "null" && !fieldsPresent(raw, []string{"id", "name"}, true) {
		complete = false
	}
	if raw := fields["milestone"]; string(raw) != "null" && !fieldsPresent(raw, []string{"id", "number", "title", "openIssueCount", "closedIssueCount"}, true) {
		complete = false
	}
	*n = graphIssue(parsed)
	n.complete = complete && relationsComplete
	_, n.typePresent = fields["issueType"]
	n.relationsComplete = relationsComplete
	return nil
}

func fieldsPresent(raw json.RawMessage, keys []string, nonnull bool) bool {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || fields == nil {
		return false
	}
	for _, key := range keys {
		value, ok := fields[key]
		if !ok || nonnull && string(value) == "null" {
			return false
		}
	}
	return true
}
func connectionComplete(raw json.RawMessage, keys []string) bool {
	var connection struct {
		PageInfo json.RawMessage   `json:"pageInfo"`
		Nodes    []json.RawMessage `json:"nodes"`
	}
	if json.Unmarshal(raw, &connection) != nil || connection.Nodes == nil || !fieldsPresent(connection.PageInfo, []string{"hasNextPage", "endCursor"}, false) {
		return false
	}
	for _, node := range connection.Nodes {
		if !fieldsPresent(node, keys, true) {
			return false
		}
	}
	return true
}

type graphRepository struct {
	ID       json.Number `json:"databaseId"`
	Name     string      `json:"name"`
	FullName string      `json:"nameWithOwner"`
	Owner    *struct {
		Login string `json:"login"`
	} `json:"owner"`
	Issues *struct {
		PageInfo *graphPageInfo `json:"pageInfo"`
		Nodes    []graphIssue   `json:"nodes"`
	} `json:"issues"`
	Issue *graphIssue `json:"issue"`
}
type graphEnvelope struct {
	Viewer *struct {
		ID json.Number `json:"databaseId"`
	} `json:"viewer"`
	Repository *graphRepository `json:"repository"`
}

func graphCursor(p *graphPageInfo) (string, error) {
	if p == nil || !p.complete || p.HasNext == nil {
		return "", fail("SOURCE_INCOMPLETE")
	}
	if !*p.HasNext {
		return "", nil
	}
	if p.End == nil || *p.End == "" || len(*p.End) > 2048 || !utf8.ValidString(*p.End) || strings.IndexFunc(*p.End, unicode.IsControl) >= 0 {
		return "", fail("SOURCE_INCOMPLETE")
	}
	return *p.End, nil
}
func validatedGraphRepository(response github.Response, scope Scope, principal, repoID string) (graphRepository, error) {
	if response.Status != 200 || !utf8.Valid(response.Body) {
		return graphRepository{}, fail("SOURCE_INCOMPLETE")
	}
	var envelope graphEnvelope
	if json.Unmarshal(response.Body, &envelope) != nil || envelope.Viewer == nil || envelope.Repository == nil || envelope.Repository.Owner == nil {
		return graphRepository{}, fail("SOURCE_INCOMPLETE")
	}
	viewer, err := positiveID(envelope.Viewer.ID)
	if err != nil || viewer != principal {
		return graphRepository{}, fail("SOURCE_PRINCIPAL_MISMATCH")
	}
	repo := *envelope.Repository
	id, err := positiveID(repo.ID)
	if err != nil || repoID != "" && id != repoID || !strings.EqualFold(repo.Owner.Login, scope.Owner) || !strings.EqualFold(repo.Name, scope.Repository) || !strings.EqualFold(repo.FullName, scope.Owner+"/"+scope.Repository) {
		return graphRepository{}, fail("SOURCE_SCOPE_MISMATCH")
	}
	return repo, nil
}
func readGraph(ctx context.Context, source VerifiedSource, req github.IssueGraphQLRequest, scope Scope, principal, repoID string) (graphRepository, error) {
	response, err := source.IssueGraphQL(ctx, req)
	if err != nil {
		if req.Number != 0 || req.ExcludeType || len(response.GraphQLErrors) == 0 {
			return graphRepository{}, err
		}
		denied := true
		unsupported := true
		for _, problem := range response.GraphQLErrors {
			if problem.Type != "FORBIDDEN" || strings.Join(problem.Path, "/") != "repository/issues/nodes/*/issueType" {
				denied = false
			}
			if problem.Type != "ISSUE_TYPE_UNSUPPORTED" {
				unsupported = false
			}
		}
		if unsupported {
			return graphRepository{}, fail("SOURCE_ISSUE_TYPE_UNSUPPORTED")
		}
		if denied && response.Partial {
			repo, verifyErr := validatedGraphRepository(response, scope, principal, repoID)
			if verifyErr != nil {
				return graphRepository{}, verifyErr
			}
			return repo, fail("SOURCE_ISSUE_TYPE_PERMISSION_DENIED")
		}
		return graphRepository{}, err
	}
	if response.Partial || len(response.GraphQLErrors) > 0 {
		return graphRepository{}, fail("SOURCE_INCOMPLETE")
	}
	return validatedGraphRepository(response, scope, principal, repoID)
}
func relationCursor(p *graphPageInfo, seen map[string]bool) (string, error) {
	cursor, err := graphCursor(p)
	if err != nil {
		return "", err
	}
	if cursor != "" {
		if seen[cursor] {
			return "", fail("SOURCE_INCONSISTENT")
		}
		seen[cursor] = true
	}
	return cursor, nil
}

// CollectVerified verifies the viewer and repository in every response before
// including data. GitHub pages are observations, not an atomic server snapshot.
func CollectVerified(ctx context.Context, source VerifiedSource, scope Scope, principal string) (Snapshot, error) {
	return collectWithFallback(ctx, source, scope, principal, "", "")
}

// CollectVerifiedRepository binds every page to an already retained repository
// ID. The first response is rejected before any further pages are requested.
func CollectVerifiedRepository(ctx context.Context, source VerifiedSource, scope Scope, principal, repositoryID string) (Snapshot, error) {
	if _, err := positiveID(json.Number(repositoryID)); err != nil {
		return Snapshot{}, fail("SCOPE_INVALID")
	}
	return collectWithFallback(ctx, source, scope, principal, "", repositoryID)
}

// CollectVerifiedSince reads each available page with a lower time bound.
// Page membership can change during collection, so this is not an atomic
// view or evidence that all changes or deletions have been observed.
func CollectVerifiedSince(ctx context.Context, source VerifiedSource, scope Scope, principal string, since time.Time) (Delta, error) {
	return collectVerifiedSince(ctx, source, scope, principal, "", since)
}

// CollectVerifiedSinceRepository applies the same first-page identity binding
// to an incremental, non-atomic observation.
func CollectVerifiedSinceRepository(ctx context.Context, source VerifiedSource, scope Scope, principal, repositoryID string, since time.Time) (Delta, error) {
	if _, err := positiveID(json.Number(repositoryID)); err != nil {
		return Delta{}, fail("SCOPE_INVALID")
	}
	return collectVerifiedSince(ctx, source, scope, principal, repositoryID, since)
}

func collectVerifiedSince(ctx context.Context, source VerifiedSource, scope Scope, principal, repositoryID string, since time.Time) (Delta, error) {
	when := since.UTC()
	if since.IsZero() || when.Year() < 1 || when.Year() > 9999 {
		return Delta{}, fail("SCOPE_INVALID")
	}
	lower := when.Format(time.RFC3339Nano)
	snapshot, err := collectWithFallback(ctx, source, scope, principal, lower, repositoryID)
	if err != nil {
		return Delta{}, err
	}
	return Delta{Repository: snapshot.Repository, TypeCapability: snapshot.TypeCapability, Since: lower, Status: "pages_complete", Consistency: "non_atomic", Issues: snapshot.Issues}, nil
}

func collectWithFallback(ctx context.Context, source VerifiedSource, scope Scope, principal, since, repositoryID string) (Snapshot, error) {
	snapshot, err := collectVerified(ctx, source, scope, principal, "", repositoryID, since)
	if problem, ok := err.(*Error); ok {
		switch problem.Code {
		case "SOURCE_ISSUE_TYPE_PERMISSION_DENIED":
			return collectVerified(ctx, source, scope, principal, "permission_denied", snapshot.Repository.ID, since)
		}
	}
	return snapshot, err
}
func collectVerified(ctx context.Context, source VerifiedSource, scope Scope, principal, typeStatus, expectedRepoID, since string) (Snapshot, error) {
	if source == nil || !validScope(scope) || !strings.EqualFold(source.Host(), scope.Host) {
		return Snapshot{}, fail("SCOPE_INVALID")
	}
	if _, err := positiveID(json.Number(principal)); err != nil {
		return Snapshot{}, fail("SOURCE_PRINCIPAL_MISMATCH")
	}
	result := Snapshot{Issues: []Issue{}, TypeCapability: "supported"}
	if typeStatus != "" {
		result.TypeCapability = typeStatus
	}
	repoID := expectedRepoID
	after := ""
	seenCursors := map[string]bool{}
	seenID := map[string][]byte{}
	seenNumbers := map[int]string{}
	total := 0
	for page := 0; page < 10000; page++ {
		repo, err := readGraph(ctx, source, github.IssueGraphQLRequest{Owner: scope.Owner, Repository: scope.Repository, After: after, Since: since, IncludeBody: scope.IncludeBodies, ExcludeType: typeStatus != ""}, scope, principal, repoID)
		if err != nil {
			if problem, ok := err.(*Error); ok && problem.Code == "SOURCE_ISSUE_TYPE_PERMISSION_DENIED" {
				id, idErr := positiveID(repo.ID)
				if idErr != nil {
					return Snapshot{}, idErr
				}
				result.Repository = Repository{ID: id, Name: repo.Name, Owner: repo.Owner.Login}
				return result, err
			}
			return Snapshot{}, err
		}
		if repoID == "" {
			repoID, _ = positiveID(repo.ID)
		}
		if result.Repository.ID == "" {
			result.Repository = Repository{ID: repoID, Name: repo.Name, Owner: repo.Owner.Login}
		}
		if repo.Issues == nil || repo.Issues.Nodes == nil || len(repo.Issues.Nodes) > 100 {
			return Snapshot{}, fail("SOURCE_INCOMPLETE")
		}
		if repo.Issues.PageInfo != nil && repo.Issues.PageInfo.HasNext != nil && *repo.Issues.PageInfo.HasNext && len(repo.Issues.Nodes) == 0 {
			return Snapshot{}, fail("SOURCE_INCOMPLETE")
		}
		for _, node := range repo.Issues.Nodes {
			if scope.IncludeBodies && (len(node.Body) == 0 || string(node.Body) == "null") {
				return Snapshot{}, fail("SOURCE_INCOMPLETE")
			}
			item, err := graphToRaw(node, typeStatus == "")
			if err != nil {
				return Snapshot{}, err
			}
			if node.Labels.PageInfo != nil && node.Labels.PageInfo.HasNext != nil && *node.Labels.PageInfo.HasNext && len(node.Labels.Nodes) == 0 || node.Assignees.PageInfo != nil && node.Assignees.PageInfo.HasNext != nil && *node.Assignees.PageInfo.HasNext && len(node.Assignees.Nodes) == 0 {
				return Snapshot{}, fail("SOURCE_INCOMPLETE")
			}
			labelCursor, err := relationCursor(node.Labels.PageInfo, map[string]bool{})
			if err != nil {
				return Snapshot{}, err
			}
			personCursor, err := relationCursor(node.Assignees.PageInfo, map[string]bool{})
			if err != nil {
				return Snapshot{}, err
			}
			labelSeen := map[string]bool{}
			personSeen := map[string]bool{}
			if labelCursor != "" {
				labelSeen[labelCursor] = true
			}
			if personCursor != "" {
				personSeen[personCursor] = true
			}
			for pages := 0; labelCursor != "" || personCursor != ""; pages++ {
				if pages >= 1000 {
					return Snapshot{}, fail("SOURCE_LIMIT")
				}
				related, err := readGraph(ctx, source, github.IssueGraphQLRequest{Owner: scope.Owner, Repository: scope.Repository, Number: node.Number, LabelsAfter: labelCursor, AssigneesAfter: personCursor}, scope, principal, repoID)
				if err != nil {
					return Snapshot{}, err
				}
				if related.Issue == nil || !related.Issue.relationsComplete || string(related.Issue.ID) != string(node.ID) || related.Issue.Number != node.Number || related.Issue.Labels == nil || related.Issue.Assignees == nil {
					return Snapshot{}, fail("SOURCE_INCOMPLETE")
				}
				if labelCursor != "" {
					if related.Issue.Labels.Nodes == nil || len(related.Issue.Labels.Nodes) > 100 {
						return Snapshot{}, fail("SOURCE_INCOMPLETE")
					}
					if related.Issue.Labels.PageInfo != nil && related.Issue.Labels.PageInfo.HasNext != nil && *related.Issue.Labels.PageInfo.HasNext && len(related.Issue.Labels.Nodes) == 0 {
						return Snapshot{}, fail("SOURCE_INCOMPLETE")
					}
					if len(item.Labels)+len(related.Issue.Labels.Nodes) > 1000 {
						return Snapshot{}, fail("SOURCE_LIMIT")
					}
					for _, l := range related.Issue.Labels.Nodes {
						item.Labels = append(item.Labels, rawLabel{ID: rawID("node:" + l.ID), Name: l.Name, Color: l.Color})
					}
					labelCursor, err = relationCursor(related.Issue.Labels.PageInfo, labelSeen)
					if err != nil {
						return Snapshot{}, err
					}
				}
				if personCursor != "" {
					if related.Issue.Assignees.Nodes == nil || len(related.Issue.Assignees.Nodes) > 100 {
						return Snapshot{}, fail("SOURCE_INCOMPLETE")
					}
					if related.Issue.Assignees.PageInfo != nil && related.Issue.Assignees.PageInfo.HasNext != nil && *related.Issue.Assignees.PageInfo.HasNext && len(related.Issue.Assignees.Nodes) == 0 {
						return Snapshot{}, fail("SOURCE_INCOMPLETE")
					}
					if len(item.Assignees)+len(related.Issue.Assignees.Nodes) > 1000 {
						return Snapshot{}, fail("SOURCE_LIMIT")
					}
					for _, p := range related.Issue.Assignees.Nodes {
						item.Assignees = append(item.Assignees, rawAssignee{ID: p.ID, Login: p.Login})
					}
					personCursor, err = relationCursor(related.Issue.Assignees.PageInfo, personSeen)
					if err != nil {
						return Snapshot{}, err
					}
				}
			}
			normalized, err := normalizeIssue(item, scope.IncludeBodies)
			if err != nil {
				return Snapshot{}, err
			}
			if since != "" {
				updated, e1 := time.Parse(time.RFC3339Nano, normalized.UpdatedAt)
				lower, e2 := time.Parse(time.RFC3339Nano, since)
				if e1 != nil || e2 != nil || updated.Before(lower) {
					return Snapshot{}, fail("SOURCE_INCONSISTENT")
				}
			}
			if typeStatus != "" {
				normalized.Type = nil
				normalized.TypeStatus = typeStatus
				if typeStatus == "permission_denied" {
					normalized.TypeStatus = "unknown"
				}
			}
			if err := ApplyTypeFallback(&normalized, scope.TypeFallback); err != nil {
				return Snapshot{}, err
			}
			encoded, err := json.Marshal(normalized)
			if err != nil {
				return Snapshot{}, fail("SOURCE_INVALID")
			}
			if _, ok := seenID[normalized.ID]; ok {
				return Snapshot{}, fail("SOURCE_INCONSISTENT")
			}
			if old, ok := seenNumbers[normalized.Number]; ok && old != normalized.ID {
				return Snapshot{}, fail("SOURCE_INCONSISTENT")
			}
			total += len(encoded)
			if total > 64<<20 || len(result.Issues) >= 100000 {
				return Snapshot{}, fail("SOURCE_LIMIT")
			}
			seenID[normalized.ID] = encoded
			seenNumbers[normalized.Number] = normalized.ID
			result.Issues = append(result.Issues, normalized)
		}
		after, err = relationCursor(repo.Issues.PageInfo, seenCursors)
		if err != nil {
			return Snapshot{}, err
		}
		if after == "" {
			sort.Slice(result.Issues, func(i, j int) bool { return result.Issues[i].Number < result.Issues[j].Number })
			return result, nil
		}
	}
	return Snapshot{}, fail("SOURCE_LIMIT")
}
func graphToRaw(node graphIssue, requireType bool) (rawIssue, error) {
	if requireType && !node.typePresent || !node.complete || node.Labels == nil || node.Assignees == nil || node.Labels.Nodes == nil || node.Assignees.Nodes == nil || len(node.Labels.Nodes) > 100 || len(node.Assignees.Nodes) > 100 {
		return rawIssue{}, fail("SOURCE_INCOMPLETE")
	}
	out := rawIssue{ID: node.ID, Number: node.Number, Title: node.Title, State: strings.ToLower(node.State), StateReason: node.StateReason, CreatedAt: node.Created, UpdatedAt: node.Updated, ClosedAt: node.Closed, Body: node.Body, Labels: []rawLabel{}, Assignees: []rawAssignee{}}
	if out.StateReason != nil {
		reason := strings.ToLower(*out.StateReason)
		out.StateReason = &reason
	}
	for _, l := range node.Labels.Nodes {
		out.Labels = append(out.Labels, rawLabel{ID: rawID("node:" + l.ID), Name: l.Name, Color: l.Color})
	}
	for _, p := range node.Assignees.Nodes {
		out.Assignees = append(out.Assignees, rawAssignee{ID: p.ID, Login: p.Login})
	}
	if requireType && node.Type != nil {
		encoded, err := json.Marshal(rawType{ID: rawID("node:" + node.Type.ID), Name: node.Type.Name})
		if err != nil {
			return rawIssue{}, fail("SOURCE_INVALID")
		}
		out.Type = encoded
	}
	if node.Milestone != nil {
		m := node.Milestone
		out.Milestone = &rawMilestone{ID: rawID("node:" + m.ID), Number: m.Number, Title: m.Title, OpenIssues: m.Open, ClosedIssues: m.Closed}
	}
	return out, nil
}
