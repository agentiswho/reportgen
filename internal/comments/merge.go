// Package comments handles explicitly collected, untrusted comment content.
package comments

import (
	"errors"
	"sort"
	"strconv"
	"time"
	"unicode/utf8"
)

const maxComments = 100000
const maxBytes = 64 << 20

var ErrInvalid = errors.New("COMMENTS_INVALID")

// Comment keeps body private to prevent default JSON and formatted diagnostics
// from disclosing untrusted content. Body access is explicit.
type Comment struct {
	ID        string    `json:"id"`
	IssueID   string    `json:"issue_id"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	body      string
}

func (c Comment) Body() string     { return c.body }
func (c Comment) String() string   { return "Comment{body:[REDACTED]}" }
func (c Comment) GoString() string { return c.String() }

func validID(s string) bool {
	if s == "" || len(s) > 19 || s[0] == '0' {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	_, err := strconv.ParseUint(s, 10, 63)
	return err == nil
}

func validTime(t time.Time) bool { y := t.UTC().Year(); return !t.IsZero() && y >= 1 && y <= 9999 }

// NewComment validates a source record without printing any source content.
func NewComment(id, issueID string, created, updated time.Time, body string) (Comment, error) {
	if !validID(id) || !validID(issueID) || !validTime(created) || !validTime(updated) || updated.Before(created) || len(body) > 1<<20 || !utf8.ValidString(body) {
		return Comment{}, ErrInvalid
	}
	return Comment{ID: id, IssueID: issueID, CreatedAt: created.UTC(), UpdatedAt: updated.UTC(), body: body}, nil
}

// Result preserves previous observations when a refresh is not complete.
type Result struct {
	Status   string
	Comments []Comment
}

// Merge applies a complete incremental observation without treating denial or
// partial retrieval as an empty successful conversation. Identical overlap is
// deduplicated; conflicting identities or equal-time content fail closed.
func Merge(issueID string, previous, incoming []Comment, status string, complete bool) (Result, error) {
	if !validID(issueID) || len(previous) > maxComments || len(incoming) > maxComments || !validStatus(status) || complete && status != "supported" {
		return Result{}, ErrInvalid
	}
	if status != "supported" || !complete {
		prior, err := validated(issueID, previous)
		if err != nil {
			return Result{}, err
		}
		if status == "supported" {
			status = "incomplete"
		}
		return Result{Status: status, Comments: prior}, nil
	}
	combined := make([]Comment, 0, len(previous)+len(incoming))
	combined = append(combined, previous...)
	combined = append(combined, incoming...)
	out, err := validated(issueID, combined)
	if err != nil {
		return Result{}, err
	}
	return Result{Status: "complete", Comments: out}, nil
}

func validated(issueID string, input []Comment) ([]Comment, error) {
	byID := make(map[string]Comment, len(input))
	type version struct {
		id      string
		updated time.Time
	}
	versions := make(map[version]string, len(input))
	total := 0
	for _, c := range input {
		canonical, err := NewComment(c.ID, c.IssueID, c.CreatedAt, c.UpdatedAt, c.body)
		if err != nil || c.IssueID != issueID {
			return nil, ErrInvalid
		}
		total += len(c.body)
		// Overlapping refreshes may contain both old and new copies. Bound the
		// temporary input separately from the retained, deduplicated output.
		if total > 2*maxBytes {
			return nil, ErrInvalid
		}
		key := version{c.ID, canonical.UpdatedAt}
		if body, ok := versions[key]; ok && body != c.body {
			return nil, ErrInvalid
		}
		versions[key] = c.body
		if prior, ok := byID[c.ID]; ok {
			if !prior.CreatedAt.Equal(c.CreatedAt) || prior.UpdatedAt.Equal(c.UpdatedAt) && prior.body != c.body {
				return nil, ErrInvalid
			}
			if prior.UpdatedAt.After(c.UpdatedAt) {
				continue
			}
		}
		byID[c.ID] = canonical
	}
	if len(byID) > maxComments {
		return nil, ErrInvalid
	}
	out := make([]Comment, 0, len(byID))
	total = 0
	for _, c := range byID {
		total += len(c.body)
		if total > maxBytes {
			return nil, ErrInvalid
		}
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func validStatus(s string) bool {
	return s == "supported" || s == "unsupported" || s == "permission_denied" || s == "disabled" || s == "unknown"
}
