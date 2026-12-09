package github

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

const conditionalWorkspace = "0123456789abcdef0123456789abcdef"

func conditionalFixtureClient(t *testing.T) (*Client, Request) {
	t.Helper()
	c, err := New(Config{Host: "github.com", Owner: "example", Include: []string{"app"}})
	if err != nil {
		t.Fatal(err)
	}
	return c, Request{Resource: Repository, Owner: "example", Repository: "app"}
}

func verifyConditionalFixture(response Response) error {
	var data struct {
		ID int `json:"id"`
	}
	if json.Unmarshal(response.Body, &data) != nil || data.ID != 101 {
		return errors.New("synthetic invalid source")
	}
	return nil
}

func TestConditionalReadRefetchesMissingCacheAndReusesVerified304(t *testing.T) {
	c, req := conditionalFixtureClient(t)
	req.ETag = `"old"`
	var requests []Request
	fetch := func(_ context.Context, request Request) (Response, error) {
		requests = append(requests, request)
		if len(requests) == 1 {
			return Response{Status: 304, ExitCode: 1}, nil
		}
		return Response{Status: 200, Headers: map[string]string{"ETag": `"new"`, "Link": `<https://example.invalid>; rel="next"`}, Body: []byte(`{"id":101}`)}, nil
	}
	result, err := c.conditionalRead(context.Background(), conditionalWorkspace, "100", "101", req, nil, verifyConditionalFixture, fetch)
	if err != nil || result.NotModified || !result.Refetched || result.OriginalStatus != 200 || result.Candidate == nil || len(requests) != 2 || requests[0].ETag != `"old"` || requests[1].ETag != "" || requests[1].ModifiedSince != "" {
		t.Fatal("missing cache did not trigger an unconditional refetch", err)
	}
	// Mutating the response returned to a caller cannot change retained input.
	result.Response.Body[0] = 'x'
	cached := result.Candidate
	req.ETag = ""
	requests = nil
	reset := time.Date(2026, 1, 4, 0, 0, 0, 0, time.UTC)
	revalidated, err := c.conditionalRead(context.Background(), conditionalWorkspace, "100", "101", req, cached, verifyConditionalFixture, func(_ context.Context, request Request) (Response, error) {
		requests = append(requests, request)
		return Response{Status: 304, ExitCode: 1, Headers: map[string]string{"ETag": `"new"`, "X-RateLimit-Remaining": "7"}, RateLimitReset: &reset, RetryAfter: 5 * time.Second}, nil
	})
	if err != nil || !revalidated.NotModified || revalidated.OriginalStatus != 304 || revalidated.Refetched || revalidated.Response.ExitCode != 1 || revalidated.Response.Headers["X-RateLimit-Remaining"] != "7" || revalidated.Response.Headers["Link"] != "" || revalidated.Response.RateLimitReset == nil || !revalidated.Response.RateLimitReset.Equal(reset) || revalidated.Response.RetryAfter != 5*time.Second || string(revalidated.Response.Body) != `{"id":101}` || len(requests) != 1 || requests[0].ETag != `"new"` {
		t.Fatal("valid cache was not reused after 304", err)
	}
	revalidated.Response.Body[0] = 'x'
	if string(cached.Body) != `{"id":101}` {
		t.Fatal("cached input was aliased")
	}
}

func TestConditionalReadUsesFreshPaginationLinks(t *testing.T) {
	c, req := conditionalFixtureClient(t)
	req.Resource, req.Page = Issues, 1
	oldLink := `<https://example.invalid/old>; rel="next"`
	newLink := `<https://example.invalid/new>; rel="next"`
	fresh := Response{Status: 200, Headers: map[string]string{"ETag": `"tag"`, "Link": oldLink}, Body: []byte(`{"id":101}`)}
	initial, err := c.conditionalRead(context.Background(), conditionalWorkspace, "100", "101", req, nil, verifyConditionalFixture, func(context.Context, Request) (Response, error) { return fresh, nil })
	if err != nil || initial.Candidate == nil {
		t.Fatal("fixture candidate missing", err)
	}
	for _, link := range []string{newLink, ""} {
		t.Run(map[bool]string{true: "fresh link", false: "missing link"}[link != ""], func(t *testing.T) {
			var requests []Request
			result, err := c.conditionalRead(context.Background(), conditionalWorkspace, "100", "101", req, initial.Candidate, verifyConditionalFixture, func(_ context.Context, request Request) (Response, error) {
				requests = append(requests, request)
				if len(requests) == 1 {
					return Response{Status: 304, ExitCode: 1, Headers: map[string]string{"ETag": `"tag"`, "Link": link}}, nil
				}
				return Response{Status: 200, Headers: map[string]string{"Link": newLink}, Body: []byte(`{"id":101}`)}, nil
			})
			if err != nil || result.Response.Headers["Link"] != newLink || requests[0].ETag != `"tag"` {
				t.Fatal("pagination link was not refreshed", err)
			}
			if link != "" && (len(requests) != 1 || !result.NotModified || result.OriginalStatus != 304 || result.Refetched) {
				t.Fatal("fresh 304 pagination link was not used")
			}
			if link == "" && (len(requests) != 2 || result.NotModified || result.OriginalStatus != 200 || !result.Refetched || requests[1].ETag != "" || requests[1].ModifiedSince != "") {
				t.Fatal("ambiguous 304 did not refetch unconditionally")
			}
		})
	}
}

func TestConditionalReadRequiresMatchingStrongResponseETag(t *testing.T) {
	c, req := conditionalFixtureClient(t)
	initial, err := c.conditionalRead(context.Background(), conditionalWorkspace, "100", "101", req, nil, verifyConditionalFixture, func(context.Context, Request) (Response, error) {
		return Response{Status: 200, Headers: map[string]string{"ETag": `"tag"`}, Body: []byte(`{"id":101,"version":1}`)}, nil
	})
	if err != nil || initial.Candidate == nil {
		t.Fatal("fixture candidate missing", err)
	}
	for _, etag := range []string{"", `W/"tag"`, `"other"`} {
		calls := 0
		result, err := c.conditionalRead(context.Background(), conditionalWorkspace, "100", "101", req, initial.Candidate, verifyConditionalFixture, func(_ context.Context, r Request) (Response, error) {
			calls++
			if calls == 1 {
				return Response{Status: 304, ExitCode: 1, Headers: map[string]string{"ETag": etag}}, nil
			}
			if r.ETag != "" || r.ModifiedSince != "" {
				t.Error("refetch had a validator")
			}
			return Response{Status: 200, Body: []byte(`{"id":101,"version":2}`)}, nil
		})
		if err != nil || calls != 2 || !result.Refetched || result.NotModified || string(result.Response.Body) != `{"id":101,"version":2}` {
			t.Fatal("ambiguous 304 reused cached content", err)
		}
	}
}

func TestConditionalReadEvidenceOnErrors(t *testing.T) {
	c, req := conditionalFixtureClient(t)
	for _, failure := range []string{"fetch error", "repeated 304"} {
		t.Run(failure, func(t *testing.T) {
			calls := 0
			result, err := c.conditionalRead(context.Background(), conditionalWorkspace, "100", "101", req, nil, verifyConditionalFixture, func(context.Context, Request) (Response, error) {
				calls++
				if calls == 2 && failure == "fetch error" {
					return Response{Status: 500, Body: []byte(`{"id":999}`)}, errors.New("synthetic failure")
				}
				return Response{Status: 304, ExitCode: 1, Body: []byte(`{"id":999}`)}, nil
			})
			if err == nil || !result.Refetched || len(result.Attempts) != 2 || len(result.Attempts[0].Body) != 0 || len(result.Attempts[1].Body) != 0 {
				t.Fatal("failed refetch evidence invalid", err)
			}
		})
	}
	result, err := c.conditionalRead(context.Background(), conditionalWorkspace, "100", "101", req, nil, verifyConditionalFixture, func(context.Context, Request) (Response, error) {
		return Response{Status: 200, Body: []byte(`{"id":999}`)}, nil
	})
	if err == nil || len(result.Attempts) != 1 || len(result.Attempts[0].Body) != 0 || len(result.Response.Body) != 0 {
		t.Fatal("unverified source body exposed", err)
	}
}

func TestConditionalAttemptDropsUntrustedHeaderText(t *testing.T) {
	const sentinel = "synthetic private header content"
	response := Response{Headers: map[string]string{
		"Retry-After": sentinel, "X-RateLimit-Remaining": sentinel,
		"X-RateLimit-Reset": sentinel, "X-RateLimit-Resource": sentinel,
	}}
	evidence := conditionalAttempt(response)
	for _, value := range evidence.Headers {
		if strings.Contains(value, sentinel) {
			t.Fatal("untrusted header retained in attempt evidence")
		}
	}
	response.Headers = map[string]string{"Retry-After": "5", "X-RateLimit-Remaining": "7", "X-RateLimit-Reset": "1700000000", "X-RateLimit-Resource": "core"}
	evidence = conditionalAttempt(response)
	for key, value := range response.Headers {
		if evidence.Headers[key] != value {
			t.Fatalf("valid operational evidence %s lost", key)
		}
	}
	response.Headers = map[string]string{"Retry-After": "Sun, 04 Jan 2026 00:00:00 GMT", "X-RateLimit-Remaining": "3secret", "X-RateLimit-Reset": "18446744073709551616", "X-RateLimit-Resource": "synthetic_private_value"}
	evidence = conditionalAttempt(response)
	if evidence.Headers["Retry-After"] != response.Headers["Retry-After"] || len(evidence.Headers) != 1 {
		t.Fatal("invalid evidence retained or valid retry date lost")
	}
}

func TestConditionalAttemptRejectsUntrustedCapability(t *testing.T) {
	c, req := conditionalFixtureClient(t)
	const sentinel = "synthetic private source text"
	result, err := c.conditionalRead(context.Background(), conditionalWorkspace, "100", "101", req, nil, verifyConditionalFixture, func(context.Context, Request) (Response, error) {
		return Response{Status: 200, Capability: Capability(sentinel), Body: []byte(`{"id":999}`)}, nil
	})
	if err == nil || len(result.Attempts) != 1 || result.Attempts[0].Capability != Unknown {
		t.Fatal("invalid capability retained in error evidence")
	}
	for _, capability := range []Capability{Supported, Unsupported, PermissionDenied, Disabled, Unknown} {
		if conditionalAttempt(Response{Capability: capability}).Capability != capability {
			t.Fatal("known capability lost")
		}
	}
}

func TestConditionalReadDoesNotReuseCoarseValidators(t *testing.T) {
	c, req := conditionalFixtureClient(t)
	for _, tc := range []struct{ name, header, value string }{
		{"same second", "Last-Modified", "Sun, 04 Jan 2026 00:00:00 GMT"},
		{"weak entity tag", "ETag", `W/"tag"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			initial, err := c.conditionalRead(context.Background(), conditionalWorkspace, "100", "101", req, nil, verifyConditionalFixture, func(context.Context, Request) (Response, error) {
				return Response{Status: 200, Headers: map[string]string{tc.header: tc.value}, Body: []byte(`{"id":101,"version":1}`)}, nil
			})
			if err != nil || initial.Candidate == nil {
				t.Fatal("fixture candidate missing", err)
			}
			request := req
			if tc.header == "ETag" {
				request.ETag = tc.value
			} else {
				request.ModifiedSince = tc.value
			}
			var attempts []Request
			result, err := c.conditionalRead(context.Background(), conditionalWorkspace, "100", "101", request, initial.Candidate, verifyConditionalFixture, func(_ context.Context, r Request) (Response, error) {
				attempts = append(attempts, r)
				if len(attempts) == 1 {
					return Response{Status: 304, ExitCode: 1, Headers: map[string]string{"X-RateLimit-Remaining": "3"}}, nil
				}
				return Response{Status: 200, Body: []byte(`{"id":101,"version":2}`)}, nil
			})
			if err != nil || result.NotModified || !result.Refetched || len(result.Attempts) != 2 || result.Attempts[0].Headers["X-RateLimit-Remaining"] != "3" || string(result.Response.Body) != `{"id":101,"version":2}` || attempts[1].ETag != "" || attempts[1].ModifiedSince != "" {
				t.Fatal("coarse validator reused older content", err)
			}
		})
	}
}

func TestConditionalReadStopsBeforeRateLimitedRefetch(t *testing.T) {
	c, req := conditionalFixtureClient(t)
	req.ETag = `"tag"`
	calls := 0
	result, err := c.conditionalRead(context.Background(), conditionalWorkspace, "100", "101", req, nil, verifyConditionalFixture, func(context.Context, Request) (Response, error) {
		calls++
		return Response{Status: 304, ExitCode: 1, Headers: map[string]string{"X-RateLimit-Remaining": "0"}}, nil
	})
	var ghErr *Error
	if !errors.As(err, &ghErr) || ghErr.Code != "GH_RATE_LIMITED" || calls != 1 || len(result.Attempts) != 1 || result.Attempts[0].Headers["X-RateLimit-Remaining"] != "0" {
		t.Fatal("rate limit evidence was lost or another request was made", err)
	}
}

func TestConditionalReadRejectsMismatchedOrCorruptCache(t *testing.T) {
	c, req := conditionalFixtureClient(t)
	fresh := Response{Status: 200, Headers: map[string]string{"Last-Modified": "Sun, 04 Jan 2026 00:00:00 GMT"}, Body: []byte(`{"id":101}`)}
	initial, err := c.conditionalRead(context.Background(), conditionalWorkspace, "100", "101", req, nil, verifyConditionalFixture, func(context.Context, Request) (Response, error) { return fresh, nil })
	if err != nil || initial.Candidate == nil {
		t.Fatal("fixture candidate missing", err)
	}
	for _, kind := range []string{"other workspace", "other principal", "wrong digest", "wrong validator", "invalid content"} {
		t.Run(kind, func(t *testing.T) {
			entry := *initial.Candidate
			entry.Body = append([]byte(nil), entry.Body...)
			workspace, principal := conditionalWorkspace, "100"
			request := req
			switch kind {
			case "other workspace":
				workspace = "1123456789abcdef0123456789abcdef"
			case "other principal":
				principal = "102"
			case "wrong digest":
				entry.Digest[0] ^= 1
			case "wrong validator":
				request.ModifiedSince = "Mon, 05 Jan 2026 00:00:00 GMT"
			case "invalid content":
				entry.Body = []byte(`{"id":999}`)
				entry.Digest = conditionalDigest(entry)
			}
			var requests []Request
			result, err := c.conditionalRead(context.Background(), workspace, principal, "101", request, &entry, verifyConditionalFixture, func(_ context.Context, request Request) (Response, error) {
				requests = append(requests, request)
				if len(requests) == 1 {
					return Response{Status: 304, ExitCode: 1}, nil
				}
				return fresh, nil
			})
			if err != nil || result.NotModified || len(requests) != 2 || requests[1].ETag != "" || requests[1].ModifiedSince != "" {
				t.Fatal("unusable cache was reused", err)
			}
		})
	}
}

func TestConditionalReadBoundsErrorsAndCancellation(t *testing.T) {
	c, req := conditionalFixtureClient(t)
	calls := 0
	fetch304 := func(context.Context, Request) (Response, error) {
		calls++
		return Response{Status: 304, ExitCode: 1}, nil
	}
	if _, err := c.conditionalRead(context.Background(), conditionalWorkspace, "100", "101", req, nil, verifyConditionalFixture, fetch304); err == nil || calls != 2 {
		t.Fatal("repeated 304 was accepted", err)
	}
	calls = 0
	bad := req
	bad.Repository = "outside"
	if _, err := c.conditionalRead(context.Background(), conditionalWorkspace, "100", "101", bad, nil, verifyConditionalFixture, fetch304); err == nil || calls != 0 {
		t.Fatal("out-of-scope request reached source", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.conditionalRead(ctx, conditionalWorkspace, "100", "101", req, nil, verifyConditionalFixture, fetch304); !errors.Is(err, context.Canceled) || calls != 0 {
		t.Fatal("cancelled request reached source", err)
	}
	if _, err := c.conditionalRead(context.Background(), conditionalWorkspace, "100", "101", req, nil, verifyConditionalFixture, func(context.Context, Request) (Response, error) { return Response{Status: 304, ExitCode: 4}, nil }); err == nil {
		t.Fatal("authentication failure was treated as 304", err)
	}
	if _, err := c.conditionalRead(context.Background(), conditionalWorkspace, "100", "101", req, nil, verifyConditionalFixture, func(context.Context, Request) (Response, error) {
		return Response{Status: 200, Body: []byte(`{"id":999}`)}, nil
	}); err == nil {
		t.Fatal("unverified source data accepted", err)
	}
}
