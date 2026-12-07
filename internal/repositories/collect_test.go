package repositories

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/agentiswho/reportgen/internal/github"
)

type fakeDiscovery struct {
	graph      []string
	rest       []github.Response
	details    map[string]string
	graphCalls []github.RepositoryGraphQLRequest
	restCalls  []github.Request
}

func (f *fakeDiscovery) Host() string { return "github.com" }
func (f *fakeDiscovery) RepositoryGraphQL(_ context.Context, req github.RepositoryGraphQLRequest) (github.Response, error) {
	f.graphCalls = append(f.graphCalls, req)
	if req.Repository != "" {
		body, ok := f.details[req.Repository]
		if !ok {
			return github.Response{}, fmt.Errorf("unexpected detail")
		}
		return github.Response{Status: 200, Body: []byte(body)}, nil
	}
	n := 0
	for _, call := range f.graphCalls {
		if call.Repository == "" {
			n++
		}
	}
	if n > len(f.graph) {
		return github.Response{}, fmt.Errorf("unexpected graph page")
	}
	return github.Response{Status: 200, Body: []byte(f.graph[n-1])}, nil
}
func (f *fakeDiscovery) Fetch(_ context.Context, req github.Request) (github.Response, error) {
	f.restCalls = append(f.restCalls, req)
	if req.Page < 1 || req.Page > len(f.rest) {
		return github.Response{}, fmt.Errorf("unexpected REST page")
	}
	return f.rest[req.Page-1], nil
}
func fixtureGraphList(nodes, page, viewer string) string {
	return `{"viewer":{"databaseId":` + viewer + `},"owner":{"__typename":"Organization","databaseId":101,"login":"example","repositories":{"nodes":` + nodes + `,"pageInfo":` + page + `}}}`
}
func fixtureGraphDetail(id, name, viewer string) string {
	return `{"viewer":{"databaseId":` + viewer + `},"repository":{"databaseId":` + id + `,"name":"` + name + `","nameWithOwner":"example/` + name + `","visibility":"PUBLIC","isArchived":false,"url":"https://github.com/example/` + name + `","owner":{"__typename":"Organization","databaseId":101,"login":"example"}}}`
}
func TestCollectRepositoriesAcrossPagesAndExclude(t *testing.T) {
	src := &fakeDiscovery{
		graph:   []string{fixtureGraphList(`[{"databaseId":201,"name":"app-one"},{"databaseId":202,"name":"other"}]`, `{"hasNextPage":true,"endCursor":"next"}`, "100"), fixtureGraphList(`[{"databaseId":203,"name":"app-two"}]`, `{"hasNextPage":false,"endCursor":null}`, "100")},
		rest:    []github.Response{{Status: 200, Body: []byte(`[{"id":201,"name":"app-one","full_name":"example/app-one","private":false,"owner":{"id":101,"login":"example"}},{"id":202,"name":"other","full_name":"example/other","private":false,"owner":{"id":101,"login":"example"}}]`), Headers: map[string]string{"Link": `<https://api.github.com/organizations/101/repos?type=public&sort=full_name&direction=asc&per_page=100&page=2>; rel="next"`}}, {Status: 200, Body: []byte(`[{"id":203,"name":"app-two","full_name":"example/app-two","private":false,"owner":{"id":101,"login":"example"}}]`)}},
		details: map[string]string{"app-one": fixtureGraphDetail("201", "app-one", "100"), "app-two": fixtureGraphDetail("203", "app-two", "100")},
	}
	got, err := Collect(context.Background(), src, Scope{Host: "github.com", Owner: "example", OwnerType: "organization", Include: []string{"app-*"}}, "100")
	if err != nil || len(got.Repositories) != 2 || got.OwnerID != "101" || len(src.restCalls) != 0 || len(src.graphCalls) != 4 {
		t.Fatalf("discovery failed: %v", err)
	}
	for _, call := range src.graphCalls {
		if call.Repository == "other" {
			t.Fatal("excluded repository details fetched")
		}
	}
}
func TestCollectRepositoriesRejectsAccountChangeAndPartialPages(t *testing.T) {
	scope := Scope{Host: "github.com", Owner: "example", OwnerType: "organization", Include: []string{"*"}}
	for _, src := range []*fakeDiscovery{
		{graph: []string{fixtureGraphList(`[]`, `{"hasNextPage":false,"endCursor":null}`, "101")}},
		{graph: []string{fixtureGraphList(`[]`, `{"hasNextPage":true,"endCursor":"next"}`, "100")}},
		{graph: []string{fixtureGraphList(`[]`, `{"hasNextPage":false,"endCursor":null}`, "100")}, rest: []github.Response{{Status: 200, Partial: true, Body: []byte(`[]`)}}},
	} {
		if _, err := Collect(context.Background(), src, scope, "100"); err == nil {
			t.Fatal("incomplete or unauthorized discovery accepted")
		}
	}
}

func TestUnfilteredDiscoveryVerifiesCompleteRESTPages(t *testing.T) {
	src := &fakeDiscovery{
		graph:   []string{fixtureGraphList(`[{"databaseId":201,"name":"app-one"},{"databaseId":203,"name":"app-two"}]`, `{"hasNextPage":false,"endCursor":null}`, "100")},
		rest:    []github.Response{{Status: 200, Body: []byte(`[{"id":201,"name":"app-one","full_name":"example/app-one","private":false,"owner":{"id":101,"login":"example"}}]`), Headers: map[string]string{"Link": `<https://api.github.com/organizations/101/repos?type=public&sort=full_name&direction=asc&per_page=100&page=2>; rel="next"`}}, {Status: 200, Body: []byte(`[{"id":203,"name":"app-two","full_name":"example/app-two","private":false,"owner":{"id":101,"login":"example"}}]`)}},
		details: map[string]string{"app-one": fixtureGraphDetail("201", "app-one", "100"), "app-two": fixtureGraphDetail("203", "app-two", "100")},
	}
	scope := Scope{Host: "github.com", Owner: "example", OwnerType: "organization", Include: []string{"*"}}
	result, err := Collect(context.Background(), src, scope, "100")
	if err != nil || len(result.Repositories) != 2 || len(src.restCalls) != 2 {
		t.Fatalf("complete REST pagination failed: %v", err)
	}
	src.rest = []github.Response{{Status: 200, Body: []byte(`[]`)}}
	src.graphCalls = nil
	src.restCalls = nil
	if _, err := Collect(context.Background(), src, scope, "100"); err == nil {
		t.Fatal("incomplete REST list was accepted")
	}
}
func TestDiscoveryRejectsOwnerTypeAndMissingEndCursor(t *testing.T) {
	scope := Scope{Host: "github.com", Owner: "example", OwnerType: "organization", Include: []string{"app*"}}
	base := fixtureGraphList(`[]`, `{"hasNextPage":false,"endCursor":null}`, "100")
	for _, broken := range []string{strings.Replace(base, `"__typename":"Organization"`, `"__typename":"User"`, 1), strings.Replace(base, `,"endCursor":null`, "", 1)} {
		src := &fakeDiscovery{graph: []string{broken}}
		if _, err := Collect(context.Background(), src, scope, "100"); err == nil {
			t.Fatal("wrong owner type or incomplete page accepted")
		}
	}
}

func TestUserDiscoveryAndUnsafeRESTLink(t *testing.T) {
	scope := Scope{Host: "github.com", Owner: "example", OwnerType: "user", Include: []string{"*"}}
	graph := strings.Replace(fixtureGraphList(`[{"databaseId":201,"name":"app-one"}]`, `{"hasNextPage":false,"endCursor":null}`, "100"), `"__typename":"Organization"`, `"__typename":"User"`, 1)
	detail := strings.Replace(fixtureGraphDetail("201", "app-one", "100"), `"__typename":"Organization"`, `"__typename":"User"`, 1)
	record := `[{"id":201,"name":"app-one","full_name":"example/app-one","private":false,"owner":{"id":101,"login":"example"}}]`
	src := &fakeDiscovery{graph: []string{graph}, rest: []github.Response{{Status: 200, Body: []byte(record)}}, details: map[string]string{"app-one": detail}}
	result, err := Collect(context.Background(), src, scope, "100")
	if err != nil || len(result.Repositories) != 1 || result.OwnerType != "user" {
		t.Fatal("user discovery failed")
	}
	src.graphCalls = nil
	src.restCalls = nil
	src.rest[0].Headers = map[string]string{"Link": `<https://elsewhere.example/user/101/repos?type=owner&sort=full_name&direction=asc&per_page=100&page=2>; rel="next"`}
	if _, err := Collect(context.Background(), src, scope, "100"); err == nil {
		t.Fatal("unsafe REST next-page host accepted")
	}
}

func TestUnfilteredDiscoveryRejectsConflictingVisibility(t *testing.T) {
	scope := Scope{Host: "github.com", Owner: "example", OwnerType: "organization", Include: []string{"*"}}
	graph := fixtureGraphList(`[{"databaseId":201,"name":"app-one"}]`, `{"hasNextPage":false,"endCursor":null}`, "100")
	detail := strings.Replace(fixtureGraphDetail("201", "app-one", "100"), `"visibility":"PUBLIC"`, `"visibility":"PRIVATE"`, 1)
	record := `[{"id":201,"name":"app-one","full_name":"example/app-one","private":false,"owner":{"id":101,"login":"example"}}]`
	src := &fakeDiscovery{graph: []string{graph}, rest: []github.Response{{Status: 200, Body: []byte(record)}}, details: map[string]string{"app-one": detail}}
	if _, err := Collect(context.Background(), src, scope, "100"); err == nil {
		t.Fatal("conflicting visibility accepted")
	}
}
