package pullrequests

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/agentiswho/reportgen/internal/github"
)

type ClosingIssuesSource interface {
	Host() string
	ClosingIssuesGraphQL(context.Context, github.ClosingIssuesRequest) (github.Response, error)
}

// ClosingIssuesObservation does not identify unresolved targets or assert that
// they are out of scope: a permitted Issue may simply not have been retained.
type ClosingIssuesObservation struct {
	Issues     []IssueReference
	Unresolved bool
}

// CollectClosingIssues resolves numeric target IDs only against already retained,
// policy-permitted references supplied by the caller. The caller must bind those
// references to the verified principal and current retained scope. No storage or
// disclosure authorization is provided by this in-memory boundary.
func CollectClosingIssues(ctx context.Context, source ClosingIssuesSource, scope Scope, principal, repositoryID string, number int, prID string, retained []IssueReference) (ClosingIssuesObservation, error) {
	if err := ctx.Err(); err != nil {
		return ClosingIssuesObservation{}, err
	}
	if source == nil || !strings.EqualFold(source.Host(), scope.Host) || number <= 0 || int64(number) > 2147483647 {
		return ClosingIssuesObservation{}, fail("SCOPE_INVALID")
	}
	policy, err := github.New(github.Config{Host: scope.Host, Owner: scope.Owner, Include: scope.Include, Exclude: scope.Exclude})
	if err != nil || !policy.AllowsRepository(scope.Owner, scope.Repository) {
		return ClosingIssuesObservation{}, fail("SCOPE_INVALID")
	}
	if _, err = numericID(json.Number(principal)); err != nil {
		return ClosingIssuesObservation{}, fail("SOURCE_PRINCIPAL_MISMATCH")
	}
	if _, err = numericID(json.Number(repositoryID)); err != nil {
		return ClosingIssuesObservation{}, fail("SCOPE_INVALID")
	}
	if !strings.HasPrefix(prID, "pr:") {
		return ClosingIssuesObservation{}, fail("SCOPE_INVALID")
	}
	if _, err = opaqueID("pr:", strings.TrimPrefix(prID, "pr:")); err != nil {
		return ClosingIssuesObservation{}, fail("SCOPE_INVALID")
	}
	if len(retained) > 100000 {
		return ClosingIssuesObservation{}, fail("SOURCE_LIMIT")
	}
	known := make(map[string]IssueReference, len(retained))
	sourceName := strings.ToLower(scope.Owner + "/" + scope.Repository)
	repositoryNames := map[string]string{repositoryID: sourceName}
	repositoryIDs := map[string]string{sourceName: repositoryID}
	type numberedIssue struct {
		repositoryID string
		number       int
	}
	issueNumbers := make(map[numberedIssue]bool, len(retained))
	for _, ref := range retained {
		if err := ctx.Err(); err != nil {
			return ClosingIssuesObservation{}, err
		}
		id, e1 := numericID(json.Number(ref.ID))
		_, e2 := numericID(json.Number(ref.RepositoryID))
		name := strings.ToLower(ref.Owner + "/" + ref.Repository)
		number := numberedIssue{ref.RepositoryID, ref.Number}
		if e1 != nil || e2 != nil || ref.Number <= 0 || int64(ref.Number) > 2147483647 || !policy.AllowsRepository(ref.Owner, ref.Repository) || known[id].ID != "" || issueNumbers[number] || repositoryNames[ref.RepositoryID] != "" && repositoryNames[ref.RepositoryID] != name || repositoryIDs[name] != "" && repositoryIDs[name] != ref.RepositoryID {
			return ClosingIssuesObservation{}, fail("SCOPE_INVALID")
		}
		known[id] = ref
		repositoryNames[ref.RepositoryID] = name
		repositoryIDs[name] = ref.RepositoryID
		issueNumbers[number] = true
	}
	result := ClosingIssuesObservation{Issues: []IssueReference{}}
	seenIDs, seenCursors := map[string]bool{}, map[string]bool{}
	after := ""
	for page := 0; page < 10000; page++ {
		if err := ctx.Err(); err != nil {
			return ClosingIssuesObservation{}, err
		}
		response, err := source.ClosingIssuesGraphQL(ctx, github.ClosingIssuesRequest{Owner: scope.Owner, Repository: scope.Repository, Number: number, After: after})
		if canceled := ctx.Err(); canceled != nil {
			return ClosingIssuesObservation{}, canceled
		}
		if err != nil {
			// A source error may contain target IDs or other untrusted details.
			return ClosingIssuesObservation{}, fail("SOURCE_INCOMPLETE")
		}
		if response.Status != 200 || response.Partial || len(response.GraphQLErrors) > 0 || !utf8.Valid(response.Body) {
			return ClosingIssuesObservation{}, fail("SOURCE_INCOMPLETE")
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
				PullRequest *struct {
					ID      string      `json:"id"`
					Number  int         `json:"number"`
					Closing *connection `json:"closingIssuesReferences"`
				} `json:"pullRequest"`
			} `json:"repository"`
		}
		if json.Unmarshal(response.Body, &envelope) != nil || envelope.Viewer == nil || envelope.Repository == nil || envelope.Repository.Owner == nil || envelope.Repository.PullRequest == nil {
			return ClosingIssuesObservation{}, fail("SOURCE_INCOMPLETE")
		}
		viewer, e := numericID(envelope.Viewer.ID)
		if e != nil || viewer != principal {
			return ClosingIssuesObservation{}, fail("SOURCE_PRINCIPAL_MISMATCH")
		}
		repo := envelope.Repository
		id, e := numericID(repo.ID)
		if e != nil || id != repositoryID || !strings.EqualFold(repo.Name, scope.Repository) || !strings.EqualFold(repo.Owner.Login, scope.Owner) || !strings.EqualFold(repo.FullName, scope.Owner+"/"+scope.Repository) {
			return ClosingIssuesObservation{}, fail("SOURCE_SCOPE_MISMATCH")
		}
		if repo.PullRequest.Number != number || "pr:"+repo.PullRequest.ID != prID {
			return ClosingIssuesObservation{}, fail("SOURCE_INCONSISTENT")
		}
		con := repo.PullRequest.Closing
		next, e := cursor(con, seenCursors)
		if e != nil {
			return ClosingIssuesObservation{}, e
		}
		for _, node := range con.Nodes {
			if err := ctx.Err(); err != nil {
				return ClosingIssuesObservation{}, err
			}
			var target struct {
				ID json.Number `json:"databaseId"`
			}
			if json.Unmarshal(node, &target) != nil {
				return ClosingIssuesObservation{}, fail("SOURCE_INVALID")
			}
			id, e := numericID(target.ID)
			if e != nil || seenIDs[id] {
				return ClosingIssuesObservation{}, fail("SOURCE_INCONSISTENT")
			}
			seenIDs[id] = true
			if len(seenIDs) > 10000 {
				return ClosingIssuesObservation{}, fail("SOURCE_LIMIT")
			}
			if ref, ok := known[id]; ok {
				result.Issues = append(result.Issues, ref)
			} else {
				result.Unresolved = true
			}
		}
		if next == "" {
			sort.Slice(result.Issues, func(i, j int) bool {
				if result.Issues[i].RepositoryID != result.Issues[j].RepositoryID {
					return result.Issues[i].RepositoryID < result.Issues[j].RepositoryID
				}
				return result.Issues[i].ID < result.Issues[j].ID
			})
			if err := ctx.Err(); err != nil {
				return ClosingIssuesObservation{}, err
			}
			return result, nil
		}
		after = next
	}
	return ClosingIssuesObservation{}, fail("SOURCE_LIMIT")
}
