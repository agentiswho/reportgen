// Package issues collects a bounded, normalized view of one repository.
package issues

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/agentiswho/reportgen/internal/github"
)

type Source interface {
	Host() string
	Fetch(context.Context, github.Request) (github.Response, error)
}
type Scope struct {
	Host, Owner, Repository string
	IncludeBodies           bool
	TypeFallback            map[string]string
}
type Repository struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Owner string `json:"owner"`
}
type Label struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Color string `json:"color"`
}
type Assignee struct {
	ID    string `json:"id"`
	Login string `json:"login"`
}
type Milestone struct {
	ID           string `json:"id"`
	Number       int    `json:"number"`
	Title        string `json:"title"`
	OpenIssues   *int   `json:"open_issues"`
	ClosedIssues *int   `json:"closed_issues"`
}
type IssueType struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}
type Issue struct {
	ID          string     `json:"id"`
	Number      int        `json:"number"`
	Title       string     `json:"title"`
	State       string     `json:"state"`
	StateReason *string    `json:"state_reason"`
	Type        *IssueType `json:"issue_type"`
	TypeStatus  string     `json:"issue_type_status"`
	MappedType  *string    `json:"mapped_issue_type"`
	Labels      []Label    `json:"labels"`
	Assignees   []Assignee `json:"assignees"`
	Milestone   *Milestone `json:"milestone"`
	CreatedAt   string     `json:"created_at"`
	UpdatedAt   string     `json:"updated_at"`
	ClosedAt    *string    `json:"closed_at"`
	Body        *string    `json:"body,omitempty"`
}
type Snapshot struct {
	Repository     Repository `json:"repository"`
	TypeCapability string     `json:"issue_type_capability"`
	Issues         []Issue    `json:"issues"`
}
type Error struct{ Code string }

func (e *Error) Error() string { return e.Code }
func fail(code string) error   { return &Error{Code: code} }

var identifier = regexp.MustCompile(`(?i)^[a-z0-9](?:[a-z0-9-]{0,37}[a-z0-9])?$`)
var repositoryName = regexp.MustCompile(`(?i)^[a-z0-9._-]{1,100}$`)
var hostName = regexp.MustCompile(`(?i)^[a-z0-9](?:[a-z0-9.-]{0,251}[a-z0-9])?$`)

func validScope(s Scope) bool {
	if !hostName.MatchString(s.Host) || !identifier.MatchString(s.Owner) || !repositoryName.MatchString(s.Repository) || s.Repository == "." || s.Repository == ".." {
		return false
	}
	for _, part := range strings.Split(s.Host, ".") {
		if !identifier.MatchString(part) {
			return false
		}
	}
	return true
}

func positiveID(n json.Number) (string, error) {
	s := string(n)
	if s == "" || len(s) > 19 || s[0] == '0' {
		return "", fail("SOURCE_INVALID")
	}
	if _, err := strconv.ParseUint(s, 10, 63); err != nil {
		return "", fail("SOURCE_INVALID")
	}
	return s, nil
}
func validTime(s string) bool { _, err := time.Parse(time.RFC3339Nano, s); return err == nil }

type rawID string

func (id *rawID) UnmarshalJSON(b []byte) error {
	if len(b) > 0 && b[0] == '"' {
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		*id = rawID(s)
		return nil
	}
	var n json.Number
	if err := json.Unmarshal(b, &n); err != nil {
		return err
	}
	*id = rawID(n)
	return nil
}
func relationID(id rawID) (string, error) {
	value := string(id)
	if strings.HasPrefix(value, "node:") && len(value) > 5 && len(value) <= 261 {
		for _, c := range value[5:] {
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-' || c == '=' || c == '+' || c == '/') {
				return "", fail("SOURCE_INVALID")
			}
		}
		return value, nil
	}
	return positiveID(json.Number(value))
}

type rawLabel struct {
	ID    rawID  `json:"id"`
	Name  string `json:"name"`
	Color string `json:"color"`
}
type rawAssignee struct {
	ID    json.Number `json:"id"`
	Login string      `json:"login"`
}
type rawMilestone struct {
	ID           rawID  `json:"id"`
	Number       int    `json:"number"`
	Title        string `json:"title"`
	OpenIssues   *int   `json:"open_issues"`
	ClosedIssues *int   `json:"closed_issues"`
}
type rawType struct {
	ID   rawID  `json:"id"`
	Name string `json:"name"`
}
type rawIssue struct {
	RepositoryURL string          `json:"repository_url"`
	ID            json.Number     `json:"id"`
	Number        int             `json:"number"`
	Title         string          `json:"title"`
	State         string          `json:"state"`
	StateReason   *string         `json:"state_reason"`
	Type          json.RawMessage `json:"type"`
	Labels        []rawLabel      `json:"labels"`
	Assignees     []rawAssignee   `json:"assignees"`
	Milestone     *rawMilestone   `json:"milestone"`
	PullRequest   json.RawMessage `json:"pull_request"`
	CreatedAt     string          `json:"created_at"`
	UpdatedAt     string          `json:"updated_at"`
	ClosedAt      *string         `json:"closed_at"`
	Body          json.RawMessage `json:"body"`
}

func normalizeIssue(raw rawIssue, includeBody bool) (Issue, error) {
	if raw.Labels == nil || raw.Assignees == nil {
		return Issue{}, fail("SOURCE_INCOMPLETE")
	}
	id, err := positiveID(raw.ID)
	if err != nil {
		return Issue{}, err
	}
	if raw.Number <= 0 || len(raw.Title) == 0 || len(raw.Title) > 4096 || raw.State != "open" && raw.State != "closed" || !validTime(raw.CreatedAt) || !validTime(raw.UpdatedAt) || raw.ClosedAt != nil && !validTime(*raw.ClosedAt) {
		return Issue{}, fail("SOURCE_INVALID")
	}
	if raw.StateReason != nil && len(*raw.StateReason) > 100 {
		return Issue{}, fail("SOURCE_INVALID")
	}
	out := Issue{ID: id, Number: raw.Number, Title: raw.Title, State: raw.State, StateReason: raw.StateReason, TypeStatus: "unknown", Labels: []Label{}, Assignees: []Assignee{}, CreatedAt: raw.CreatedAt, UpdatedAt: raw.UpdatedAt, ClosedAt: raw.ClosedAt}
	if len(raw.Type) > 0 && string(raw.Type) != "null" {
		var typ rawType
		if json.Unmarshal(raw.Type, &typ) != nil || typ.Name == "" || len(typ.Name) > 256 {
			return Issue{}, fail("SOURCE_INVALID")
		}
		id, err := relationID(typ.ID)
		if err != nil {
			return Issue{}, err
		}
		out.Type = &IssueType{ID: id, Name: typ.Name}
		out.TypeStatus = "supported"
	}
	if len(raw.Labels) > 1000 || len(raw.Assignees) > 1000 {
		return Issue{}, fail("SOURCE_LIMIT")
	}
	seen := map[string]bool{}
	for _, label := range raw.Labels {
		id, err := relationID(label.ID)
		if err != nil {
			return Issue{}, err
		}
		if label.Name == "" || len(label.Name) > 512 || len(label.Color) > 32 || seen[id] {
			return Issue{}, fail("SOURCE_INVALID")
		}
		seen[id] = true
		out.Labels = append(out.Labels, Label{ID: id, Name: label.Name, Color: label.Color})
	}
	sort.Slice(out.Labels, func(i, j int) bool { return out.Labels[i].ID < out.Labels[j].ID })
	seen = map[string]bool{}
	for _, person := range raw.Assignees {
		id, err := positiveID(person.ID)
		if err != nil {
			return Issue{}, err
		}
		if person.Login == "" || len(person.Login) > 256 || seen[id] {
			return Issue{}, fail("SOURCE_INVALID")
		}
		seen[id] = true
		out.Assignees = append(out.Assignees, Assignee{ID: id, Login: person.Login})
	}
	sort.Slice(out.Assignees, func(i, j int) bool { return out.Assignees[i].ID < out.Assignees[j].ID })
	if raw.Milestone != nil {
		m := raw.Milestone
		id, err := relationID(m.ID)
		if err != nil {
			return Issue{}, err
		}
		if m.Number <= 0 || m.Title == "" || len(m.Title) > 1024 || m.OpenIssues != nil && *m.OpenIssues < 0 || m.ClosedIssues != nil && *m.ClosedIssues < 0 {
			return Issue{}, fail("SOURCE_INVALID")
		}
		out.Milestone = &Milestone{ID: id, Number: m.Number, Title: m.Title, OpenIssues: m.OpenIssues, ClosedIssues: m.ClosedIssues}
	}
	if includeBody && len(raw.Body) == 0 {
		return Issue{}, fail("SOURCE_INCOMPLETE")
	}
	if includeBody && string(raw.Body) != "null" {
		var body string
		if json.Unmarshal(raw.Body, &body) != nil || len(body) > 1<<20 {
			return Issue{}, fail("SOURCE_INVALID")
		}
		out.Body = &body
	}
	return out, nil
}

// Collect fetches and validates every page before returning a snapshot. It
// never persists partial responses and never follows Link URLs directly.
func Collect(ctx context.Context, source Source, scope Scope) (Snapshot, error) {
	if source == nil || !validScope(scope) || !strings.EqualFold(source.Host(), scope.Host) {
		return Snapshot{}, fail("SCOPE_INVALID")
	}
	repoResp, err := source.Fetch(ctx, github.Request{Resource: github.Repository, Owner: scope.Owner, Repository: scope.Repository})
	if err != nil {
		return Snapshot{}, err
	}
	if repoResp.Status != 200 || repoResp.Partial || !utf8.Valid(repoResp.Body) {
		return Snapshot{}, fail("SOURCE_INCOMPLETE")
	}
	var repo struct {
		ID       json.Number `json:"id"`
		Name     string      `json:"name"`
		FullName string      `json:"full_name"`
		Owner    struct {
			Login string `json:"login"`
		} `json:"owner"`
	}
	if json.Unmarshal(repoResp.Body, &repo) != nil || !strings.EqualFold(repo.Name, scope.Repository) || !strings.EqualFold(repo.Owner.Login, scope.Owner) || !strings.EqualFold(repo.FullName, scope.Owner+"/"+scope.Repository) {
		return Snapshot{}, fail("SOURCE_SCOPE_MISMATCH")
	}
	id, err := positiveID(repo.ID)
	if err != nil {
		return Snapshot{}, err
	}
	result := Snapshot{Repository: Repository{ID: id, Name: repo.Name, Owner: repo.Owner.Login}, Issues: []Issue{}, TypeCapability: "unknown"}
	seenID := map[string][]byte{}
	seenNumber := map[int]string{}
	seenCursor := map[string]bool{}
	after := ""
	totalBytes := 0
	for page := 1; page <= 10000; page++ {
		if err := ctx.Err(); err != nil {
			return Snapshot{}, err
		}
		response, err := source.Fetch(ctx, github.Request{Resource: github.Issues, Owner: scope.Owner, Repository: scope.Repository, Page: page, After: after})
		if err != nil {
			return Snapshot{}, err
		}
		if response.Status != 200 || response.Partial || !utf8.Valid(response.Body) {
			return Snapshot{}, fail("SOURCE_INCOMPLETE")
		}
		var raw []rawIssue
		if err := json.Unmarshal(response.Body, &raw); err != nil || raw == nil {
			return Snapshot{}, fail("SOURCE_INVALID")
		}
		if len(raw) > 100 {
			return Snapshot{}, fail("SOURCE_LIMIT")
		}
		for _, entry := range raw {
			if !matchesAPIURL(entry.RepositoryURL, scope, "/repos/"+scope.Owner+"/"+scope.Repository) {
				return Snapshot{}, fail("SOURCE_SCOPE_MISMATCH")
			}
			if len(entry.PullRequest) > 0 {
				var pr struct {
					URL string `json:"url"`
				}
				if entry.PullRequest[0] != '{' || json.Unmarshal(entry.PullRequest, &pr) != nil || entry.Number <= 0 || !matchesAPIURL(pr.URL, scope, fmt.Sprintf("/repos/%s/%s/pulls/%d", scope.Owner, scope.Repository, entry.Number)) {
					return Snapshot{}, fail("SOURCE_INVALID")
				}
				if _, err := positiveID(entry.ID); err != nil {
					return Snapshot{}, err
				}
				continue
			}
			issue, err := normalizeIssue(entry, scope.IncludeBodies)
			if err != nil {
				return Snapshot{}, err
			}
			if err := ApplyTypeFallback(&issue, scope.TypeFallback); err != nil {
				return Snapshot{}, err
			}
			encoded, err := json.Marshal(issue)
			if err != nil {
				return Snapshot{}, fail("SOURCE_INVALID")
			}
			if previous, ok := seenID[issue.ID]; ok {
				if string(previous) != string(encoded) {
					return Snapshot{}, fail("SOURCE_INCONSISTENT")
				}
				continue
			}
			if old, ok := seenNumber[issue.Number]; ok && old != issue.ID {
				return Snapshot{}, fail("SOURCE_INCONSISTENT")
			}
			totalBytes += len(encoded)
			if totalBytes > 64<<20 {
				return Snapshot{}, fail("SOURCE_LIMIT")
			}
			seenID[issue.ID] = encoded
			seenNumber[issue.Number] = issue.ID
			result.Issues = append(result.Issues, issue)
			if len(result.Issues) > 100000 {
				return Snapshot{}, fail("SOURCE_LIMIT")
			}
		}
		next, nextAfter, err := nextPage(response.Headers["Link"], scope, id, page)
		if err != nil {
			return Snapshot{}, err
		}
		if next == 0 {
			sort.Slice(result.Issues, func(i, j int) bool { return result.Issues[i].Number < result.Issues[j].Number })
			return result, nil
		}
		if next != page+1 || after != "" && nextAfter == "" {
			return Snapshot{}, fail("SOURCE_INCOMPLETE")
		}
		if nextAfter != "" {
			if seenCursor[nextAfter] {
				return Snapshot{}, fail("SOURCE_INCONSISTENT")
			}
			seenCursor[nextAfter] = true
		}
		after = nextAfter
	}
	return Snapshot{}, fail("SOURCE_LIMIT")
}

func nextPage(header string, scope Scope, repositoryID string, page int) (int, string, error) {
	if header == "" {
		return 0, "", nil
	}
	var next, last int
	var nextAfter string
	for _, part := range strings.Split(header, ",") {
		part = strings.TrimSpace(part)
		close := strings.IndexByte(part, '>')
		if len(part) < 3 || part[0] != '<' || close < 2 {
			return 0, "", fail("SOURCE_INCOMPLETE")
		}
		attrs := strings.Split(part[close+1:], ";")
		var relations []string
		for _, attr := range attrs {
			a := strings.TrimSpace(attr)
			if strings.HasPrefix(a, "rel=") {
				if relations != nil {
					return 0, "", fail("SOURCE_INCOMPLETE")
				}
				relations = strings.Fields(strings.Trim(strings.TrimPrefix(a, "rel="), `"`))
			}
		}
		if len(relations) == 0 {
			return 0, "", fail("SOURCE_INCOMPLETE")
		}
		u, err := url.Parse(part[1:close])
		if err != nil || u.Scheme != "https" || u.User != nil || u.Fragment != "" || u.Port() != "" {
			return 0, "", fail("SOURCE_INCOMPLETE")
		}
		host, prefix := "api."+strings.ToLower(scope.Host), ""
		if !strings.EqualFold(scope.Host, "github.com") && !strings.HasSuffix(strings.ToLower(scope.Host), ".ghe.com") {
			host, prefix = strings.ToLower(scope.Host), "/api/v3"
		}
		expected := fmt.Sprintf("%s/repos/%s/%s/issues", prefix, scope.Owner, scope.Repository)
		numeric := fmt.Sprintf("%s/repositories/%s/issues", prefix, repositoryID)
		if !strings.EqualFold(u.Hostname(), host) || !strings.EqualFold(u.EscapedPath(), expected) && u.EscapedPath() != numeric {
			return 0, "", fail("SOURCE_INCOMPLETE")
		}
		values, err := url.ParseQuery(u.RawQuery)
		if err != nil || len(values["page"]) != 1 || len(values["per_page"]) != 1 || len(values["state"]) != 1 || values.Get("per_page") != "100" || values.Get("state") != "all" {
			return 0, "", fail("SOURCE_INCOMPLETE")
		}
		for key, value := range values {
			if key != "page" && key != "per_page" && key != "state" && key != "after" && key != "before" {
				return 0, "", fail("SOURCE_INCOMPLETE")
			}
			if len(value) != 1 {
				return 0, "", fail("SOURCE_INCOMPLETE")
			}
		}
		for _, key := range []string{"after", "before"} {
			if v, ok := values[key]; ok && (v[0] == "" || len(v[0]) > 2048 || !utf8.ValidString(v[0]) || strings.IndexFunc(v[0], unicode.IsControl) >= 0) {
				return 0, "", fail("SOURCE_INCOMPLETE")
			}
		}
		number, err := strconv.Atoi(values.Get("page"))
		if err != nil || number < 1 || number > 10000 {
			return 0, "", fail("SOURCE_INCOMPLETE")
		}
		for _, rel := range relations {
			switch rel {
			case "next":
				if next != 0 || number != page+1 {
					return 0, "", fail("SOURCE_INCOMPLETE")
				}
				if _, present := values["before"]; present {
					return 0, "", fail("SOURCE_INCOMPLETE")
				}
				next, nextAfter = number, values.Get("after")
			case "last":
				if last != 0 {
					return 0, "", fail("SOURCE_INCOMPLETE")
				}
				last = number
			case "first", "prev":
			default:
				return 0, "", fail("SOURCE_INCOMPLETE")
			}
		}
	}
	if last != 0 && (last < page || next == 0 && last > page || next != 0 && last < next) {
		return 0, "", fail("SOURCE_INCOMPLETE")
	}
	return next, nextAfter, nil
}

// matchesAPIURL verifies returned source metadata without following the URL.
func matchesAPIURL(value string, scope Scope, path string) bool {
	u, err := url.Parse(value)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	host, prefix := "api."+strings.ToLower(scope.Host), ""
	if !strings.EqualFold(scope.Host, "github.com") && !strings.HasSuffix(strings.ToLower(scope.Host), ".ghe.com") {
		host, prefix = strings.ToLower(scope.Host), "/api/v3"
	}
	return strings.EqualFold(u.Hostname(), host) && strings.EqualFold(u.EscapedPath(), prefix+path)
}

// ApplyTypeFallback uses only explicit label mappings and preserves the raw type.
func ApplyTypeFallback(item *Issue, mapping map[string]string) error {
	item.MappedType = nil
	if item.Type != nil {
		return nil
	}
	for _, label := range item.Labels {
		if value, ok := mapping[label.Name]; ok {
			if value == "" || len(value) > 256 || !utf8.ValidString(value) {
				return fail("SOURCE_INVALID")
			}
			if item.MappedType != nil && *item.MappedType != value {
				return fail("SOURCE_MAPPING_CONFLICT")
			}
			copy := value
			item.MappedType = &copy
		}
	}
	return nil
}
