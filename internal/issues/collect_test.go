package issues

import (
	"context"
	"errors"
	"testing"

	"github.com/agentiswho/reportgen/internal/github"
)

type fakeSource struct {
	host       string
	repository *github.Response
	pages      map[int]github.Response
	calls      []github.Request
}

func (f *fakeSource) Host() string {
	if f.host != "" {
		return f.host
	}
	return "github.com"
}

func (f *fakeSource) Fetch(_ context.Context, req github.Request) (github.Response, error) {
	f.calls = append(f.calls, req)
	if req.Resource == github.Repository {
		if f.repository != nil {
			return *f.repository, nil
		}
		return github.Response{Status: 200, Body: []byte(`{"id":101,"name":"app","full_name":"example/app","owner":{"login":"example"}}`), Capability: github.Supported}, nil
	}
	if r, ok := f.pages[req.Page]; ok {
		return r, nil
	}
	return github.Response{}, errors.New("unexpected page")
}

func TestCollectPagesDeduplicatesAndExcludesPullRequests(t *testing.T) {
	src := &fakeSource{pages: map[int]github.Response{
		1: {Status: 200, Capability: github.Supported, Headers: map[string]string{"Link": `<https://api.github.com/repositories/101/issues?per_page=100&page=2&state=all&after=cursor-two>; rel="next"`}, Body: []byte(`[{"repository_url":"https://api.github.com/repos/example/app","id":1,"number":10,"title":"First","state":"open","state_reason":null,"labels":[{"id":20,"name":"triage","color":"abcdef"}],"assignees":[{"id":30,"login":"person"}],"milestone":{"id":40,"number":2,"title":"M1","open_issues":3,"closed_issues":5},"created_at":"2026-01-01T00:00:00Z","updated_at":"2026-01-02T00:00:00Z","closed_at":null,"body":"private text"},{"repository_url":"https://api.github.com/repos/example/app","id":999,"number":11,"pull_request":{"url":"https://api.github.com/repos/example/app/pulls/11"}}]`)},
		2: {Status: 200, Capability: github.Supported, Headers: map[string]string{"Link": `<https://api.github.com/repositories/101/issues?per_page=100&page=1&state=all&before=cursor-one>; rel="prev"`}, Body: []byte(`[{"repository_url":"https://api.github.com/repos/example/app","id":2,"number":12,"title":"Second","state":"closed","state_reason":"completed","labels":[],"assignees":[],"milestone":null,"created_at":"2026-01-01T00:00:00Z","updated_at":"2026-01-03T00:00:00Z","closed_at":"2026-01-03T00:00:00Z"}]`)},
	}}
	got, err := Collect(context.Background(), src, Scope{Host: "github.com", Owner: "example", Repository: "app"})
	if err != nil {
		t.Fatal(err)
	}
	if got.Repository.ID != "101" || len(got.Issues) != 2 || len(src.calls) != 3 {
		t.Fatalf("collection did not traverse pages or filter PRs: %+v", got)
	}
	if src.calls[2].After != "cursor-two" {
		t.Fatal("next-page cursor was not retained")
	}
	first := got.Issues[0]
	if first.ID != "1" || len(first.Labels) != 1 || first.Labels[0].ID != "20" || len(first.Assignees) != 1 || first.Assignees[0].ID != "30" || first.Milestone == nil || first.Milestone.ID != "40" || (first.Milestone.OpenIssues == nil || *first.Milestone.OpenIssues != 3) || first.TypeStatus != "unknown" {
		t.Fatalf("relations or type evidence lost: %+v", first)
	}
	if first.Body != nil {
		t.Fatal("body retained without opt-in")
	}
}

func TestUntrustedPaginationCannotChangeScope(t *testing.T) {
	src := &fakeSource{pages: map[int]github.Response{1: {Status: 200, Capability: github.Supported, Headers: map[string]string{"Link": `<https://api.github.com/repos/other/app/issues?per_page=100&page=2&state=all>; rel="next"`}, Body: []byte(`[]`)}}}
	if _, err := Collect(context.Background(), src, Scope{Host: "github.com", Owner: "example", Repository: "app"}); err == nil {
		t.Fatal("out-of-scope next link accepted")
	}
	if len(src.calls) != 2 {
		t.Fatal("untrusted pagination caused another request")
	}
}

func TestMissingIssueCollectionsAreNotReportedAsEmpty(t *testing.T) {
	src := &fakeSource{pages: map[int]github.Response{1: {Status: 200, Capability: github.Supported, Body: []byte(`[{"repository_url":"https://api.github.com/repos/example/app","id":1,"number":10,"title":"First","state":"open","created_at":"2026-01-01T00:00:00Z","updated_at":"2026-01-02T00:00:00Z"}]`)}}}
	if _, err := Collect(context.Background(), src, Scope{Host: "github.com", Owner: "example", Repository: "app"}); err == nil {
		t.Fatal("missing labels and assignees treated as empty")
	}
}

func TestConflictingDuplicateIssueFailsCollection(t *testing.T) {
	src := &fakeSource{pages: map[int]github.Response{1: {Status: 200, Capability: github.Supported, Body: []byte(`[{"repository_url":"https://api.github.com/repos/example/app","id":1,"number":10,"title":"First","state":"open","labels":[],"assignees":[],"created_at":"2026-01-01T00:00:00Z","updated_at":"2026-01-02T00:00:00Z"},{"repository_url":"https://api.github.com/repos/example/app","id":1,"number":10,"title":"Changed","state":"open","labels":[],"assignees":[],"created_at":"2026-01-01T00:00:00Z","updated_at":"2026-01-02T00:00:00Z"}]`)}}}
	if _, err := Collect(context.Background(), src, Scope{Host: "github.com", Owner: "example", Repository: "app"}); err == nil {
		t.Fatal("conflicting duplicate accepted")
	}
}

func TestBodyIsRetainedOnlyWithExplicitOptIn(t *testing.T) {
	src := &fakeSource{pages: map[int]github.Response{1: {Status: 200, Capability: github.Supported, Body: []byte(`[{"repository_url":"https://api.github.com/repos/example/app","id":1,"number":10,"title":"First","state":"open","labels":[],"assignees":[],"body":"example content","created_at":"2026-01-01T00:00:00Z","updated_at":"2026-01-02T00:00:00Z"}]`)}}}
	got, err := Collect(context.Background(), src, Scope{Host: "github.com", Owner: "example", Repository: "app", IncludeBodies: true})
	if err != nil || len(got.Issues) != 1 || got.Issues[0].Body == nil || *got.Issues[0].Body != "example content" {
		t.Fatalf("explicit body opt-in failed: %v", err)
	}
}

func TestPaginationRejectsEvidenceOfMissingNextPage(t *testing.T) {
	src := &fakeSource{pages: map[int]github.Response{1: {Status: 200, Capability: github.Supported, Headers: map[string]string{"Link": `<https://api.github.com/repos/example/app/issues?per_page=100&page=3&state=all>; rel="last"`}, Body: []byte(`[]`)}}}
	if _, err := Collect(context.Background(), src, Scope{Host: "github.com", Owner: "example", Repository: "app"}); err == nil {
		t.Fatal("last-page evidence was ignored")
	}
}

func TestSourceHostMustMatchBeforeFetching(t *testing.T) {
	src := &fakeSource{host: "elsewhere.example"}
	if _, err := Collect(context.Background(), src, Scope{Host: "github.com", Owner: "example", Repository: "app"}); err == nil || len(src.calls) != 0 {
		t.Fatal("mismatched source host accepted")
	}
}
func TestInvalidSourceEntriesFailClosed(t *testing.T) {
	for _, body := range []string{
		`[{"repository_url":"https://api.github.com/repos/other/app","id":1,"number":10}]`,
		`[{"repository_url":"https://api.github.com/repos/example/app","id":1,"number":10,"pull_request":true}]`,
		`[{"repository_url":"https://api.github.com/repos/example/app","id":1,"number":10,"pull_request":null}]`,
	} {
		src := &fakeSource{pages: map[int]github.Response{1: {Status: 200, Body: []byte(body)}}}
		if _, err := Collect(context.Background(), src, Scope{Host: "github.com", Owner: "example", Repository: "app"}); err == nil {
			t.Fatal("invalid entry accepted")
		}
	}
}
func TestPaginationRejectsDifferentRepositoryID(t *testing.T) {
	src := &fakeSource{pages: map[int]github.Response{1: {Status: 200, Body: []byte(`[]`), Headers: map[string]string{"Link": `<https://api.github.com/repositories/102/issues?per_page=100&page=2&state=all>; rel="next"`}}}}
	if _, err := Collect(context.Background(), src, Scope{Host: "github.com", Owner: "example", Repository: "app"}); err == nil || len(src.calls) != 2 {
		t.Fatal("different repository pagination accepted")
	}
}
func TestPaginationRejectsDroppingCursor(t *testing.T) {
	src := &fakeSource{pages: map[int]github.Response{
		1: {Status: 200, Body: []byte(`[]`), Headers: map[string]string{"Link": `<https://api.github.com/repositories/101/issues?per_page=100&page=2&state=all&after=abc>; rel="next"`}},
		2: {Status: 200, Body: []byte(`[]`), Headers: map[string]string{"Link": `<https://api.github.com/repositories/101/issues?per_page=100&page=3&state=all>; rel="next"`}},
	}}
	if _, err := Collect(context.Background(), src, Scope{Host: "github.com", Owner: "example", Repository: "app"}); err == nil || len(src.calls) != 3 {
		t.Fatal("cursor mode silently dropped")
	}
}

func TestBodyOptInDistinguishesMissingFromNull(t *testing.T) {
	for _, tc := range []struct {
		field   string
		wantErr bool
	}{{"", true}, {`,"body":null`, false}} {
		raw := `[{"repository_url":"https://api.github.com/repos/example/app","id":1,"number":10,"title":"First","state":"open","labels":[],"assignees":[],"created_at":"2026-01-01T00:00:00Z","updated_at":"2026-01-02T00:00:00Z"` + tc.field + `}]`
		src := &fakeSource{pages: map[int]github.Response{1: {Status: 200, Body: []byte(raw)}}}
		_, err := Collect(context.Background(), src, Scope{Host: "github.com", Owner: "example", Repository: "app", IncludeBodies: true})
		if (err != nil) != tc.wantErr {
			t.Fatal("body presence was not distinguished")
		}
	}
}

func TestPartialRepositoryMetadataFailsClosed(t *testing.T) {
	src := &fakeSource{repository: &github.Response{Status: 200, Partial: true, Body: []byte(`{"id":101,"name":"app","full_name":"example/app","owner":{"login":"example"}}`)}}
	if _, err := Collect(context.Background(), src, Scope{Host: "github.com", Owner: "example", Repository: "app"}); err == nil || len(src.calls) != 1 {
		t.Fatal("partial repository metadata accepted")
	}
}
