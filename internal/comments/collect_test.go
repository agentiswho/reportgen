package comments

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"
)

type fakePageSource struct {
	pages  map[int]Page
	failAt int
	calls  int
}

func (s *fakePageSource) CommentPage(_ context.Context, _ Scope, n int, cursor string) (Page, error) {
	s.calls++
	if n == 1 && cursor != "" || n > 1 && cursor != "cursor-"+strconv.Itoa(n-1) {
		return Page{}, errors.New("unexpected cursor")
	}
	if n == s.failAt {
		return Page{}, errors.New("synthetic confidential source text")
	}
	p, ok := s.pages[n]
	if !ok {
		return Page{}, errors.New("unexpected page")
	}
	return p, nil
}
func boolPtr(v bool) *bool { return &v }
func testScope() Scope {
	return Scope{Enabled: true, Host: "github.com", Owner: "example", Repository: "app", RepositoryID: "5", IssueID: "1", IssueNumber: 10, PrincipalID: "7"}
}
func page(scope Scope, n int, more bool, items []Comment) Page {
	cursor := ""
	if more {
		cursor = "cursor-" + strconv.Itoa(n)
	}
	return Page{Host: scope.Host, Owner: scope.Owner, Repository: scope.Repository, RepositoryID: scope.RepositoryID, IssueID: scope.IssueID, IssueNumber: scope.IssueNumber, PrincipalID: scope.PrincipalID, Page: n, Capability: "supported", Items: items, HasNext: boolPtr(more), NextCursor: cursor}
}

func TestCollectRejectsRepeatingCursor(t *testing.T) {
	scope := testScope()
	first, second := page(scope, 1, true, []Comment{}), page(scope, 2, true, []Comment{})
	second.NextCursor = first.NextCursor
	s := &fakePageSource{pages: map[int]Page{1: first, 2: second}}
	got, err := Collect(context.Background(), s, scope, nil)
	if err != ErrInvalid || got.Status != "incomplete" || s.calls != 2 {
		t.Fatalf("got %#v, %v, calls %d", got, err, s.calls)
	}
}

func TestDisabledCollectionMakesNoRequest(t *testing.T) {
	scope := testScope()
	scope.Enabled = false
	s := &fakePageSource{}
	got, err := Collect(context.Background(), s, scope, nil)
	if err != nil || got.Status != "disabled" || s.calls != 0 {
		t.Fatalf("got %#v, %v, calls %d", got, err, s.calls)
	}
	got, err = Collect(context.Background(), s, Scope{}, nil)
	if err != nil || got.Status != "disabled" || got.Comments == nil || s.calls != 0 {
		t.Fatalf("zero scope: %#v, %v, calls %d", got, err, s.calls)
	}
}

func TestCollectAllVerifiedPages(t *testing.T) {
	scope := testScope()
	first := sample(t, "10", "1", "2026-01-02T00:00:00Z", "first")
	second := sample(t, "20", "1", "2026-01-03T00:00:00Z", "second")
	s := &fakePageSource{pages: map[int]Page{1: page(scope, 1, true, []Comment{first}), 2: page(scope, 2, false, []Comment{second})}}
	got, err := Collect(context.Background(), s, scope, nil)
	if err != nil || got.Status != "complete" || len(got.Comments) != 2 || s.calls != 2 {
		t.Fatalf("got %#v, %v, calls %d", got, err, s.calls)
	}
}

func TestCollectPreservesOldOnDenialOrSourceFailure(t *testing.T) {
	scope := testScope()
	old := sample(t, "10", "1", "2026-01-02T00:00:00Z", "old")
	newer := sample(t, "10", "1", "2026-01-03T00:00:00Z", "new")
	for _, denied := range []bool{false, true} {
		s := &fakePageSource{pages: map[int]Page{1: page(scope, 1, true, []Comment{newer})}, failAt: 2}
		if denied {
			s.failAt = 0
			p := page(scope, 2, false, nil)
			p.Capability, p.HasNext = "permission_denied", nil
			s.pages[2] = p
		}
		got, err := Collect(context.Background(), s, scope, []Comment{old})
		if denied && (err != nil || got.Status != "permission_denied") || !denied && (err != ErrSource || strings.Contains(err.Error(), "confidential")) {
			t.Fatalf("status %q err %v", got.Status, err)
		}
		if len(got.Comments) != 1 || got.Comments[0].Body() != "old" {
			t.Fatalf("previous data lost: %#v", got)
		}
	}
}

func TestCollectRejectsWrongScopeDenialAfterFirstPage(t *testing.T) {
	scope := testScope()
	old := sample(t, "10", "1", "2026-01-02T00:00:00Z", "old")
	denial := page(scope, 2, false, nil)
	denial.Capability, denial.HasNext, denial.PrincipalID = "permission_denied", nil, "8"
	s := &fakePageSource{pages: map[int]Page{1: page(scope, 1, true, []Comment{}), 2: denial}}
	got, err := Collect(context.Background(), s, scope, []Comment{old})
	if err != ErrInvalid || got.Status != "incomplete" || len(got.Comments) != 1 || got.Comments[0].Body() != "old" {
		t.Fatalf("got %#v, %v", got, err)
	}
}

func TestCollectRejectsInvalidPageEvidence(t *testing.T) {
	scope := testScope()
	for _, mutate := range []func(*Page){
		func(p *Page) { p.PrincipalID = "8" }, func(p *Page) { p.RepositoryID = "6" }, func(p *Page) { p.Owner = "other" }, func(p *Page) { p.Repository = "other" }, func(p *Page) { p.IssueID = "2" }, func(p *Page) { p.Page = 2 }, func(p *Page) { p.HasNext = nil }, func(p *Page) { p.Items = nil },
	} {
		p := page(scope, 1, false, []Comment{})
		mutate(&p)
		if _, err := Collect(context.Background(), &fakePageSource{pages: map[int]Page{1: p}}, scope, nil); err != ErrInvalid {
			t.Fatalf("invalid page: %v", err)
		}
	}
}

func TestCollectHonorsCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	source := &fakePageSource{}
	if _, err := Collect(ctx, source, testScope(), nil); !errors.Is(err, context.Canceled) || source.calls != 0 {
		t.Fatalf("got %v, calls %d", err, source.calls)
	}
}
