package comments

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/agentiswho/reportgen/internal/github"
)

type fakeGraphSource struct {
	responses map[string]github.Response
	calls     []string
}

func (s *fakeGraphSource) Host() string { return "github.com" }
func (s *fakeGraphSource) CommentGraphQL(_ context.Context, r github.CommentGraphQLRequest) (github.Response, error) {
	s.calls = append(s.calls, r.After)
	return s.responses[r.After], nil
}
func graphFixture(viewer, repo, issue, nodes, info string) github.Response {
	return github.Response{Status: 200, Capability: github.Supported, Body: []byte(fmt.Sprintf(`{"viewer":{"databaseId":%s},"repository":{"databaseId":%s,"name":"app","nameWithOwner":"example/app","owner":{"login":"example"},"issue":{"databaseId":%s,"number":10,"comments":{"nodes":%s,"pageInfo":%s}}}}`, viewer, repo, issue, nodes, info))}
}
func graphComment(id, updated, body string) string {
	return fmt.Sprintf(`{"databaseId":%s,"body":%q,"createdAt":"2026-01-01T00:00:00Z","updatedAt":%q}`, id, body, updated)
}

func TestCollectVerifiedBindsEveryPageAndDoesNotDropOlderComments(t *testing.T) {
	scope := testScope()
	since, _ := time.Parse(time.RFC3339, "2026-01-02T00:00:00Z")
	scope.Since = &since
	s := &fakeGraphSource{responses: map[string]github.Response{
		"":     graphFixture("7", "5", "1", "["+graphComment("10", "2026-01-01T00:00:00Z", "older")+"]", `{"hasNextPage":true,"endCursor":"next"}`),
		"next": graphFixture("7", "5", "1", "["+graphComment("20", "2026-01-02T00:00:00Z", "overlap")+"]", `{"hasNextPage":false,"endCursor":"last"}`),
	}}
	got, err := CollectVerified(context.Background(), s, scope, nil)
	if err != nil || got.Status != "complete" || len(got.Comments) != 2 || got.Comments[0].Body() != "older" || got.Comments[1].Body() != "overlap" || len(s.calls) != 2 || s.calls[1] != "next" {
		t.Fatalf("got %#v, %v, calls %d", got, err, len(s.calls))
	}
}

func TestCollectVerifiedFullScanReplacesOldCurrentView(t *testing.T) {
	scope := testScope()
	old := sample(t, "10", "1", "2026-01-02T00:00:00Z", "old")
	s := &fakeGraphSource{responses: map[string]github.Response{"": graphFixture("7", "5", "1", "[]", `{"hasNextPage":false,"endCursor":null}`)}}
	got, err := CollectVerified(context.Background(), s, scope, []Comment{old})
	if err != nil || got.Status != "complete" || len(got.Comments) != 0 {
		t.Fatalf("got %#v, %v", got, err)
	}
}

func TestCollectVerifiedRejectsRegressedVersion(t *testing.T) {
	scope := testScope()
	previous := sample(t, "10", "1", "2026-01-03T00:00:00Z", "new")
	current := "[" + graphComment("10", "2026-01-02T00:00:00Z", "old") + "]"
	s := &fakeGraphSource{responses: map[string]github.Response{"": graphFixture("7", "5", "1", current, `{"hasNextPage":false,"endCursor":null}`)}}
	got, err := CollectVerified(context.Background(), s, scope, []Comment{previous})
	if err != ErrInvalid || got.Status != "incomplete" || len(got.Comments) != 1 || got.Comments[0].Body() != "new" {
		t.Fatalf("got %#v, %v", got, err)
	}
}

func TestCollectVerifiedRejectsIdentityAndPaginationWithoutLosingPrior(t *testing.T) {
	scope := testScope()
	old := sample(t, "10", "1", "2026-01-02T00:00:00Z", "old")
	for _, bad := range []github.Response{
		graphFixture("8", "5", "1", "[]", `{"hasNextPage":false,"endCursor":null}`),
		graphFixture("7", "6", "1", "[]", `{"hasNextPage":false,"endCursor":null}`),
		graphFixture("7", "5", "2", "[]", `{"hasNextPage":false,"endCursor":null}`),
		graphFixture("7", "5", "1", "[]", `{"hasNextPage":true,"endCursor":null}`),
		graphFixture("7", "5", "1", "null", `{"hasNextPage":false,"endCursor":null}`),
		graphFixture("7", "5", "1", "[]", `{"hasNextPage":false}`),
		{Status: 200, Partial: true, Body: []byte(`{}`)},
		{Status: 200, Capability: github.PermissionDenied, Body: graphFixture("7", "5", "1", "[]", `{"hasNextPage":false,"endCursor":null}`).Body},
	} {
		first := graphFixture("7", "5", "1", "[]", `{"hasNextPage":true,"endCursor":"next"}`)
		s := &fakeGraphSource{responses: map[string]github.Response{"": first, "next": bad}}
		got, err := CollectVerified(context.Background(), s, scope, []Comment{old})
		if err != ErrSource || got.Status != "unknown" || len(got.Comments) != 1 || got.Comments[0].Body() != "old" {
			t.Fatalf("got %#v, %v", got, err)
		}
	}
}

func TestCollectVerifiedRejectsMalformedUnicode(t *testing.T) {
	scope := testScope()
	response := graphFixture("7", "5", "1", "["+graphComment("10", "2026-01-02T00:00:00Z", "safe")+"]", `{"hasNextPage":false,"endCursor":null}`)
	response.Body = []byte(strings.Replace(string(response.Body), `"safe"`, `"\ud800"`, 1))
	s := &fakeGraphSource{responses: map[string]github.Response{"": response}}
	if _, err := CollectVerified(context.Background(), s, scope, nil); err != ErrSource {
		t.Fatalf("got %v", err)
	}
}
