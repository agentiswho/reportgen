package repositories

import (
	"context"
	"encoding/json"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/agentiswho/reportgen/internal/github"
)

type Source interface {
	Host() string
	Fetch(context.Context, github.Request) (github.Response, error)
	RepositoryGraphQL(context.Context, github.RepositoryGraphQLRequest) (github.Response, error)
}
type Repository struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Owner      string `json:"owner"`
	URL        string `json:"url"`
	Visibility string `json:"visibility"`
	Archived   bool   `json:"archived"`
}
type Snapshot struct {
	Host         string       `json:"host"`
	Owner        string       `json:"owner"`
	OwnerType    string       `json:"owner_type"`
	OwnerID      string       `json:"owner_id"`
	Repositories []Repository `json:"repositories"`
}

var repoName = regexp.MustCompile(`(?i)^[a-z0-9._-]{1,100}$`)

func validName(s string) bool { return repoName.MatchString(s) && s != "." && s != ".." }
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

type pageInfo struct {
	HasNext  *bool   `json:"hasNextPage"`
	End      *string `json:"endCursor"`
	complete bool
}

func (p *pageInfo) UnmarshalJSON(data []byte) error {
	type plain pageInfo
	var parsed plain
	if err := json.Unmarshal(data, &parsed); err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	_, a := fields["hasNextPage"]
	_, b := fields["endCursor"]
	*p = pageInfo(parsed)
	p.complete = a && b
	return nil
}

type discoveryNode struct {
	ID   json.Number `json:"databaseId"`
	Name string      `json:"name"`
}
type graphList struct {
	Viewer *struct {
		ID json.Number `json:"databaseId"`
	} `json:"viewer"`
	Owner *struct {
		ID           json.Number `json:"databaseId"`
		Type         string      `json:"__typename"`
		Login        string      `json:"login"`
		Repositories *struct {
			Nodes    []discoveryNode `json:"nodes"`
			PageInfo *pageInfo       `json:"pageInfo"`
		} `json:"repositories"`
	} `json:"owner"`
}
type graphDetail struct {
	Viewer *struct {
		ID json.Number `json:"databaseId"`
	} `json:"viewer"`
	Repository *struct {
		ID         json.Number `json:"databaseId"`
		Name       string      `json:"name"`
		FullName   string      `json:"nameWithOwner"`
		Visibility string      `json:"visibility"`
		Archived   *bool       `json:"isArchived"`
		URL        string      `json:"url"`
		Owner      *struct {
			ID    json.Number `json:"databaseId"`
			Type  string      `json:"__typename"`
			Login string      `json:"login"`
		} `json:"owner"`
	} `json:"repository"`
}

func checkResponse(r github.Response) error {
	if r.Status != 200 || r.Partial || len(r.GraphQLErrors) > 0 || !utf8.Valid(r.Body) {
		return fail("SOURCE_INCOMPLETE")
	}
	return nil
}
func parseCursor(p *pageInfo) (string, error) {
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
func validateURL(value string, scope Scope, name string) bool {
	u, err := url.Parse(value)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	return strings.EqualFold(u.Hostname(), scope.Host) && strings.EqualFold(u.EscapedPath(), "/"+scope.Owner+"/"+name)
}

// Collect verifies a viewer-bound complete owner listing and REST pagination,
// then requests metadata only for repository names allowed by the workspace.
func Collect(ctx context.Context, source Source, scope Scope, principal string) (Snapshot, error) {
	if source == nil || !strings.EqualFold(source.Host(), scope.Host) || (scope.OwnerType != "organization" && scope.OwnerType != "user") {
		return Snapshot{}, fail("SCOPE_INVALID")
	}
	policy, err := github.New(github.Config{Host: scope.Host, Owner: scope.Owner, OwnerType: scope.OwnerType, Include: scope.Include, Exclude: scope.Exclude})
	if err != nil {
		return Snapshot{}, fail("SCOPE_INVALID")
	}
	if _, err := numericID(json.Number(principal)); err != nil {
		return Snapshot{}, fail("SOURCE_PRINCIPAL_MISMATCH")
	}
	candidates := map[string]discoveryNode{}
	names := map[string]string{}
	seenCursor := map[string]bool{}
	after := ""
	ownerID := scope.OwnerID
	if ownerID != "" {
		if _, err := numericID(json.Number(ownerID)); err != nil {
			return Snapshot{}, fail("SCOPE_INVALID")
		}
	}
	finished := false
	for page := 0; page < 10000; page++ {
		response, err := source.RepositoryGraphQL(ctx, github.RepositoryGraphQLRequest{Owner: scope.Owner, After: after})
		if err != nil {
			return Snapshot{}, err
		}
		if err = checkResponse(response); err != nil {
			return Snapshot{}, err
		}
		var result graphList
		if json.Unmarshal(response.Body, &result) != nil || result.Viewer == nil || result.Owner == nil || result.Owner.Repositories == nil || result.Owner.Repositories.Nodes == nil || len(result.Owner.Repositories.Nodes) > 100 {
			return Snapshot{}, fail("SOURCE_INCOMPLETE")
		}
		viewer, err := numericID(result.Viewer.ID)
		if err != nil || viewer != principal {
			return Snapshot{}, fail("SOURCE_PRINCIPAL_MISMATCH")
		}
		id, err := numericID(result.Owner.ID)
		expectedType := "Organization"
		if scope.OwnerType == "user" {
			expectedType = "User"
		}
		if err != nil || result.Owner.Type != expectedType || !strings.EqualFold(result.Owner.Login, scope.Owner) || ownerID != "" && ownerID != id {
			return Snapshot{}, fail("SOURCE_SCOPE_MISMATCH")
		}
		ownerID = id
		next, err := parseCursor(result.Owner.Repositories.PageInfo)
		if err != nil {
			return Snapshot{}, err
		}
		if next != "" && len(result.Owner.Repositories.Nodes) == 0 {
			return Snapshot{}, fail("SOURCE_INCOMPLETE")
		}
		for _, node := range result.Owner.Repositories.Nodes {
			id, err := numericID(node.ID)
			if err != nil || !validName(node.Name) {
				return Snapshot{}, fail("SOURCE_INVALID")
			}
			key := strings.ToLower(node.Name)
			if _, exists := candidates[id]; exists {
				return Snapshot{}, fail("SOURCE_INCONSISTENT")
			}
			if _, exists := names[key]; exists {
				return Snapshot{}, fail("SOURCE_INCONSISTENT")
			}
			candidates[id] = node
			names[key] = id
			if len(candidates) > 100000 {
				return Snapshot{}, fail("SOURCE_LIMIT")
			}
		}
		if next == "" {
			finished = true
			break
		}
		if seenCursor[next] {
			return Snapshot{}, fail("SOURCE_INCONSISTENT")
		}
		seenCursor[next] = true
		after = next
	}
	if !finished {
		return Snapshot{}, fail("SOURCE_LIMIT")
	}
	scope.OwnerID = ownerID
	type restRepo struct {
		ID       json.Number `json:"id"`
		Name     string      `json:"name"`
		FullName string      `json:"full_name"`
		Private  *bool       `json:"private"`
		Owner    *struct {
			ID    json.Number `json:"id"`
			Login string      `json:"login"`
		} `json:"owner"`
	}
	seenREST := map[string]bool{}
	restNames := map[string]string{}
	// Owner-wide REST responses contain full metadata, so do not request one
	// when workspace patterns can exclude any repository.
	fullScope := len(scope.Include) == 1 && scope.Include[0] == "*" && len(scope.Exclude) == 0
	if fullScope {
		finished = false
		for page := 1; page <= 10000; page++ {
			response, err := source.Fetch(ctx, github.Request{Resource: github.RepositoryList, Owner: scope.Owner, Page: page})
			if err != nil {
				return Snapshot{}, err
			}
			if err = checkResponse(response); err != nil {
				return Snapshot{}, err
			}
			var records []restRepo
			if json.Unmarshal(response.Body, &records) != nil || records == nil || len(records) > 100 {
				return Snapshot{}, fail("SOURCE_INCOMPLETE")
			}
			for _, record := range records {
				id, err := numericID(record.ID)
				if err != nil || !validName(record.Name) || record.Owner == nil || record.Private == nil || *record.Private || !strings.EqualFold(record.FullName, scope.Owner+"/"+record.Name) || !strings.EqualFold(record.Owner.Login, scope.Owner) {
					return Snapshot{}, fail("SOURCE_SCOPE_MISMATCH")
				}
				owner, err := numericID(record.Owner.ID)
				if err != nil || owner != ownerID {
					return Snapshot{}, fail("SOURCE_SCOPE_MISMATCH")
				}
				if seenREST[id] {
					return Snapshot{}, fail("SOURCE_INCONSISTENT")
				}
				seenREST[id] = true
				nameKey := strings.ToLower(record.Name)
				if _, exists := restNames[nameKey]; exists {
					return Snapshot{}, fail("SOURCE_INCONSISTENT")
				}
				restNames[nameKey] = id
				if len(seenREST) > 100000 {
					return Snapshot{}, fail("SOURCE_LIMIT")
				}
				if policy.AllowsRepository(scope.Owner, record.Name) {
					node, ok := candidates[id]
					if !ok || !strings.EqualFold(node.Name, record.Name) {
						return Snapshot{}, fail("SOURCE_INCONSISTENT")
					}
				}
			}
			next, err := nextPage(response.Headers["Link"], scope, page)
			if err != nil {
				return Snapshot{}, err
			}
			if next == 0 {
				finished = true
				break
			}
			if len(records) == 0 {
				return Snapshot{}, fail("SOURCE_INCOMPLETE")
			}
		}
		if !finished {
			return Snapshot{}, fail("SOURCE_LIMIT")
		}
	}
	result := Snapshot{Host: strings.ToLower(scope.Host), Owner: strings.ToLower(scope.Owner), OwnerType: scope.OwnerType, OwnerID: ownerID, Repositories: []Repository{}}
	orderedNames := make([]string, 0, len(names))
	for name := range names {
		orderedNames = append(orderedNames, name)
	}
	sort.Strings(orderedNames)
	for _, key := range orderedNames {
		id := names[key]
		node := candidates[id]
		if !policy.AllowsRepository(scope.Owner, node.Name) {
			continue
		}
		response, err := source.RepositoryGraphQL(ctx, github.RepositoryGraphQLRequest{Owner: scope.Owner, Repository: node.Name})
		if err != nil {
			return Snapshot{}, err
		}
		if err = checkResponse(response); err != nil {
			return Snapshot{}, err
		}
		var detail graphDetail
		if json.Unmarshal(response.Body, &detail) != nil || detail.Viewer == nil || detail.Repository == nil || detail.Repository.Owner == nil {
			return Snapshot{}, fail("SOURCE_INCOMPLETE")
		}
		viewer, err := numericID(detail.Viewer.ID)
		if err != nil || viewer != principal {
			return Snapshot{}, fail("SOURCE_PRINCIPAL_MISMATCH")
		}
		repo := detail.Repository
		gotID, e1 := numericID(repo.ID)
		gotOwner, e2 := numericID(repo.Owner.ID)
		expectedType := "Organization"
		if scope.OwnerType == "user" {
			expectedType = "User"
		}
		if e1 != nil || e2 != nil || repo.Owner.Type != expectedType || gotID != id || gotOwner != ownerID || !strings.EqualFold(repo.Name, node.Name) || !strings.EqualFold(repo.Owner.Login, scope.Owner) || !strings.EqualFold(repo.FullName, scope.Owner+"/"+node.Name) || !validateURL(repo.URL, scope, node.Name) {
			return Snapshot{}, fail("SOURCE_SCOPE_MISMATCH")
		}
		if fullScope {
			restID, found := restNames[strings.ToLower(repo.Name)]
			if found && (restID != id || repo.Visibility != "PUBLIC") || !found && repo.Visibility == "PUBLIC" {
				return Snapshot{}, fail("SOURCE_INCOMPLETE")
			}
		}
		if repo.Archived == nil || repo.Visibility != "PUBLIC" && repo.Visibility != "PRIVATE" && repo.Visibility != "INTERNAL" {
			return Snapshot{}, fail("SOURCE_INCOMPLETE")
		}
		result.Repositories = append(result.Repositories, Repository{ID: id, Name: repo.Name, Owner: repo.Owner.Login, URL: repo.URL, Visibility: strings.ToLower(repo.Visibility), Archived: *repo.Archived})
	}
	sort.Slice(result.Repositories, func(i, j int) bool {
		return strings.ToLower(result.Repositories[i].Name) < strings.ToLower(result.Repositories[j].Name)
	})
	return result, nil
}

// Validate checks staged discovery data again before a storage transaction.
// It returns a private, deterministically ordered copy.
func Validate(snapshot Snapshot, scope Scope) (Snapshot, error) {
	if !validScope(scope) || !strings.EqualFold(snapshot.Host, scope.Host) || !strings.EqualFold(snapshot.Owner, scope.Owner) || snapshot.OwnerType != scope.OwnerType || snapshot.OwnerID != scope.OwnerID || snapshot.Repositories == nil || len(snapshot.Repositories) > 100000 {
		return Snapshot{}, fail("SOURCE_SCOPE_MISMATCH")
	}
	policy, err := github.New(github.Config{Host: scope.Host, Owner: scope.Owner, OwnerType: scope.OwnerType, Include: scope.Include, Exclude: scope.Exclude})
	if err != nil {
		return Snapshot{}, fail("SCOPE_INVALID")
	}
	ids, names := map[string]bool{}, map[string]bool{}
	size := int64(0)
	for _, repo := range snapshot.Repositories {
		if _, err := numericID(json.Number(repo.ID)); err != nil || !validName(repo.Name) || !strings.EqualFold(repo.Owner, scope.Owner) || !policy.AllowsRepository(scope.Owner, repo.Name) || !validateURL(repo.URL, scope, repo.Name) || repo.Visibility != "public" && repo.Visibility != "private" && repo.Visibility != "internal" || ids[repo.ID] || names[strings.ToLower(repo.Name)] {
			return Snapshot{}, fail("SOURCE_INVALID")
		}
		ids[repo.ID], names[strings.ToLower(repo.Name)] = true, true
		size += int64(len(repo.ID) + len(repo.Name) + len(repo.Owner) + len(repo.URL) + len(repo.Visibility) + 64)
		if size > 64<<20 {
			return Snapshot{}, fail("SOURCE_LIMIT")
		}
	}
	result := snapshot
	result.Host = strings.ToLower(snapshot.Host)
	result.Owner = strings.ToLower(snapshot.Owner)
	result.Repositories = append([]Repository{}, snapshot.Repositories...)
	sort.Slice(result.Repositories, func(i, j int) bool {
		return strings.ToLower(result.Repositories[i].Name) < strings.ToLower(result.Repositories[j].Name)
	})
	return result, nil
}
