package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func fakeGH(t *testing.T, script string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture requires a Unix shell")
	}
	path := filepath.Join(t.TempDir(), "gh")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+script+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestFetchAllowedRepository(t *testing.T) {
	client, err := New(Config{Host: "github.com", Owner: "example", Include: []string{"app-*"}})
	if err != nil {
		t.Fatal(err)
	}
	client.gh = fakeGH(t, `printf 'HTTP/2.0 200 OK\r\nContent-Type: application/json\r\n\r\n[]'`)
	response, err := client.Fetch(context.Background(), Request{Resource: Issues, Owner: "example", Repository: "app-one", Page: 1})
	if err != nil || response.Status != 200 || string(response.Body) != "[]" || response.ExitCode != 0 {
		t.Fatalf("allowed read failed: status=%d exit=%d err=%v", response.Status, response.ExitCode, err)
	}
}

func TestArgumentArrayAndConditionalRead(t *testing.T) {
	c, err := New(Config{Host: "github.com", Owner: "example", Include: []string{"app-*"}})
	if err != nil {
		t.Fatal(err)
	}
	argsFile := filepath.Join(t.TempDir(), "args")
	t.Setenv("REPORTGEN_FAKE_ARGS", argsFile)
	c.gh = fakeGH(t, `printf '%s\n' "$@" > "$REPORTGEN_FAKE_ARGS"; printf 'HTTP/2.0 200 OK\r\n\r\n[]'`)
	_, err = c.Fetch(context.Background(), Request{Resource: Issues, Owner: "example", Repository: "app-one", Page: 2, ETag: "\"abc\""})
	if err != nil {
		t.Fatal(err)
	}
	args, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatal(err)
	}
	got := string(args)
	for _, value := range []string{"https://api.github.com/repos/example/app-one/issues?page=2&per_page=100&state=all", "--method\nGET", "--hostname\ngithub.com", "If-None-Match: \"abc\""} {
		if !strings.Contains(got, value) {
			t.Fatalf("required argument absent: %q", value)
		}
	}
}

func code(err error) string {
	var typed *Error
	if errors.As(err, &typed) {
		return typed.Code
	}
	return ""
}

func TestScopeAndCommandAllowlist(t *testing.T) {
	c, err := New(Config{Host: "github.com", Owner: "example", Include: []string{"app-*"}, Exclude: []string{"app-private"}})
	if err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(t.TempDir(), "executed")
	t.Setenv("REPORTGEN_FAKE_MARKER", marker)
	c.gh = fakeGH(t, `printf executed > "$REPORTGEN_FAKE_MARKER"`)
	for _, req := range []Request{
		{Resource: Issues, Owner: "other", Repository: "app-one"},
		{Resource: Issues, Owner: "example", Repository: "app-private"},
		{Resource: Issues, Owner: "example", Repository: "app-$(touch x)"},
		{Resource: Issues, Owner: "example", Repository: "../app-one"},
		{Resource: Resource("mutation"), Owner: "example", Repository: "app-one"},
		{Resource: Repository, Owner: "example", Repository: "app-one", ETag: "ok\r\nInjected: yes"},
	} {
		if _, err := c.Fetch(context.Background(), req); code(err) != "GH_SCOPE_DENIED" {
			t.Fatalf("request not denied: code=%s", code(err))
		}
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("a denied request ran the executable")
	}
	for _, cfg := range []Config{
		{Host: "github.com/other", Owner: "example", Include: []string{"*"}},
		{Host: "github.com", Owner: "example", Include: []string{"../../*"}},
		{Host: "github.com", Owner: "example", Include: []string{"["}},
	} {
		if _, err := New(cfg); code(err) != "GH_SCOPE_INVALID" {
			t.Fatalf("invalid scope accepted: %v", err)
		}
	}
}

func TestFixedProjectRequestUsesAbsoluteEndpointAndJSONVariables(t *testing.T) {
	c, err := New(Config{Host: "GITHUB.COM", Owner: "example", OwnerType: "organization", Include: []string{"*"}, Projects: []int{7}})
	if err != nil {
		t.Fatal(err)
	}
	argsFile := filepath.Join(t.TempDir(), "args")
	bodyFile := filepath.Join(t.TempDir(), "body")
	t.Setenv("REPORTGEN_FAKE_ARGS", argsFile)
	t.Setenv("REPORTGEN_FAKE_BODY", bodyFile)
	c.gh = fakeGH(t, `printf '%s\n' "$@" > "$REPORTGEN_FAKE_ARGS"; cat > "$REPORTGEN_FAKE_BODY"; printf 'HTTP/2.0 200 OK\r\n\r\n{"data":{"organization":{"projectV2":{"id":"x","number":7}}}}'`)
	if _, err := c.Fetch(context.Background(), Request{Resource: Project, Owner: "example", ProjectNumber: 7}); err != nil {
		t.Fatal(err)
	}
	args, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(args), "https://api.github.com/graphql") || !strings.Contains(string(args), "--hostname\ngithub.com") || !strings.Contains(string(args), "--input\n-") || !strings.Contains(string(args), "Content-Type: application/json") {
		t.Fatal("expected fixed API URL and input body")
	}
	body, err := os.ReadFile(bodyFile)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Query     string `json:"query"`
		Variables struct {
			Owner  string `json:"owner"`
			Number int    `json:"number"`
		} `json:"variables"`
	}
	if err := json.Unmarshal(body, &got); err != nil || got.Query != orgProjectQuery || got.Variables.Owner != "example" || got.Variables.Number != 7 {
		t.Fatal("invalid fixed query or variables")
	}
}

func TestEnterpriseInitialEndpointIsBoundToConfiguredHost(t *testing.T) {
	c, err := New(Config{Host: "github.example.com", Owner: "example", Include: []string{"*"}})
	if err != nil {
		t.Fatal(err)
	}
	argsFile := filepath.Join(t.TempDir(), "args")
	t.Setenv("REPORTGEN_FAKE_ARGS", argsFile)
	c.gh = fakeGH(t, `printf '%s\n' "$@" > "$REPORTGEN_FAKE_ARGS"; printf 'HTTP/2.0 200 OK\r\n\r\n{}'`)
	if _, err := c.Fetch(context.Background(), Request{Resource: Repository, Owner: "example", Repository: "app"}); err != nil {
		t.Fatal(err)
	}
	args, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(args), "https://github.example.com/api/v3/repos/example/app") {
		t.Fatal("unexpected enterprise API destination")
	}
}

func TestEmptyRepositoryScopePermitsProjectsButDeniesRepositories(t *testing.T) {
	c, err := New(Config{Host: "github.com", Owner: "example", OwnerType: "organization", Projects: []int{7}})
	if err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(t.TempDir(), "calls")
	t.Setenv("REPORTGEN_FAKE_MARKER", marker)
	c.gh = fakeGH(t, `printf 'x' >> "$REPORTGEN_FAKE_MARKER"; case "$1:$2" in
  --version:*) printf 'gh version 2.106.1 (synthetic)\n';;
  api:https://api.github.com/user) printf 'HTTP/2.0 200 OK\r\n\r\n{"id":42}';;
  api:https://api.github.com/graphql) cat >/dev/null; printf 'HTTP/2.0 200 OK\r\n\r\n{"data":{"organization":{"projectV2":{"id":"x","number":7}}}}';;
  *) exit 3;;
esac`)
	if _, err := c.Check(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Fetch(context.Background(), Request{Resource: Project, Owner: "example", ProjectNumber: 7}); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(marker)
	if err != nil {
		t.Fatal(err)
	}
	for _, resource := range []Resource{Repository, Issues, Pulls} {
		if _, err := c.Fetch(context.Background(), Request{Resource: resource, Owner: "example", Repository: "app"}); code(err) != "GH_SCOPE_DENIED" {
			t.Fatalf("repository scope accepted: %s", code(err))
		}
	}
	after, err := os.ReadFile(marker)
	if err != nil || string(after) != string(before) {
		t.Fatal("denied request executed gh")
	}
}

func TestParseGHResponseEvidence(t *testing.T) {
	for _, tc := range []struct {
		name, raw, want  string
		exit             int
		graphql, partial bool
	}{
		{"partial GraphQL", "HTTP/2.0 200 OK\r\n\r\n{\"data\":{\"organization\":{\"id\":\"x\"}},\"errors\":[{\"type\":\"FORBIDDEN\",\"message\":\"denied\"}]}", "GH_PARTIAL", 1, true, true},
		{"GraphQL permission", "HTTP/2.0 200 OK\r\n\r\n{\"data\":null,\"errors\":[{\"type\":\"FORBIDDEN\",\"message\":\"denied\"}]}", "GH_PERMISSION_DENIED", 1, true, false},
		{"GraphQL rate", "HTTP/2.0 200 OK\r\n\r\n{\"data\":null,\"errors\":[{\"type\":\"RATE_LIMITED\",\"message\":\"limited\"}]}", "GH_RATE_LIMITED", 1, true, false},
		{"not modified", "HTTP/2.0 304 Not Modified\r\n\r\n", "", 1, false, false},
		{"not modified auth", "HTTP/2.0 304 Not Modified\r\n\r\n", "GH_AUTH_REQUIRED", 4, false, false},
		{"not modified signal", "HTTP/2.0 304 Not Modified\r\n\r\n", "GH_REQUEST_FAILED", -1, false, false},
		{"success with failed gh", "HTTP/2.0 200 OK\r\n\r\n{}", "GH_REQUEST_FAILED", 1, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			response, err := parseResponse(execution{stdout: []byte(tc.raw), exitCode: tc.exit}, tc.graphql)
			if code(err) != tc.want || response.ExitCode != tc.exit || response.Partial != tc.partial {
				t.Fatalf("result: code=%s exit=%d partial=%v", code(err), response.ExitCode, response.Partial)
			}
		})
	}
}

func TestHTTPFailuresAndEvidence(t *testing.T) {
	for _, tc := range []struct {
		name, script, want string
		status, exit       int
		retry              bool
		capability         Capability
	}{
		{"not modified", `printf 'HTTP/2.0 304 Not Modified\r\nETag: "abc"\r\n\r\n'; exit 1`, "", 304, 1, false, Supported},
		{"not modified auth failure", `printf 'HTTP/2.0 304 Not Modified\r\n\r\n'; exit 4`, "GH_AUTH_REQUIRED", 304, 4, false, Unknown},
		{"not modified tool failure", `printf 'HTTP/2.0 304 Not Modified\r\n\r\n'; exit 2`, "GH_REQUEST_FAILED", 304, 2, false, Unknown},
		{"not modified signal", `printf 'HTTP/2.0 304 Not Modified\r\n\r\n'; kill -TERM $$`, "GH_REQUEST_FAILED", 304, -1, false, Unknown},
		{"exit mismatch", `printf 'HTTP/2.0 200 OK\r\n\r\n{}'; exit 1`, "GH_REQUEST_FAILED", 200, 1, false, Unknown},
		{"unauthorized", `printf 'HTTP/2.0 401 Unauthorized\r\n\r\n{}'; exit 1`, "GH_AUTH_REQUIRED", 401, 1, false, Unknown},
		{"forbidden", `printf 'HTTP/2.0 403 Forbidden\r\n\r\n{}'; exit 1`, "GH_PERMISSION_DENIED", 403, 1, false, PermissionDenied},
		{"rate limited", `printf 'HTTP/2.0 403 Forbidden\r\nX-RateLimit-Remaining: 0\r\n\r\n{}'; exit 1`, "GH_RATE_LIMITED", 403, 1, true, Unknown},
		{"secondary rate limit", `printf 'HTTP/2.0 403 Forbidden\r\n\r\n{"message":"secondary rate limit"}'; exit 1`, "GH_RATE_LIMITED", 403, 1, true, Unknown},
		{"too many", `printf 'HTTP/2.0 429 Too Many Requests\r\nRetry-After: 30\r\n\r\n{}'; exit 1`, "GH_RATE_LIMITED", 429, 1, true, Unknown},
		{"server error", `printf 'HTTP/2.0 500 Internal Server Error\r\n\r\n{}'; exit 1`, "GH_REQUEST_FAILED", 500, 1, true, Unknown},
		{"bad JSON", `printf 'HTTP/2.0 200 OK\r\n\r\nnot-json'`, "GH_RESPONSE_INVALID", 200, 0, false, Unknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, err := New(Config{Host: "github.com", Owner: "example", Include: []string{"*"}})
			if err != nil {
				t.Fatal(err)
			}
			c.gh = fakeGH(t, tc.script)
			response, err := c.Fetch(context.Background(), Request{Resource: Repository, Owner: "example", Repository: "app"})
			if code(err) != tc.want || response.Status != tc.status || response.ExitCode != tc.exit || response.Retryable != tc.retry || response.Capability != tc.capability {
				t.Fatalf("evidence mismatch: status=%d exit=%d retry=%v capability=%s code=%s", response.Status, response.ExitCode, response.Retryable, response.Capability, code(err))
			}
			if tc.name == "too many" && response.RetryAfter != 30*time.Second {
				t.Fatalf("retry delay=%v", response.RetryAfter)
			}
		})
	}
}

func TestGraphQLPartialAndRedactedErrors(t *testing.T) {
	c, err := New(Config{Host: "github.com", Owner: "example", OwnerType: "organization", Include: []string{"*"}, Projects: []int{7}})
	if err != nil {
		t.Fatal(err)
	}
	canary := "synthetic-private-" + "value"
	t.Setenv("REPORTGEN_FAKE_CANARY", canary)
	c.gh = fakeGH(t, `printf 'HTTP/2.0 200 OK\r\n\r\n{"data":{"organization":{"projectV2":{"id":"abc","number":null}}},"errors":[{"type":"FORBIDDEN","path":["organization","projectV2"],"message":"%s"}]}' "$REPORTGEN_FAKE_CANARY"; exit 1`)
	response, err := c.Fetch(context.Background(), Request{Resource: Project, Owner: "example", ProjectNumber: 7})
	if code(err) != "GH_PARTIAL" || response.ExitCode != 1 || !response.Partial || len(response.GraphQLErrors) != 1 || response.GraphQLErrors[0].Type != "FORBIDDEN" {
		t.Fatalf("partial evidence lost: %+v %v", response, err)
	}
	if strings.Contains(fmt.Sprint(response, err), canary) {
		t.Fatal("GraphQL error text leaked")
	}
	if strings.Join(response.GraphQLErrors[0].Path, ".") != "organization.projectV2" {
		t.Fatalf("error path lost: %+v", response.GraphQLErrors)
	}
	c.gh = fakeGH(t, `printf 'HTTP/2.0 200 OK\r\n\r\n{"data":{"organization":null},"errors":[{"type":"FORBIDDEN"}]}'; exit 1`)
	response, err = c.Fetch(context.Background(), Request{Resource: Project, Owner: "example", ProjectNumber: 7})
	if code(err) != "GH_PERMISSION_DENIED" || response.Partial || response.Capability != PermissionDenied {
		t.Fatalf("null-only data: %+v %v", response, err)
	}
	if _, err := c.Fetch(context.Background(), Request{Resource: Project, Owner: "example", ProjectNumber: 8}); code(err) != "GH_SCOPE_DENIED" {
		t.Fatal("undeclared Project accepted")
	}
	c.gh = fakeGH(t, `printf 'HTTP/2.0 200 OK\r\n\r\n{"data":null,"errors":[{"type":"FORBIDDEN","message":"not permitted"}]}'; exit 1`)
	response, err = c.Fetch(context.Background(), Request{Resource: Project, Owner: "example", ProjectNumber: 7})
	if code(err) != "GH_PERMISSION_DENIED" || response.Partial || response.Capability != PermissionDenied {
		t.Fatalf("permission classification: %+v %v", response, err)
	}
	c.gh = fakeGH(t, `printf 'HTTP/2.0 200 OK\r\n\r\n{"data":null,"errors":[{"type":"RATE_LIMITED","message":"rate limited"}]}'; exit 1`)
	response, err = c.Fetch(context.Background(), Request{Resource: Project, Owner: "example", ProjectNumber: 7})
	if code(err) != "GH_RATE_LIMITED" || !response.Retryable || response.ExitCode != 1 {
		t.Fatalf("rate classification: %+v %v", response, err)
	}
}

func TestBoundedOutputCancellationAndMissingExecutable(t *testing.T) {
	c, err := New(Config{Host: "github.com", Owner: "example", Include: []string{"*"}, Timeout: 100 * time.Millisecond, MaxStdout: 256, MaxStderr: 256})
	if err != nil {
		t.Fatal(err)
	}
	req := Request{Resource: Repository, Owner: "example", Repository: "app"}
	c.gh = fakeGH(t, `while :; do printf '1234567890'; done`)
	if _, err := c.Fetch(context.Background(), req); code(err) != "GH_OUTPUT_LIMIT" {
		t.Fatalf("stdout limit: %s", code(err))
	}
	c.gh = fakeGH(t, `while :; do printf '1234567890' >&2; done`)
	if _, err := c.Fetch(context.Background(), req); code(err) != "GH_OUTPUT_LIMIT" {
		t.Fatalf("stderr limit: %s", code(err))
	}
	c.gh = fakeGH(t, `exec sleep 5`)
	if _, err := c.Fetch(context.Background(), req); code(err) != "GH_TIMEOUT" {
		t.Fatalf("timeout: %s", code(err))
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.Fetch(ctx, req); code(err) != "CANCELED" {
		t.Fatalf("cancellation: %s", code(err))
	}
	c.gh = filepath.Join(t.TempDir(), "missing")
	if _, err := c.Fetch(context.Background(), req); code(err) != "GH_NOT_FOUND" {
		t.Fatalf("missing gh: %s", code(err))
	}
}

func TestErrorOutputNeverIncludesChildText(t *testing.T) {
	c, err := New(Config{Host: "github.com", Owner: "example", Include: []string{"*"}})
	if err != nil {
		t.Fatal(err)
	}
	canary := "ghp_" + strings.Repeat("a", 36)
	t.Setenv("REPORTGEN_FAKE_CANARY", canary)
	c.gh = fakeGH(t, `printf '%s' "$REPORTGEN_FAKE_CANARY" >&2; printf 'HTTP/2.0 401 Unauthorized\r\n\r\n{"message":"%s"}' "$REPORTGEN_FAKE_CANARY"; exit 1`)
	response, err := c.Fetch(context.Background(), Request{Resource: Repository, Owner: "example", Repository: "app"})
	if code(err) != "GH_AUTH_REQUIRED" || strings.Contains(fmt.Sprint(response, err), canary) {
		t.Fatal("credential canary appeared in error result")
	}
}

func TestCheckAuthJSONAndPrincipal(t *testing.T) {
	for _, tc := range []struct{ name, script, want string }{
		{"valid", `printf 'HTTP/2.0 200 OK\r\n\r\n{"id":42}'`, ""},
		{"invalid auth", `printf 'HTTP/2.0 401 Unauthorized\r\n\r\n{}'; exit 1`, "GH_AUTH_REQUIRED"},
		{"missing credential", `exit 4`, "GH_AUTH_REQUIRED"},
		{"malformed", `printf 'HTTP/2.0 200 OK\r\n\r\nnot-json'`, "GH_RESPONSE_INVALID"},
		{"invalid identity", `printf 'HTTP/2.0 200 OK\r\n\r\n{}'`, "GH_RESPONSE_INVALID"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, err := New(Config{Host: "GITHUB.COM", Owner: "example", Include: []string{"*"}})
			if err != nil {
				t.Fatal(err)
			}
			c.gh = fakeGH(t, `case "$1" in
  --version) printf 'gh version 2.106.1 (synthetic)\n';;
  api) [ "$2" = "https://api.github.com/user" ] || exit 3; `+tc.script+`;;
  *) exit 1;;
esac`)
			health, err := c.Check(context.Background())
			if code(err) != tc.want {
				t.Fatalf("auth result: %s", code(err))
			}
			if tc.want == "" && (health.PrincipalID != "42" || health.Capabilities["authentication"] != Supported || health.Capabilities["projects"] != Disabled) {
				t.Fatalf("invalid health: %+v", health)
			}
		})
	}
}

func TestProbeVersionDoesNotReadAuthentication(t *testing.T) {
	c, err := New(Config{Host: "github.com", Owner: "example"})
	if err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(t.TempDir(), "network")
	t.Setenv("REPORTGEN_FAKE_MARKER", marker)
	c.gh = fakeGH(t, `if [ "$1" = "--version" ]; then printf 'gh version 2.106.1 (synthetic)\n'; else printf invoked > "$REPORTGEN_FAKE_MARKER"; fi`)
	health, err := c.ProbeVersion(context.Background())
	if err != nil || health.Capabilities["gh"] != Supported || health.Capabilities["authentication"] != Unknown {
		t.Fatalf("probe classification: %+v %v", health, err)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("probe accessed authentication")
	}
}

func TestProbeVersionDisablesTelemetry(t *testing.T) {
	c, err := New(Config{Host: "github.com", Owner: "example"})
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("GH_TELEMETRY", "log")
	c.gh = fakeGH(t, `if [ "$GH_TELEMETRY" != "0" ]; then exit 3; fi; printf 'gh version 2.106.1 (synthetic)\n'`)
	if _, err := c.ProbeVersion(context.Background()); err != nil {
		t.Fatalf("telemetry was not disabled: %v", err)
	}
}

func TestProbeInstalledCLIDoesNotWriteTelemetryState(t *testing.T) {
	gh, err := exec.LookPath("gh")
	if err != nil {
		t.Skip("GitHub CLI is not installed")
	}
	state := t.TempDir()
	t.Setenv("XDG_STATE_HOME", state)
	t.Setenv("GH_CONFIG_DIR", t.TempDir())
	t.Setenv("GH_TELEMETRY", "log")
	t.Setenv("GH_TOKEN", "")
	t.Setenv("GITHUB_TOKEN", "")
	t.Setenv("GH_ENTERPRISE_TOKEN", "")
	t.Setenv("GITHUB_ENTERPRISE_TOKEN", "")
	c, err := New(Config{Host: "github.com", Owner: "example"})
	if err != nil {
		t.Fatal(err)
	}
	c.gh = gh
	if _, err := c.ProbeVersion(context.Background()); err != nil && code(err) != "GH_UNSUPPORTED_VERSION" {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(state)
	if err != nil || len(entries) != 0 {
		t.Fatal("version probe created telemetry state")
	}
}

func TestUnsupportedVersionAndDisabledProjects(t *testing.T) {
	c, err := New(Config{Host: "github.com", Owner: "example", OwnerType: "organization", Include: []string{"*"}})
	if err != nil {
		t.Fatal(err)
	}
	c.gh = fakeGH(t, `printf 'gh version 2.105.0 (synthetic)\n'`)
	health, err := c.Check(context.Background())
	if code(err) != "GH_UNSUPPORTED_VERSION" || health.Capabilities["gh"] != Unsupported {
		t.Fatalf("version classification: %+v %v", health, err)
	}
	response, err := c.Fetch(context.Background(), Request{Resource: Project, Owner: "example", ProjectNumber: 7})
	if code(err) != "GH_DISABLED" || response.Capability != Disabled {
		t.Fatalf("disabled classification: %+v %v", response, err)
	}
}
