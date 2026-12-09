package catalogs

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/agentiswho/reportgen/internal/github"
)

type fakeSource struct {
	pages []github.Response
	calls []github.CatalogRequest
	err   error
}

func (*fakeSource) Host() string { return "github.com" }
func (f *fakeSource) CatalogGraphQL(_ context.Context, req github.CatalogRequest) (github.Response, error) {
	f.calls = append(f.calls, req)
	if len(f.calls) > len(f.pages) {
		return github.Response{}, fmt.Errorf("unexpected request")
	}
	return f.pages[len(f.calls)-1], f.err
}
func pageFixture(nodes string, next bool, cursor string) github.Response {
	end := "null"
	if cursor != "" {
		end = fmt.Sprintf("%q", cursor)
	}
	body := fmt.Sprintf(`{"viewer":{"databaseId":100},"repository":{"databaseId":101,"name":"app","nameWithOwner":"example/app","owner":{"login":"example"},"catalog":{"pageInfo":{"hasNextPage":%t,"endCursor":%s},"nodes":[%s]}}}`, next, end, nodes)
	return github.Response{Status: 200, Body: []byte(body)}
}
func scope() Scope {
	return Scope{Host: "github.com", Owner: "example", Repository: "app", RepositoryID: "101"}
}

type cancelingCatalogSource struct {
	pages    []github.Response
	calls    int
	cancelAt int
	cancel   context.CancelFunc
}

func (*cancelingCatalogSource) Host() string { return "github.com" }
func (s *cancelingCatalogSource) CatalogGraphQL(_ context.Context, _ github.CatalogRequest) (github.Response, error) {
	s.calls++
	if s.calls == s.cancelAt {
		s.cancel()
	}
	if s.calls > len(s.pages) {
		return github.Response{}, fmt.Errorf("unexpected request")
	}
	return s.pages[s.calls-1], nil
}

func TestCatalogCollectCancellationDiscardsSnapshot(t *testing.T) {
	for _, tc := range []struct {
		name                string
		cancelAt, wantCalls int
		pre                 bool
	}{
		{"before first page", 0, 0, true},
		{"during first page", 1, 1, false},
		{"during last page", 2, 2, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			source := &cancelingCatalogSource{pages: []github.Response{pageFixture(labelA, true, "cursor"), pageFixture(labelB, false, "")}, cancelAt: tc.cancelAt, cancel: cancel}
			if tc.pre {
				cancel()
			}
			got, err := Collect(ctx, source, scope(), "100", github.CatalogLabels)
			if !errors.Is(err, context.Canceled) || source.calls != tc.wantCalls || got.Status != "" || got.Labels != nil {
				t.Fatal("canceled collection returned data or requested another page", err)
			}
		})
	}
}

func TestCatalogCollectPreservesExpiredDeadline(t *testing.T) {
	ctx, cancel := context.WithDeadline(context.Background(), time.Unix(1, 0))
	defer cancel()
	source := &fakeSource{}
	got, err := Collect(ctx, source, scope(), "100", github.CatalogLabels)
	if !errors.Is(err, context.DeadlineExceeded) || len(source.calls) != 0 || got.Status != "" {
		t.Fatal("expired deadline not preserved", err)
	}
}

const labelA = `{"id":"labelA","name":"Used","color":"ffffff","description":null,"isDefault":false,"createdAt":null,"updatedAt":null}`
const labelB = `{"id":"labelB","name":"Unused","color":"000000","description":"Description","isDefault":true,"createdAt":"2026-01-01T00:00:00Z","updatedAt":"2026-01-02T00:00:00Z"}`
const typeA = `{"id":"typeA","name":"Task","color":"BLUE","description":null,"isEnabled":true}`
const typeB = `{"id":"typeB","name":"Disabled","color":"GRAY","description":"Old","isEnabled":false}`
const milestoneA = `{"id":"milestoneA","number":1,"title":"First","description":null,"state":"OPEN","createdAt":"2026-01-01T00:00:00Z","updatedAt":"2026-01-02T00:00:00Z","closedAt":null,"dueOn":null,"openIssueCount":0,"closedIssueCount":0}`
const milestoneB = `{"id":"milestoneB","number":2,"title":"Second","description":"Done","state":"CLOSED","createdAt":"2026-01-01T00:00:00Z","updatedAt":"2026-01-02T00:00:00Z","closedAt":"2026-01-02T00:00:00Z","dueOn":null,"openIssueCount":1,"closedIssueCount":3}`

func TestCatalogsCollectUnusedItemsAndDeduplicatePages(t *testing.T) {
	for _, tc := range []struct {
		kind          github.CatalogKind
		first, second string
	}{{github.CatalogLabels, labelA, labelB}, {github.CatalogIssueTypes, typeA, typeB}, {github.CatalogMilestones, milestoneA, milestoneB}} {
		t.Run(string(tc.kind), func(t *testing.T) {
			f := &fakeSource{pages: []github.Response{pageFixture(tc.first, true, "cursor"), pageFixture(tc.first+","+tc.second, false, "")}}
			got, err := Collect(context.Background(), f, scope(), "100", tc.kind)
			if err != nil {
				t.Fatal(err)
			}
			if got.Status != "pages_complete" || got.Consistency != "non_atomic" || got.Repository.ID != "101" || len(f.calls) != 2 || f.calls[1].After != "cursor" {
				t.Fatal("source or pagination lost")
			}
			switch tc.kind {
			case github.CatalogLabels:
				if len(got.Labels) != 2 || got.Labels[1].Name != "Unused" || got.Labels[0].ID != "node:labelA" || got.Labels[0].Description != nil || got.IssueTypes != nil || got.Milestones != nil {
					t.Fatal("labels or capability lost")
				}
			case github.CatalogIssueTypes:
				if len(got.IssueTypes) != 2 || got.IssueTypes[1].Enabled || got.IssueTypes[0].ID != "node:typeA" {
					t.Fatal("issue types lost")
				}
			case github.CatalogMilestones:
				if len(got.Milestones) != 2 || got.Milestones[0].OpenIssues != 0 || got.Milestones[0].DueOn != nil || got.Milestones[1].State != "closed" || got.Milestones[1].ClosedIssues != 3 {
					t.Fatal("raw milestone facts lost")
				}
			}
		})
	}
}
func TestCatalogRejectsPartialMismatchedAndConflictingPages(t *testing.T) {
	for _, tc := range []struct {
		name          string
		first, second github.Response
		code          string
	}{
		{"principal", pageFixture(labelA, true, "cursor"), replace(pageFixture(labelB, false, ""), `"databaseId":100`, `"databaseId":200`), "SOURCE_PRINCIPAL_MISMATCH"},
		{"repository", pageFixture(labelA, true, "cursor"), replace(pageFixture(labelB, false, ""), `"databaseId":101`, `"databaseId":102`), "SOURCE_SCOPE_MISMATCH"},
		{"cursor-loop", pageFixture(labelA, true, "cursor"), pageFixture(labelB, true, "cursor"), "SOURCE_INCOMPLETE"},
		{"empty-continuation", pageFixture(labelA, true, "cursor"), pageFixture("", true, "next"), "SOURCE_INCOMPLETE"},
		{"conflicting-identity", pageFixture(labelA, true, "cursor"), pageFixture(strings.Replace(labelA, "Used", "Changed", 1), false, ""), "SOURCE_INCONSISTENT"},
		{"partial", pageFixture(labelA, true, "cursor"), github.Response{Status: 200, Partial: true}, "SOURCE_INCOMPLETE"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Collect(context.Background(), &fakeSource{pages: []github.Response{tc.first, tc.second}}, scope(), "100", github.CatalogLabels)
			problem, ok := err.(*Error)
			if !ok || problem.Code != tc.code || got.Status != "" || got.Labels != nil {
				t.Fatal("invalid catalog accepted", err)
			}
		})
	}
}
func replace(r github.Response, from, to string) github.Response {
	r.Body = []byte(strings.Replace(string(r.Body), from, to, 1))
	return r
}
func TestCatalogRejectsMissingCountsAndClassifiesCapability(t *testing.T) {
	for _, node := range []string{strings.Replace(milestoneA, `"openIssueCount":0`, `"openIssueCount":null`, 1), strings.Replace(milestoneA, `,"closedIssueCount":0`, "", 1)} {
		if got, err := Collect(context.Background(), &fakeSource{pages: []github.Response{pageFixture(node, false, "")}}, scope(), "100", github.CatalogMilestones); err == nil || got.Status != "" {
			t.Fatal("unavailable counter treated as zero")
		}
	}
	for _, tc := range []struct {
		resp github.Response
		err  error
		code string
	}{
		{github.Response{GraphQLErrors: []github.GraphQLError{{Type: "ISSUE_TYPES_UNSUPPORTED"}}}, &github.Error{Code: "GH_REQUEST_FAILED"}, "SOURCE_UNSUPPORTED"},
		{github.Response{Capability: github.PermissionDenied}, &github.Error{Code: "GH_PERMISSION_DENIED"}, "SOURCE_PERMISSION_DENIED"},
	} {
		got, err := Collect(context.Background(), &fakeSource{pages: []github.Response{tc.resp}, err: tc.err}, scope(), "100", github.CatalogIssueTypes)
		problem, ok := err.(*Error)
		if !ok || problem.Code != tc.code || got.Status != "" || got.IssueTypes != nil {
			t.Fatal("capability failure hidden", err)
		}
	}
}

func TestCatalogRejectsConflictingNamesNumbersAndTimes(t *testing.T) {
	duplicateLabel := strings.Replace(strings.Replace(labelA, "labelA", "otherID", 1), "Used", "used", 1)
	duplicateNumber := strings.Replace(milestoneB, `"number":2`, `"number":1`, 1)
	reversed := strings.Replace(labelB, "2026-01-02T00:00:00Z", "2025-01-01T00:00:00Z", 1)
	for _, tc := range []struct {
		kind  github.CatalogKind
		nodes string
	}{{github.CatalogLabels, labelA + "," + duplicateLabel}, {github.CatalogMilestones, milestoneA + "," + duplicateNumber}, {github.CatalogLabels, reversed}} {
		got, err := Collect(context.Background(), &fakeSource{pages: []github.Response{pageFixture(tc.nodes, false, "")}}, scope(), "100", tc.kind)
		problem, ok := err.(*Error)
		if !ok || problem.Code != "SOURCE_INCONSISTENT" || got.Status != "" {
			t.Fatal("inconsistent catalog accepted", err)
		}
	}
}

func TestCatalogRejectsInvalidUnicodeWithoutReplacingIt(t *testing.T) {
	for _, node := range []string{
		strings.Replace(labelA, "Used", string([]byte{0xff}), 1),
		strings.Replace(labelB, "Description", string([]byte{0xff}), 1),
		strings.Replace(labelA, "Used", `\uD800`, 1),
		strings.Replace(labelA, "Used", `\uDC00`, 1),
	} {
		got, err := Collect(context.Background(), &fakeSource{pages: []github.Response{pageFixture(node, false, "")}}, scope(), "100", github.CatalogLabels)
		problem, ok := err.(*Error)
		if !ok || problem.Code != "SOURCE_INVALID" || got.Status != "" {
			t.Fatal("malformed unicode accepted", err)
		}
	}
	node := strings.Replace(labelA, "Used", `\uD83D\uDE00`, 1)
	got, err := Collect(context.Background(), &fakeSource{pages: []github.Response{pageFixture(node, false, "")}}, scope(), "100", github.CatalogLabels)
	if err != nil || got.Labels[0].Name != "😀" {
		t.Fatal("valid unicode rejected", err)
	}
}
