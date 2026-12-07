package events

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/agentiswho/reportgen/internal/github"
)

type fakeSource struct {
	pages []github.Response
	calls []github.IssueTimelineRequest
}

func (*fakeSource) Host() string { return "github.com" }
func (f *fakeSource) IssueTimelineGraphQL(_ context.Context, req github.IssueTimelineRequest) (github.Response, error) {
	f.calls = append(f.calls, req)
	if len(f.calls) > len(f.pages) {
		return github.Response{}, fmt.Errorf("unexpected request")
	}
	return f.pages[len(f.calls)-1], nil
}
func fixture(nodes string, next bool, cursor string) github.Response {
	end := "null"
	if cursor != "" {
		end = fmt.Sprintf("%q", cursor)
	}
	body := fmt.Sprintf(`{"viewer":{"databaseId":100},"repository":{"databaseId":101,"name":"app","nameWithOwner":"example/app","owner":{"login":"example"},"issue":{"databaseId":1,"number":10,"timelineItems":{"pageInfo":{"hasNextPage":%t,"endCursor":%s},"nodes":[%s]}}}}`, next, end, nodes)
	return github.Response{Status: 200, Body: []byte(body)}
}
func scope() Scope {
	return Scope{Host: "github.com", Owner: "example", Repository: "app", RepositoryID: "101", IssueID: "1", IssueNumber: 10}
}

const closed = `{"__typename":"ClosedEvent","id":"eventA","createdAt":"2026-01-01T00:00:00Z"}`
const reopened = `{"__typename":"ReopenedEvent","id":"eventB","createdAt":"2026-01-01T00:00:00.5Z"}`
const assigned = `{"__typename":"AssignedEvent","id":"eventC","createdAt":"2026-01-02T00:00:00Z","assignee":{"__typename":"User","id":"personA","login":"person"}}`
const label = `{"__typename":"LabeledEvent","id":"eventD","createdAt":"2026-01-03T00:00:00Z","label":{"id":"labelA","name":"Ready","color":"ffffff"}}`
const milestone = `{"__typename":"DemilestonedEvent","id":"eventE","createdAt":"2026-01-04T00:00:00Z","milestoneTitle":"Release"}`

func TestCollectPagesDeduplicatesAndPreservesPrecision(t *testing.T) {
	since := time.Date(2025, 12, 1, 0, 0, 0, 0, time.UTC)
	selected := scope()
	selected.Since = &since
	f := &fakeSource{pages: []github.Response{fixture(reopened+","+closed+","+assigned, true, "cursor"), fixture(assigned+","+label+","+milestone, false, "")}}
	got, err := Collect(context.Background(), f, selected, "100")
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Events) != 5 || got.Events[0].Type != "closed" || got.Events[1].Type != "reopened" || got.Events[2].Type != "assigned" || got.Events[2].Subject.Name != "person" || got.Events[3].Subject.ID != "labelA" || got.Events[4].SubjectStatus != "name_only" || got.Coverage != "selected_types_only" {
		t.Fatal("timeline meaning, ordering or coverage lost")
	}
	for _, event := range got.Events {
		if event.Origin != "github_timeline" || event.Precision != "exact" || event.OccurredAt == "" {
			t.Fatal("timestamp precision lost")
		}
	}
	if got.Since == nil || *got.Since != "2025-12-01T00:00:00Z" || len(f.calls) != 2 || f.calls[1].After != "cursor" || f.calls[1].Since == nil {
		t.Fatal("pagination or since not retained")
	}
}
func TestCollectRejectsIncompleteOrMismatchedPages(t *testing.T) {
	for _, tc := range []struct {
		name          string
		first, second github.Response
		code          string
	}{
		{"principal", fixture(closed, true, "cursor"), replace(fixture(reopened, false, ""), `"databaseId":100`, `"databaseId":200`), "SOURCE_PRINCIPAL_MISMATCH"},
		{"repository", fixture(closed, true, "cursor"), replace(fixture(reopened, false, ""), `"databaseId":101`, `"databaseId":102`), "SOURCE_SCOPE_MISMATCH"},
		{"issue", fixture(closed, true, "cursor"), replace(fixture(reopened, false, ""), `"databaseId":1,"number":10`, `"databaseId":2,"number":10`), "SOURCE_SCOPE_MISMATCH"},
		{"cursor-loop", fixture(closed, true, "cursor"), fixture(reopened, true, "cursor"), "SOURCE_INCOMPLETE"},
		{"empty-continuation", fixture(closed, true, "cursor"), fixture("", true, "other"), "SOURCE_INCOMPLETE"},
		{"conflict", fixture(closed, true, "cursor"), fixture(strings.Replace(closed, "ClosedEvent", "ReopenedEvent", 1), false, ""), "SOURCE_INCONSISTENT"},
		{"partial", fixture(closed, true, "cursor"), github.Response{Status: 200, Partial: true}, "SOURCE_INCOMPLETE"},
		{"unknown-type", fixture(closed, true, "cursor"), fixture(`{"__typename":"FutureEvent"}`, false, ""), "SOURCE_UNSUPPORTED"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeSource{pages: []github.Response{tc.first, tc.second}}
			got, err := Collect(context.Background(), f, scope(), "100")
			problem, ok := err.(*Error)
			if !ok || problem.Code != tc.code || len(got.Events) != 0 {
				t.Fatal("incomplete source accepted", err)
			}
		})
	}
}
func replace(r github.Response, from, to string) github.Response {
	r.Body = []byte(strings.Replace(string(r.Body), from, to, 1))
	return r
}
func TestTimelineUnavailableSubjectAndInvalidData(t *testing.T) {
	missing := `{"__typename":"UnassignedEvent","id":"eventA","createdAt":"2026-01-01T00:00:00Z","assignee":null}`
	future := `{"__typename":"AssignedEvent","id":"eventB","createdAt":"2026-01-01T00:00:00Z","assignee":{"__typename":"FutureAssignee"}}`
	got, err := Collect(context.Background(), &fakeSource{pages: []github.Response{fixture(missing+","+future, false, "")}}, scope(), "100")
	if err != nil || got.Events[0].SubjectStatus != "unavailable" || got.Events[1].SubjectStatus != "unsupported" {
		t.Fatal("missing or unsupported identity concealed", err)
	}
	for _, node := range []string{`{"__typename":"ClosedEvent","id":"eventA"}`, `{"__typename":"ClosedEvent","id":"eventA","createdAt":"bad"}`, `{"__typename":"LabeledEvent","id":"eventA","createdAt":"2026-01-01T00:00:00Z","label":null}`} {
		if got, err = Collect(context.Background(), &fakeSource{pages: []github.Response{fixture(node, false, "")}}, scope(), "100"); err == nil || len(got.Events) != 0 {
			t.Fatal("invalid event accepted")
		}
	}
}

func TestAllEventTypesAndEqualTimestampAcrossOverlappingPages(t *testing.T) {
	stamp := "2026-02-01T10:00:00Z"
	nodes := []string{
		fmt.Sprintf(`{"__typename":"ClosedEvent","id":"eventA","createdAt":%q}`, stamp),
		fmt.Sprintf(`{"__typename":"ReopenedEvent","id":"eventB","createdAt":%q}`, stamp),
		fmt.Sprintf(`{"__typename":"AssignedEvent","id":"eventC","createdAt":%q,"assignee":{"__typename":"Bot","id":"personB","login":"bot"}}`, stamp),
		fmt.Sprintf(`{"__typename":"UnassignedEvent","id":"eventD","createdAt":%q,"assignee":{"__typename":"Mannequin","id":"personC","login":"person"}}`, stamp),
		fmt.Sprintf(`{"__typename":"LabeledEvent","id":"eventE","createdAt":%q,"label":{"id":"labelA","name":"Ready","color":"ffffff"}}`, stamp),
		fmt.Sprintf(`{"__typename":"UnlabeledEvent","id":"eventF","createdAt":%q,"label":{"id":"labelA","name":"Ready","color":"ffffff"}}`, stamp),
		fmt.Sprintf(`{"__typename":"MilestonedEvent","id":"eventG","createdAt":%q,"milestoneTitle":"Release"}`, stamp),
		fmt.Sprintf(`{"__typename":"DemilestonedEvent","id":"eventH","createdAt":%q,"milestoneTitle":"Release"}`, stamp),
	}
	first := strings.Join([]string{nodes[7], nodes[5], nodes[3], nodes[1]}, ",")
	second := strings.Join([]string{nodes[6], nodes[5], nodes[4], nodes[2], nodes[0]}, ",")
	f := &fakeSource{pages: []github.Response{fixture(first, true, "cursor"), fixture(second, false, "")}}
	got, err := Collect(context.Background(), f, scope(), "100")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"closed", "reopened", "assigned", "unassigned", "labeled", "unlabeled", "milestoned", "demilestoned"}
	if len(got.Events) != len(want) {
		t.Fatal("wrong event count")
	}
	for i, typ := range want {
		if got.Events[i].Type != typ {
			t.Fatal("same-time order or event type wrong")
		}
	}
	if got.Events[3].Subject == nil || got.Events[3].Subject.ID != "personC" || got.Events[6].SubjectStatus != "name_only" || got.Events[5].Subject.ID != "labelA" {
		t.Fatal("event subject lost")
	}
}

func TestTimelineRejectsInvalidUnicodeWithoutReplacingIt(t *testing.T) {
	for _, node := range []string{
		strings.Replace(assigned, `"login":"person"`, `"login":"`+string([]byte{0xff})+`"`, 1),
		strings.Replace(label, "Ready", `\uD800`, 1),
		strings.Replace(label, "Ready", `\uDC00`, 1),
	} {
		got, err := Collect(context.Background(), &fakeSource{pages: []github.Response{fixture(node, false, "")}}, scope(), "100")
		problem, ok := err.(*Error)
		if !ok || problem.Code != "SOURCE_INVALID" || len(got.Events) != 0 {
			t.Fatal("malformed unicode accepted", err)
		}
	}
	node := strings.Replace(label, "Ready", `\uD83D\uDE00`, 1)
	got, err := Collect(context.Background(), &fakeSource{pages: []github.Response{fixture(node, false, "")}}, scope(), "100")
	if err != nil || got.Events[0].Subject.Name != "😀" {
		t.Fatal("valid unicode rejected", err)
	}
}
