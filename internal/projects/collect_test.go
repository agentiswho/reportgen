package projects

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/agentiswho/reportgen/internal/github"
)

type fakeSource struct {
	pages []github.Response
	calls []github.ProjectSchemaRequest
	host  string
}

func (f *fakeSource) Host() string {
	if f.host != "" {
		return f.host
	}
	return "github.com"
}
func (f *fakeSource) ProjectSchemaGraphQL(_ context.Context, r github.ProjectSchemaRequest) (github.Response, error) {
	f.calls = append(f.calls, r)
	if len(f.calls) > len(f.pages) {
		return github.Response{}, fmt.Errorf("unexpected call")
	}
	return f.pages[len(f.calls)-1], nil
}
func page(ownerType, owner, viewer, id, nodes string, next bool, cursor string) github.Response {
	end := "null"
	if cursor != "" {
		end = fmt.Sprintf("%q", cursor)
	}
	root, typ := "user", "User"
	if ownerType == "organization" {
		root, typ = "organization", "Organization"
	}
	body := fmt.Sprintf(`{"viewer":{"databaseId":%s},%q:{"projectV2":{"id":%q,"number":7,"title":"Roadmap","shortDescription":null,"url":"https://github.com/%s/example/projects/7","closed":false,"createdAt":"2026-01-01T00:00:00Z","updatedAt":"2026-01-02T00:00:00Z","owner":{"__typename":%q,"login":%q},"fields":{"nodes":%s,"pageInfo":{"hasNextPage":%t,"endCursor":%s}}}}}`, viewer, root, id, map[string]string{"user": "users", "organization": "orgs"}[ownerType], typ, owner, nodes, next, end)
	return github.Response{Status: 200, Body: []byte(body)}
}

const selectField = `{"__typename":"ProjectV2SingleSelectField","id":"fieldA","name":"Stage","dataType":"SINGLE_SELECT","createdAt":"2026-01-01T00:00:00Z","updatedAt":"2026-01-02T00:00:00Z","options":[{"id":"optionA","name":"Ready","color":"BLUE","description":""},{"id":"optionB","name":"Done","color":"GREEN","description":""}]}`
const iterationField = `{"__typename":"ProjectV2IterationField","id":"fieldB","name":"Cycle","dataType":"ITERATION","createdAt":"2026-01-01T00:00:00Z","updatedAt":"2026-01-02T00:00:00Z","configuration":{"duration":14,"startDay":1,"iterations":[{"id":"iterA","title":"Current","startDate":"2026-01-01","duration":14}],"completedIterations":[{"id":"iterB","title":"Previous","startDate":"2025-12-18","duration":14}]}}`
const multiField = `{"__typename":"ProjectV2MultiSelectField","id":"fieldC","name":"Tags","dataType":"MULTI_SELECT","createdAt":"2026-01-01T00:00:00Z","updatedAt":"2026-01-02T00:00:00Z","multiSelectOptions":[{"id":"optionZ","name":"Later","color":"BLUE","description":""},{"id":"optionA","name":"Now","color":"GREEN","description":"Synthetic"}]}`

func TestCollectMultiSelectAndNormalize(t *testing.T) {
	scope := Scope{Host: "github.com", Owner: "example", OwnerType: "user", Number: 7}
	f := &fakeSource{pages: []github.Response{page("user", "example", "100", "projectA", "["+multiField+"]", false, "")}}
	got, err := Collect(context.Background(), f, scope, "100")
	if err != nil || got.Status != "complete" || len(got.Fields) != 1 || got.Fields[0].Type != "ProjectV2MultiSelectField" || len(got.Fields[0].Options) != 2 || got.Fields[0].Options[0].ID != "optionA" {
		t.Fatalf("multi-select lost: %#v %v", got, err)
	}
	normalized, err := Normalize(got, scope)
	if err != nil || len(normalized.Fields) != 1 || len(normalized.Fields[0].Options) != 2 || normalized.Fields[0].Options[1].ID != "optionZ" {
		t.Fatalf("multi-select normalization: %v", err)
	}
	got.Fields[0].Options[0].Name = "changed"
	if normalized.Fields[0].Options[0].Name != "Now" {
		t.Fatal("normalization did not detach options")
	}
	for _, node := range []string{
		strings.Replace(multiField, `"MULTI_SELECT"`, `"SINGLE_SELECT"`, 1),
		strings.Replace(multiField, `"multiSelectOptions":[`, `"missing":[`, 1),
		strings.Replace(multiField, `"id":"optionZ"`, `"id":"optionA"`, 1),
		strings.Replace(multiField, `"description":"Synthetic"`, `"description":null`, 1),
	} {
		f := &fakeSource{pages: []github.Response{page("user", "example", "100", "projectA", "["+node+"]", false, "")}}
		if _, err := Collect(context.Background(), f, scope, "100"); err == nil {
			t.Fatal("invalid multi-select accepted")
		}
	}
}

func TestLegacyMultiSelectRemainsPartial(t *testing.T) {
	legacy := strings.Replace(multiField, `,"multiSelectOptions":[{"id":"optionZ","name":"Later","color":"BLUE","description":""},{"id":"optionA","name":"Now","color":"GREEN","description":"Synthetic"}]`, "", 1)
	response := page("user", "example", "100", "projectA", "["+legacy+"]", false, "")
	response.Body = []byte(strings.ReplaceAll(string(response.Body), "github.com", "github.example"))
	scope := Scope{Host: "github.example", Owner: "example", OwnerType: "user", Number: 7}
	f := &fakeSource{host: "github.example", pages: []github.Response{response}}
	got, err := Collect(context.Background(), f, scope, "100")
	if err != nil || got.Status != "partial" || len(got.UnsupportedFieldTypes) != 1 || len(got.UnsupportedFields) != 1 {
		t.Fatalf("legacy host data lost: %#v %v", got, err)
	}
	if _, err := Normalize(got, scope); err != nil {
		t.Fatalf("legacy snapshot rejected: %v", err)
	}
	got.UnsupportedFields = nil // Older retained snapshots contain only type names.
	if _, err := Normalize(got, scope); err != nil {
		t.Fatalf("older snapshot rejected: %v", err)
	}
	unrequested := page("user", "example", "100", "projectA", "["+multiField+"]", false, "")
	unrequested.Body = []byte(strings.ReplaceAll(string(unrequested.Body), "github.com", "github.example"))
	f = &fakeSource{host: "github.example", pages: []github.Response{unrequested}}
	if _, err := Collect(context.Background(), f, scope, "100"); err == nil {
		t.Fatal("unrequested enterprise capability accepted")
	}
}

func TestCollectProjectFieldsPaginationAndIterations(t *testing.T) {
	f := &fakeSource{pages: []github.Response{page("user", "example", "100", "projectA", "["+selectField+"]", true, "next"), page("user", "example", "100", "projectA", "["+iterationField+"]", false, "")}}
	got, err := Collect(context.Background(), f, Scope{Host: "github.com", Owner: "example", OwnerType: "user", Number: 7}, "100")
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != "complete" || got.Description != nil || len(got.Fields) != 2 || len(got.Fields[0].Options) != 2 || len(got.Fields[1].Configuration.Iterations) != 2 || got.Fields[1].Configuration.Iterations[0].EndExclusive != "2026-01-15" || f.calls[1].After != "next" {
		t.Fatal("schema or pagination lost")
	}
}
func TestCollectionRejectsPartialOrChangedIdentity(t *testing.T) {
	first := page("organization", "example", "100", "projectA", "["+selectField+"]", true, "next")
	for _, next := range []github.Response{page("organization", "example", "101", "projectA", "[]", false, ""), page("organization", "example", "100", "projectB", "[]", false, ""), page("organization", "other", "100", "projectA", "[]", false, ""), {Status: 200, Partial: true}, {Status: 200, GraphQLErrors: []github.GraphQLError{{Type: "FORBIDDEN"}}}} {
		f := &fakeSource{pages: []github.Response{first, next}}
		if _, err := Collect(context.Background(), f, Scope{Host: "github.com", Owner: "example", OwnerType: "organization", Number: 7}, "100"); err == nil {
			t.Fatal("incomplete or changed source accepted")
		}
	}
	missing := first
	missing.Body = []byte(strings.Replace(string(first.Body), `,"endCursor":"next"`, "", 1))
	f := &fakeSource{pages: []github.Response{missing}}
	if _, err := Collect(context.Background(), f, Scope{Host: "github.com", Owner: "example", OwnerType: "organization", Number: 7}, "100"); err == nil {
		t.Fatal("missing page cursor accepted")
	}
}
func TestUnknownFieldTypeIsExplicitlyPartial(t *testing.T) {
	f := &fakeSource{pages: []github.Response{page("user", "example", "100", "projectA", `[{"__typename":"ProjectV2FutureField"}]`, false, "")}}
	got, err := Collect(context.Background(), f, Scope{Host: "github.com", Owner: "example", OwnerType: "user", Number: 7}, "100")
	if err != nil || got.Status != "partial" || len(got.UnsupportedFieldTypes) != 1 || got.UnsupportedFieldTypes[0] != "ProjectV2FutureField" {
		t.Fatal("unsupported field type hidden")
	}
}

func TestUnknownScalarFieldDataTypeRetainsEvidenceAsPartial(t *testing.T) {
	const unknown = `{"__typename":"ProjectV2Field","id":"fieldFuture","name":"New kind","dataType":"FUTURE_KIND","createdAt":"2026-01-01T00:00:00Z","updatedAt":"2026-01-02T00:00:00Z"}`
	scope := Scope{Host: "github.com", Owner: "example", OwnerType: "user", Number: 7}
	f := &fakeSource{pages: []github.Response{page("user", "example", "100", "projectA", "["+unknown+"]", false, "")}}
	got, err := Collect(context.Background(), f, scope, "100")
	if err != nil || got.Status != "partial" || len(got.Fields) != 0 || len(got.UnsupportedFieldTypes) != 1 || got.UnsupportedFieldTypes[0] != "ProjectV2Field" || len(got.UnsupportedFields) != 1 || got.UnsupportedFields[0].ID != "fieldFuture" || got.UnsupportedFields[0].DataType != "FUTURE_KIND" {
		t.Fatal("unknown data type was not retained as partial", err)
	}
	normalized, err := Normalize(got, scope)
	if err != nil || normalized.UnsupportedFields[0].Name != "New kind" {
		t.Fatal("unsupported field was not retained by normalization", err)
	}
	invalid := normalized
	invalid.UnsupportedFields = append([]Field(nil), normalized.UnsupportedFields...)
	invalid.UnsupportedFields[0].DataType = "TEXT"
	if _, err = Normalize(invalid, scope); err == nil {
		t.Fatal("supported field falsely marked unsupported")
	}
	invalid = normalized
	invalid.UnsupportedFields = nil
	if _, err = Normalize(invalid, scope); err == nil {
		t.Fatal("known field type without evidence accepted")
	}
	contradictory := strings.Replace(unknown, `"FUTURE_KIND"`, `"SINGLE_SELECT"`, 1)
	f = &fakeSource{pages: []github.Response{page("user", "example", "100", "projectA", "["+contradictory+"]", false, "")}}
	if _, err = Collect(context.Background(), f, scope, "100"); err == nil {
		t.Fatal("contradictory field type accepted")
	}
	for _, name := range []string{"true", "false", "null", "__reserved", "9INVALID", "bad name"} {
		bad := strings.Replace(unknown, `"FUTURE_KIND"`, `"`+name+`"`, 1)
		f = &fakeSource{pages: []github.Response{page("user", "example", "100", "projectA", "["+bad+"]", false, "")}}
		if _, err = Collect(context.Background(), f, scope, "100"); err == nil {
			t.Fatal("invalid GraphQL enum accepted by collector", name)
		}
		invalid = normalized
		invalid.UnsupportedFields = append([]Field(nil), normalized.UnsupportedFields...)
		invalid.UnsupportedFields[0].DataType = name
		if _, err = Normalize(invalid, scope); err == nil {
			t.Fatal("invalid GraphQL enum accepted by normalizer", name)
		}
	}
}

func TestUnknownFieldCommonIdentitySurvivesNormalization(t *testing.T) {
	const unknown = `{"__typename":"ProjectV2FutureField","id":"unknownA","name":"Tags","dataType":"FUTURE","createdAt":"2026-01-01T00:00:00Z","updatedAt":"2026-01-02T00:00:00Z"}`
	scope := Scope{Host: "github.com", Owner: "example", OwnerType: "user", Number: 7}
	f := &fakeSource{pages: []github.Response{page("user", "example", "100", "projectA", "["+unknown+"]", false, "")}}
	got, err := Collect(context.Background(), f, scope, "100")
	if err != nil || got.Status != "partial" || len(got.UnsupportedFields) != 1 || got.UnsupportedFields[0].ID != "unknownA" || got.UnsupportedFields[0].Name != "Tags" || got.UnsupportedFields[0].DataType != "FUTURE" {
		t.Fatalf("common fields lost: %#v, %v", got.UnsupportedFields, err)
	}
	normalized, err := Normalize(got, scope)
	if err != nil || len(normalized.UnsupportedFields) != 1 || normalized.UnsupportedFields[0].ID != "unknownA" {
		t.Fatalf("normalization lost common fields: %v", err)
	}
	got.UnsupportedFields[0].Name = "modified"
	if normalized.UnsupportedFields[0].Name != "Tags" {
		t.Fatal("normalization did not detach fields")
	}
	invalid := normalized
	invalid.UnsupportedFields = append([]Field(nil), normalized.UnsupportedFields...)
	invalid.UnsupportedFields[0].Type = "DifferentType"
	if _, err = Normalize(invalid, scope); err == nil {
		t.Fatal("unreported unsupported type accepted")
	}
	invalid = normalized
	invalid.UnsupportedFields = append(append([]Field(nil), normalized.UnsupportedFields...), normalized.UnsupportedFields[0])
	invalid.UnsupportedFieldTypes = append(append([]string(nil), normalized.UnsupportedFieldTypes...), normalized.UnsupportedFieldTypes[0])
	if _, err = Normalize(invalid, scope); err == nil {
		t.Fatal("duplicate normalized identity accepted")
	}
	duplicate := &fakeSource{pages: []github.Response{page("user", "example", "100", "projectA", "["+unknown+","+unknown+"]", false, "")}}
	if _, err = Collect(context.Background(), duplicate, scope, "100"); err == nil {
		t.Fatal("duplicate unsupported identity accepted")
	}
	malformed := strings.Replace(unknown, `"id":"unknownA",`, "", 1)
	f = &fakeSource{pages: []github.Response{page("user", "example", "100", "projectA", "["+malformed+"]", false, "")}}
	if _, err = Collect(context.Background(), f, scope, "100"); err == nil {
		t.Fatal("incomplete common fields accepted")
	}
}

func TestProjectURLAndOptionNullFailClosed(t *testing.T) {
	good := page("user", "example", "100", "projectA", "["+selectField+"]", false, "")
	badURL := good
	badURL.Body = []byte(strings.Replace(string(good.Body), "/users/example/projects/7", "/users/other/projects/7", 1))
	badNull := good
	badNull.Body = []byte(strings.Replace(string(good.Body), `"description":""`, `"description":null`, 1))
	for _, response := range []github.Response{badURL, badNull} {
		f := &fakeSource{pages: []github.Response{response}}
		if _, err := Collect(context.Background(), f, Scope{Host: "github.com", Owner: "example", OwnerType: "user", Number: 7}, "100"); err == nil {
			t.Fatal("invalid value accepted")
		}
	}
}
func TestUnsupportedFieldsRespectTotalLimit(t *testing.T) {
	f := &fakeSource{}
	nodes := `[` + strings.TrimSuffix(strings.Repeat(`{"__typename":"UnknownType"},`, 100), ",") + `]`
	for i := 0; i < 101; i++ {
		f.pages = append(f.pages, page("user", "example", "100", "projectA", nodes, i < 100, fmt.Sprintf("cursor%d", i)))
	}
	if _, err := Collect(context.Background(), f, Scope{Host: "github.com", Owner: "example", OwnerType: "user", Number: 7}, "100"); err == nil {
		t.Fatal("unknown fields exceeded bound")
	}
}

func TestContradictoryFieldTypeIsRejected(t *testing.T) {
	for _, field := range []string{strings.Replace(selectField, `"dataType":"SINGLE_SELECT"`, `"dataType":"ITERATION"`, 1), strings.Replace(iterationField, `"dataType":"ITERATION"`, `"dataType":"SINGLE_SELECT"`, 1)} {
		f := &fakeSource{pages: []github.Response{page("user", "example", "100", "projectA", "["+field+"]", false, "")}}
		if _, err := Collect(context.Background(), f, Scope{Host: "github.com", Owner: "example", OwnerType: "user", Number: 7}, "100"); err == nil {
			t.Fatal("contradictory field type accepted")
		}
	}
}

func TestCollectRejectsIterationEndOutsideSupportedCalendar(t *testing.T) {
	node := strings.Replace(iterationField, `"startDate":"2026-01-01","duration":14`, `"startDate":"9999-12-31","duration":1`, 1)
	f := &fakeSource{pages: []github.Response{page("user", "example", "100", "projectA", "["+node+"]", false, "")}}
	if _, err := Collect(context.Background(), f, Scope{Host: "github.com", Owner: "example", OwnerType: "user", Number: 7}, "100"); err == nil {
		t.Fatal("out-of-range end accepted")
	}
}

func TestCollectRejectsInvalidUnicodeWithoutReplacingIt(t *testing.T) {
	scope := Scope{Host: "github.com", Owner: "example", OwnerType: "user", Number: 7}
	for _, node := range []string{
		strings.Replace(selectField, `"name":"Stage"`, `"name":"`+string([]byte{0xff})+`"`, 1),
		strings.Replace(selectField, "Stage", `\uD800`, 1),
		strings.Replace(selectField, "Ready", `\uDC00`, 1),
	} {
		got, err := Collect(context.Background(), &fakeSource{pages: []github.Response{page("user", "example", "100", "projectA", "["+node+"]", false, "")}}, scope, "100")
		if err == nil || got.Status != "" {
			t.Fatal("malformed unicode accepted")
		}
	}
	node := strings.Replace(selectField, "Stage", `\uD83D\uDE00`, 1)
	got, err := Collect(context.Background(), &fakeSource{pages: []github.Response{page("user", "example", "100", "projectA", "["+node+"]", false, "")}}, scope, "100")
	if err != nil || got.Fields[0].Name != "😀" {
		t.Fatal("valid unicode rejected", err)
	}
}

func TestCollectionReportsNonAtomicObservation(t *testing.T) {
	f := &fakeSource{pages: []github.Response{page("user", "example", "100", "projectA", "[]", false, "")}}
	got, err := Collect(context.Background(), f, Scope{Host: "github.com", Owner: "example", OwnerType: "user", Number: 7}, "100")
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(got)
	if err != nil || !bytes.Contains(encoded, []byte(`"observation_consistency":"non_atomic"`)) {
		t.Fatal("collection did not disclose non-atomic observation")
	}
}
