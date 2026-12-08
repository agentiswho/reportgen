package comments

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"
)

var ErrSource = errors.New("COMMENTS_SOURCE_UNAVAILABLE")

// Scope binds collection to one authenticated viewer and one retained issue.
// Disabled is the zero value and causes no source requests.
type Scope struct {
	Enabled      bool
	Host         string
	RepositoryID string
	IssueID      string
	IssueNumber  int
	PrincipalID  string
	Since        *time.Time
}

// Page holds one response already parsed by a source adapter. Every supported
// page must provide identity and pagination evidence from that response.
type Page struct {
	Host         string
	RepositoryID string
	IssueID      string
	IssueNumber  int
	PrincipalID  string
	Page         int
	Capability   string
	Items        []Comment
	HasNext      *bool
}

// Source performs only scoped, authenticated reads; implementations must not
// follow untrusted links and must bind identity evidence to each page.
type Source interface {
	CommentPage(context.Context, Scope, int) (Page, error)
}

// Collect keeps retained comments unchanged on denial, errors or incomplete
// pagination. Source error text is never included in the returned error.
func Collect(ctx context.Context, source Source, scope Scope, previous []Comment) (Result, error) {
	if !scope.Enabled {
		if scope.IssueID == "" && len(previous) == 0 {
			return Result{Status: "disabled", Comments: []Comment{}}, nil
		}
		return Merge(scope.IssueID, previous, nil, "disabled", false)
	}
	if source == nil || !validID(scope.RepositoryID) || !validID(scope.IssueID) || !validID(scope.PrincipalID) || scope.IssueNumber <= 0 || !validHost(scope.Host) || scope.Since != nil && !validTime(*scope.Since) {
		return Result{}, ErrInvalid
	}
	if scope.Since != nil {
		since := scope.Since.UTC()
		scope.Since = &since
	}
	// Validate the previously retained set before issuing any network request.
	prior, err := validated(scope.IssueID, previous)
	if err != nil {
		return Result{}, err
	}
	failed := func(err error) (Result, error) { return Result{Status: "incomplete", Comments: prior}, err }
	items := []Comment{}
	total := 0
	for pageNumber := 1; pageNumber <= 10000; pageNumber++ {
		if err := ctx.Err(); err != nil {
			return failed(err)
		}
		pageScope := scope
		if scope.Since != nil {
			since := *scope.Since
			pageScope.Since = &since
		}
		page, err := source.CommentPage(ctx, pageScope, pageNumber)
		if err != nil {
			if ctx.Err() != nil {
				return failed(ctx.Err())
			}
			return Result{Status: "unknown", Comments: prior}, ErrSource
		}
		if err := ctx.Err(); err != nil {
			return failed(err)
		}
		if !validStatus(page.Capability) {
			return failed(ErrInvalid)
		}
		if !strings.EqualFold(page.Host, scope.Host) || page.RepositoryID != scope.RepositoryID || page.IssueID != scope.IssueID || page.IssueNumber != scope.IssueNumber || page.PrincipalID != scope.PrincipalID || page.Page != pageNumber {
			return failed(ErrInvalid)
		}
		if page.Capability != "supported" {
			if len(page.Items) != 0 || page.HasNext != nil {
				return failed(ErrInvalid)
			}
			return Merge(scope.IssueID, previous, nil, page.Capability, false)
		}
		if page.Items == nil || page.HasNext == nil || len(page.Items) > 100 {
			return failed(ErrInvalid)
		}
		for _, item := range page.Items {
			canonical, e := NewComment(item.ID, item.IssueID, item.CreatedAt, item.UpdatedAt, item.body)
			if e != nil || canonical.IssueID != scope.IssueID {
				return failed(ErrInvalid)
			}
			total += len(canonical.body)
			if total > maxBytes || len(items) >= maxComments {
				return failed(ErrInvalid)
			}
			items = append(items, canonical)
		}
		if !*page.HasNext {
			merged, err := Merge(scope.IssueID, previous, items, "supported", true)
			if err != nil {
				return failed(err)
			}
			return merged, nil
		}
	}
	return failed(ErrSource)
}

func validHost(host string) bool {
	if host == "" || len(host) > 253 || !utf8.ValidString(host) {
		return false
	}
	for _, part := range strings.Split(host, ".") {
		if part == "" || len(part) > 63 || part[0] == '-' || part[len(part)-1] == '-' {
			return false
		}
		for _, c := range part {
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-') {
				return false
			}
		}
	}
	return true
}
