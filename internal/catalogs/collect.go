// Package catalogs collects independent, repository-scoped GitHub catalogs.
package catalogs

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
	CatalogGraphQL(context.Context, github.CatalogRequest) (github.Response, error)
}
type Scope struct{ Host, Owner, Repository, RepositoryID string }
type Label struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	Color       string  `json:"color"`
	Description *string `json:"description"`
	Default     bool    `json:"default"`
	CreatedAt   *string `json:"created_at"`
	UpdatedAt   *string `json:"updated_at"`
}
type IssueType struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	Color       string  `json:"color"`
	Description *string `json:"description"`
	Enabled     bool    `json:"enabled"`
}
type Milestone struct {
	ID           string  `json:"id"`
	Number       int     `json:"number"`
	Title        string  `json:"title"`
	Description  *string `json:"description"`
	State        string  `json:"state"`
	CreatedAt    string  `json:"created_at"`
	UpdatedAt    string  `json:"updated_at"`
	ClosedAt     *string `json:"closed_at"`
	DueOn        *string `json:"due_on"`
	OpenIssues   int     `json:"open_issues"`
	ClosedIssues int     `json:"closed_issues"`
}
type Snapshot struct {
	Kind        github.CatalogKind `json:"kind"`
	Repository  issues.Repository  `json:"repository"`
	Status      string             `json:"status"`
	Consistency string             `json:"consistency"`
	Labels      []Label            `json:"labels"`
	IssueTypes  []IssueType        `json:"issue_types"`
	Milestones  []Milestone        `json:"milestones"`
}
type Error struct{ Code string }

func (e *Error) Error() string { return e.Code }
func fail(s string) error      { return &Error{Code: s} }
func numeric(s string) bool {
	if s == "" || len(s) > 19 || s[0] == '0' {
		return false
	}
	_, e := strconv.ParseUint(s, 10, 63)
	return e == nil
}
func opaque(s string) bool {
	if s == "" || len(s) > 256 || !utf8.ValidString(s) {
		return false
	}
	for _, c := range s {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune("_-=+/", c)) {
			return false
		}
	}
	return true
}
func textOK(s string, max int, empty bool) bool {
	return (empty || s != "") && len(s) <= max && utf8.ValidString(s)
}
func optionalText(s *string, max int) bool { return s == nil || textOK(*s, max, true) }
func normalizedTime(s string) (string, bool) {
	t, e := time.Parse(time.RFC3339Nano, s)
	if e != nil || t.UTC().Year() < 1 || t.UTC().Year() > 9999 {
		return "", false
	}
	return t.UTC().Format(time.RFC3339Nano), true
}
func optionalTime(s *string) (*string, bool) {
	if s == nil {
		return nil, true
	}
	v, ok := normalizedTime(*s)
	if !ok {
		return nil, false
	}
	return &v, true
}
func fields(raw json.RawMessage, names ...string) bool {
	var m map[string]json.RawMessage
	if json.Unmarshal(raw, &m) != nil || m == nil {
		return false
	}
	for _, n := range names {
		if _, ok := m[n]; !ok {
			return false
		}
	}
	return true
}
func nonnull(raw json.RawMessage, names ...string) bool {
	var m map[string]json.RawMessage
	if json.Unmarshal(raw, &m) != nil || m == nil {
		return false
	}
	for _, n := range names {
		v, ok := m[n]
		if !ok || string(v) == "null" {
			return false
		}
	}
	return true
}

// Reject malformed UTF-8 and unpaired escaped UTF-16 surrogates before
// encoding/json can replace them with a different character.
func validJSONUnicode(raw []byte) bool {
	if !utf8.Valid(raw) {
		return false
	}
	inString := false
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if !inString {
			if c == '"' {
				inString = true
			}
			continue
		}
		if c == '"' {
			inString = false
			continue
		}
		if c != '\\' {
			continue
		}
		i++
		if i >= len(raw) {
			return false
		}
		if raw[i] != 'u' {
			continue
		}
		if i+4 >= len(raw) {
			return false
		}
		value, err := strconv.ParseUint(string(raw[i+1:i+5]), 16, 16)
		if err != nil {
			return false
		}
		i += 4
		if value >= 0xd800 && value <= 0xdbff {
			if i+6 >= len(raw) || raw[i+1] != '\\' || raw[i+2] != 'u' {
				return false
			}
			low, err := strconv.ParseUint(string(raw[i+3:i+7]), 16, 16)
			if err != nil || low < 0xdc00 || low > 0xdfff {
				return false
			}
			i += 6
		} else if value >= 0xdc00 && value <= 0xdfff {
			return false
		}
	}
	return !inString
}

type page struct {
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
		Catalog *struct {
			PageInfo json.RawMessage   `json:"pageInfo"`
			Nodes    []json.RawMessage `json:"nodes"`
		} `json:"catalog"`
	} `json:"repository"`
}

// Collect returns a snapshot only after all pages have been checked. Denied,
// unsupported, partial or malformed sources never become an empty catalog.
func Collect(ctx context.Context, source Source, scope Scope, principal string, kind github.CatalogKind) (Snapshot, error) {
	if source == nil || !strings.EqualFold(source.Host(), scope.Host) || !numeric(principal) || !numeric(scope.RepositoryID) {
		return Snapshot{}, fail("SCOPE_INVALID")
	}
	client, err := github.New(github.Config{Host: scope.Host, Owner: scope.Owner, Include: []string{scope.Repository}})
	if err != nil || !client.AllowsRepository(scope.Owner, scope.Repository) {
		return Snapshot{}, fail("SCOPE_INVALID")
	}
	if kind != github.CatalogLabels && kind != github.CatalogIssueTypes && kind != github.CatalogMilestones {
		return Snapshot{}, fail("SCOPE_INVALID")
	}
	out := Snapshot{Kind: kind, Repository: issues.Repository{ID: scope.RepositoryID, Owner: strings.ToLower(scope.Owner), Name: strings.ToLower(scope.Repository)}, Status: "pages_complete", Consistency: "non_atomic"}
	switch kind {
	case github.CatalogLabels:
		out.Labels = []Label{}
	case github.CatalogIssueTypes:
		out.IssueTypes = []IssueType{}
	case github.CatalogMilestones:
		out.Milestones = []Milestone{}
	}
	seen := map[string]string{}
	labelNames := map[string]string{}
	milestoneNumbers := map[int]string{}
	cursors := map[string]bool{}
	after := ""
	total := 0
	for pageNum := 0; pageNum < 1000; pageNum++ {
		if err := ctx.Err(); err != nil {
			return Snapshot{}, err
		}
		response, e := source.CatalogGraphQL(ctx, github.CatalogRequest{Owner: scope.Owner, Repository: scope.Repository, Kind: kind, After: after})
		if err := ctx.Err(); err != nil {
			return Snapshot{}, err
		}
		if e != nil {
			if kind == github.CatalogIssueTypes && len(response.GraphQLErrors) == 1 && response.GraphQLErrors[0].Type == "ISSUE_TYPES_UNSUPPORTED" {
				return Snapshot{}, fail("SOURCE_UNSUPPORTED")
			}
			if response.Capability == github.PermissionDenied {
				return Snapshot{}, fail("SOURCE_PERMISSION_DENIED")
			}
			return Snapshot{}, e
		}
		if response.Status != 200 || response.Partial || len(response.GraphQLErrors) > 0 {
			return Snapshot{}, fail("SOURCE_INCOMPLETE")
		}
		if len(response.Body) > 8<<20 {
			return Snapshot{}, fail("SOURCE_LIMIT")
		}
		if !validJSONUnicode(response.Body) {
			return Snapshot{}, fail("SOURCE_INVALID")
		}
		total += len(response.Body)
		if total > 64<<20 {
			return Snapshot{}, fail("SOURCE_LIMIT")
		}
		var p page
		if json.Unmarshal(response.Body, &p) != nil || p.Viewer == nil || p.Repository == nil || p.Repository.Owner == nil || p.Repository.Catalog == nil || p.Repository.Catalog.Nodes == nil {
			return Snapshot{}, fail("SOURCE_INCOMPLETE")
		}
		if string(p.Viewer.ID) != principal {
			return Snapshot{}, fail("SOURCE_PRINCIPAL_MISMATCH")
		}
		if string(p.Repository.ID) != scope.RepositoryID || !strings.EqualFold(p.Repository.Name, scope.Repository) || !strings.EqualFold(p.Repository.Owner.Login, scope.Owner) || !strings.EqualFold(p.Repository.FullName, scope.Owner+"/"+scope.Repository) {
			return Snapshot{}, fail("SOURCE_SCOPE_MISMATCH")
		}
		conn := p.Repository.Catalog
		if len(conn.Nodes) > 100 {
			return Snapshot{}, fail("SOURCE_LIMIT")
		}
		if !fields(conn.PageInfo, "hasNextPage", "endCursor") {
			return Snapshot{}, fail("SOURCE_INCOMPLETE")
		}
		var info struct {
			Next *bool   `json:"hasNextPage"`
			End  *string `json:"endCursor"`
		}
		if json.Unmarshal(conn.PageInfo, &info) != nil || info.Next == nil {
			return Snapshot{}, fail("SOURCE_INCOMPLETE")
		}
		for _, node := range conn.Nodes {
			id, encoded, e := parseNode(kind, node)
			if e != nil {
				return Snapshot{}, e
			}
			if prior, ok := seen[id]; ok {
				if prior != string(encoded) {
					return Snapshot{}, fail("SOURCE_INCONSISTENT")
				}
				continue
			}
			seen[id] = string(encoded)
			switch kind {
			case github.CatalogLabels:
				var v Label
				_ = json.Unmarshal(encoded, &v)
				name := strings.ToLower(v.Name)
				if prior, ok := labelNames[name]; ok && prior != id {
					return Snapshot{}, fail("SOURCE_INCONSISTENT")
				}
				labelNames[name] = id
				out.Labels = append(out.Labels, v)
			case github.CatalogIssueTypes:
				var v IssueType
				_ = json.Unmarshal(encoded, &v)
				out.IssueTypes = append(out.IssueTypes, v)
			case github.CatalogMilestones:
				var v Milestone
				_ = json.Unmarshal(encoded, &v)
				if prior, ok := milestoneNumbers[v.Number]; ok && prior != id {
					return Snapshot{}, fail("SOURCE_INCONSISTENT")
				}
				milestoneNumbers[v.Number] = id
				out.Milestones = append(out.Milestones, v)
			}
			if len(seen) > 100000 {
				return Snapshot{}, fail("SOURCE_LIMIT")
			}
		}
		if *info.Next && len(conn.Nodes) == 0 {
			return Snapshot{}, fail("SOURCE_INCOMPLETE")
		}
		if !*info.Next {
			sort.Slice(out.Labels, func(i, j int) bool { return out.Labels[i].ID < out.Labels[j].ID })
			sort.Slice(out.IssueTypes, func(i, j int) bool { return out.IssueTypes[i].ID < out.IssueTypes[j].ID })
			sort.Slice(out.Milestones, func(i, j int) bool { return out.Milestones[i].ID < out.Milestones[j].ID })
			if err := ctx.Err(); err != nil {
				return Snapshot{}, err
			}
			return out, nil
		}
		if info.End == nil || *info.End == "" || len(*info.End) > 2048 || !utf8.ValidString(*info.End) || strings.IndexFunc(*info.End, unicode.IsControl) >= 0 || cursors[*info.End] {
			return Snapshot{}, fail("SOURCE_INCOMPLETE")
		}
		after = *info.End
		cursors[after] = true
	}
	return Snapshot{}, fail("SOURCE_LIMIT")
}

func parseNode(kind github.CatalogKind, raw json.RawMessage) (string, []byte, error) {
	switch kind {
	case github.CatalogLabels:
		if !fields(raw, "id", "name", "color", "description", "isDefault", "createdAt", "updatedAt") || !nonnull(raw, "id", "name", "color", "isDefault") {
			return "", nil, fail("SOURCE_INCOMPLETE")
		}
		var n struct {
			ID, Name, Color      string
			Description          *string
			Default              *bool `json:"isDefault"`
			CreatedAt, UpdatedAt *string
		}
		if json.Unmarshal(raw, &n) != nil || !opaque(n.ID) || !textOK(n.Name, 512, false) || !textOK(n.Color, 32, true) || !optionalText(n.Description, 4096) || n.Default == nil {
			return "", nil, fail("SOURCE_INVALID")
		}
		created, ok := optionalTime(n.CreatedAt)
		if !ok {
			return "", nil, fail("SOURCE_INVALID")
		}
		updated, ok := optionalTime(n.UpdatedAt)
		if !ok {
			return "", nil, fail("SOURCE_INVALID")
		}
		if created != nil && updated != nil {
			a, _ := time.Parse(time.RFC3339Nano, *created)
			b, _ := time.Parse(time.RFC3339Nano, *updated)
			if b.Before(a) {
				return "", nil, fail("SOURCE_INCONSISTENT")
			}
		}
		v := Label{ID: "node:" + n.ID, Name: n.Name, Color: n.Color, Description: n.Description, Default: *n.Default, CreatedAt: created, UpdatedAt: updated}
		data, e := json.Marshal(v)
		return v.ID, data, e
	case github.CatalogIssueTypes:
		if !fields(raw, "id", "name", "color", "description", "isEnabled") || !nonnull(raw, "id", "name", "color", "isEnabled") {
			return "", nil, fail("SOURCE_INCOMPLETE")
		}
		var n struct {
			ID, Name, Color string
			Description     *string
			Enabled         *bool `json:"isEnabled"`
		}
		if json.Unmarshal(raw, &n) != nil || !opaque(n.ID) || !textOK(n.Name, 512, false) || !textOK(n.Color, 64, false) || !optionalText(n.Description, 4096) || n.Enabled == nil {
			return "", nil, fail("SOURCE_INVALID")
		}
		v := IssueType{ID: "node:" + n.ID, Name: n.Name, Color: n.Color, Description: n.Description, Enabled: *n.Enabled}
		data, e := json.Marshal(v)
		return v.ID, data, e
	case github.CatalogMilestones:
		if !fields(raw, "id", "number", "title", "description", "state", "createdAt", "updatedAt", "closedAt", "dueOn", "openIssueCount", "closedIssueCount") || !nonnull(raw, "id", "number", "title", "state", "createdAt", "updatedAt", "openIssueCount", "closedIssueCount") {
			return "", nil, fail("SOURCE_INCOMPLETE")
		}
		var n struct {
			ID, Title, State, CreatedAt, UpdatedAt string
			Number                                 *int
			Description, ClosedAt, DueOn           *string
			Open                                   *int `json:"openIssueCount"`
			Closed                                 *int `json:"closedIssueCount"`
		}
		if json.Unmarshal(raw, &n) != nil || !opaque(n.ID) || n.Number == nil || *n.Number < 1 || int64(*n.Number) > 2147483647 || !textOK(n.Title, 1024, false) || !optionalText(n.Description, 1<<20) || n.State != "OPEN" && n.State != "CLOSED" || n.Open == nil || *n.Open < 0 || int64(*n.Open) > 2147483647 || n.Closed == nil || *n.Closed < 0 || int64(*n.Closed) > 2147483647 {
			return "", nil, fail("SOURCE_INVALID")
		}
		created, ok := normalizedTime(n.CreatedAt)
		if !ok {
			return "", nil, fail("SOURCE_INVALID")
		}
		updated, ok := normalizedTime(n.UpdatedAt)
		if !ok {
			return "", nil, fail("SOURCE_INVALID")
		}
		a, _ := time.Parse(time.RFC3339Nano, created)
		b, _ := time.Parse(time.RFC3339Nano, updated)
		if b.Before(a) {
			return "", nil, fail("SOURCE_INCONSISTENT")
		}
		closed, ok := optionalTime(n.ClosedAt)
		if !ok {
			return "", nil, fail("SOURCE_INVALID")
		}
		due, ok := optionalTime(n.DueOn)
		if !ok {
			return "", nil, fail("SOURCE_INVALID")
		}
		v := Milestone{ID: "node:" + n.ID, Number: *n.Number, Title: n.Title, Description: n.Description, State: strings.ToLower(n.State), CreatedAt: created, UpdatedAt: updated, ClosedAt: closed, DueOn: due, OpenIssues: *n.Open, ClosedIssues: *n.Closed}
		data, e := json.Marshal(v)
		return v.ID, data, e
	default:
		return "", nil, fail("SCOPE_INVALID")
	}
}
