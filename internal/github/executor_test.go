//go:build linux

package github

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func newTestClient(cfg Config) (*Client, error) {
	c, err := New(cfg)
	if err != nil {
		return nil, err
	}
	c.pinExecutable = func(name string) (*pinnedGH, error) { return pinGHFile(name, true) }
	return c, nil
}

func fakeGH(t *testing.T, script string) string {
	return fakeGHRaw(t, `if [ "$1" = "--version" ]; then printf 'gh version 2.106.1 (synthetic)\n'; exit 0; fi`+"\n"+script)
}

func fakeGHRaw(t *testing.T, script string) string {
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
	client, err := newTestClient(Config{Host: "github.com", Owner: "example", Include: []string{"app-*"}})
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
	c, err := newTestClient(Config{Host: "github.com", Owner: "example", Include: []string{"app-*"}})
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

func TestLastModifiedConditionalReadAndHeaderValidation(t *testing.T) {
	c, err := newTestClient(Config{Host: "github.com", Owner: "example", Include: []string{"app"}})
	if err != nil {
		t.Fatal(err)
	}
	argsFile := filepath.Join(t.TempDir(), "args")
	t.Setenv("REPORTGEN_FAKE_ARGS", argsFile)
	c.gh = fakeGH(t, `printf '%s\n' "$@" > "$REPORTGEN_FAKE_ARGS"; printf 'HTTP/2.0 304 Not Modified\r\nLast-Modified: Sun, 04 Jan 2026 00:00:00 GMT\r\n\r\n'; exit 1`)
	req := Request{Resource: Repository, Owner: "example", Repository: "app", ModifiedSince: "Sun, 04 Jan 2026 00:00:00 GMT"}
	response, err := c.Fetch(context.Background(), req)
	if err != nil || response.Status != 304 || response.Headers["Last-Modified"] != req.ModifiedSince {
		t.Fatal("conditional last-modified request failed", err)
	}
	args, err := os.ReadFile(argsFile)
	if err != nil || !strings.Contains(string(args), "If-Modified-Since: "+req.ModifiedSince) {
		t.Fatal("conditional header missing", err)
	}
	if err = os.Remove(argsFile); err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{"yesterday", "Sun, 04 Jan 2026 00:00:00 GMT\r\nInjected: yes", "Sunday, 04-Jan-26 00:00:00 GMT"} {
		req.ModifiedSince = value
		if _, err = c.Fetch(context.Background(), req); code(err) != "GH_SCOPE_DENIED" {
			t.Fatal("invalid conditional date accepted", err)
		}
	}
	req.ModifiedSince, req.ETag = "Sun, 04 Jan 2026 00:00:00 GMT", `"etag"`
	if _, err = c.Fetch(context.Background(), req); code(err) != "GH_SCOPE_DENIED" {
		t.Fatal("conflicting validators accepted", err)
	}
	if _, err = os.Stat(argsFile); !os.IsNotExist(err) {
		t.Fatal("invalid validator reached network")
	}
	for _, value := range []string{"Last-Modified: invalid\r\n", "Last-Modified: Sun, 04 Jan 2026 00:00:00 GMT\r\nLast-Modified: Sun, 04 Jan 2026 00:00:00 GMT\r\n"} {
		response, err = parseResponse(execution{stdout: []byte("HTTP/2.0 200 OK\r\n" + value + "\r\n{}")}, false)
		if err != nil || response.Headers["Last-Modified"] != "" {
			t.Fatal("invalid source validator was retained", err)
		}
	}
}

func TestResponseRetainsOnlyOneValidETag(t *testing.T) {
	for _, tc := range []struct{ header, want string }{
		{`ETag: "valid"` + "\r\n", `"valid"`},
		{`ETag: W/"weak"` + "\r\n", `W/"weak"`},
		{"ETag: invalid\r\n", ""},
		{`ETag: "one"` + "\r\n" + `ETag: "two"` + "\r\n", ""},
	} {
		response, err := parseResponse(execution{stdout: []byte("HTTP/2.0 200 OK\r\n" + tc.header + "\r\n{}")}, false)
		if err != nil || response.Headers["ETag"] != tc.want {
			t.Fatal("invalid ETag handling", err)
		}
	}
}

func TestLastModifiedRejectedOutsideSupportedRESTScope(t *testing.T) {
	c, err := newTestClient(Config{Host: "github.com", Owner: "example", OwnerType: "organization", Include: []string{"*"}, Projects: []int{7}})
	if err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(t.TempDir(), "request")
	t.Setenv("REPORTGEN_FAKE_MARKER", marker)
	c.gh = fakeGHRaw(t, `printf invoked > "$REPORTGEN_FAKE_MARKER"; if [ "$1" = "--version" ]; then printf 'gh version 2.106.1 (synthetic)\n'; else printf 'HTTP/2.0 200 OK\r\n\r\n{}'; fi`)
	for _, req := range []Request{
		{Resource: Project, Owner: "example", ProjectNumber: 7, ModifiedSince: "Sun, 04 Jan 2026 00:00:00 GMT"},
		{Resource: RepositoryList, Owner: "example", Page: 1, ModifiedSince: "Sun, 04 Jan 2026 00:00:00 GMT"},
	} {
		if _, err = c.Fetch(context.Background(), req); code(err) != "GH_SCOPE_DENIED" {
			t.Fatal("unsupported conditional endpoint accepted", err)
		}
	}
	if _, err = os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("unsupported conditional request reached network")
	}
}

func TestIssueCursorIsEncodedAsOneArgument(t *testing.T) {
	c, err := newTestClient(Config{Host: "github.com", Owner: "example", Include: []string{"*"}})
	if err != nil {
		t.Fatal(err)
	}
	argsFile := filepath.Join(t.TempDir(), "args")
	t.Setenv("REPORTGEN_FAKE_ARGS", argsFile)
	c.gh = fakeGH(t, `printf '%s\n' "$@" > "$REPORTGEN_FAKE_ARGS"; printf 'HTTP/2.0 200 OK\r\n\r\n[]'`)
	if _, err := c.Fetch(context.Background(), Request{Resource: Issues, Owner: "example", Repository: "app", Page: 2, After: "cursor+/="}); err != nil {
		t.Fatal(err)
	}
	args, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(args), "after=cursor%2B%2F%3D") {
		t.Fatal("cursor was not URL encoded")
	}
}

func TestRequestIsolatesGlobalConfigAndPreservesHostAuthPath(t *testing.T) {
	original := t.TempDir()
	if err := os.WriteFile(filepath.Join(original, "config.yml"), []byte("http_unix_socket: /synthetic/unsafe.sock\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(original, "hosts.yml"), []byte("synthetic-host-config\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(t.TempDir(), "gh-config-path")
	t.Setenv("GH_CONFIG_DIR", original)
	t.Setenv("REPORTGEN_FAKE_ORIGINAL", original)
	t.Setenv("REPORTGEN_FAKE_MARKER", marker)
	c, err := newTestClient(Config{Host: "github.com", Owner: "example", Include: []string{"*"}})
	if err != nil {
		t.Fatal(err)
	}
	c.gh = fakeGH(t, `if [ "$GH_CONFIG_DIR" = "$REPORTGEN_FAKE_ORIGINAL" ]; then exit 3; fi
if [ ! -L "$GH_CONFIG_DIR/hosts.yml" ]; then exit 4; fi
if [ "$(cat "$GH_CONFIG_DIR/hosts.yml")" != 'synthetic-host-config' ]; then exit 5; fi
if grep -q http_unix_socket "$GH_CONFIG_DIR/config.yml"; then exit 6; fi
printf '%s' "$GH_CONFIG_DIR" > "$REPORTGEN_FAKE_MARKER"
printf 'HTTP/2.0 200 OK\r\n\r\n{}'`)
	if _, err := c.Fetch(context.Background(), Request{Resource: Repository, Owner: "example", Repository: "app"}); err != nil {
		t.Fatalf("isolated read: %v", err)
	}
	path, err := os.ReadFile(marker)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(string(path)); !os.IsNotExist(err) {
		t.Fatal("temporary configuration was not removed")
	}
	if _, err := os.Stat(filepath.Join(original, "hosts.yml")); err != nil {
		t.Fatal("original host authentication file was removed")
	}
}

func TestUntrustedTempParentIsRejected(t *testing.T) {
	parent := t.TempDir()
	if err := os.Chmod(parent, 0o777); err != nil {
		t.Fatal(err)
	}
	if err := validateTempParent(parent); code(err) != "GH_ISOLATION_UNAVAILABLE" {
		t.Fatalf("untrusted parent accepted: %s", code(err))
	}
}

func TestNetworkRequestDoesNotInheritProxyOrCertificateOverrides(t *testing.T) {
	for _, key := range []string{"HTTP_PROXY", "http_proxy", "HTTPS_PROXY", "https_proxy", "ALL_PROXY", "all_proxy", "SSL_CERT_FILE", "SSL_CERT_DIR", "CURL_CA_BUNDLE", "GIT_SSL_CAINFO"} {
		t.Setenv(key, "synthetic-override")
	}
	c, err := newTestClient(Config{Host: "github.com", Owner: "example", Include: []string{"*"}})
	if err != nil {
		t.Fatal(err)
	}
	c.gh = fakeGH(t, `if [ "${HTTP_PROXY+x}${http_proxy+x}${HTTPS_PROXY+x}${https_proxy+x}${ALL_PROXY+x}${all_proxy+x}${SSL_CERT_FILE+x}${SSL_CERT_DIR+x}${CURL_CA_BUNDLE+x}${GIT_SSL_CAINFO+x}" != "" ]; then exit 3; fi
printf 'HTTP/2.0 200 OK\r\n\r\n{}'`)
	if _, err := c.Fetch(context.Background(), Request{Resource: Repository, Owner: "example", Repository: "app"}); err != nil {
		t.Fatalf("untrusted proxy or certificate override inherited: %s", code(err))
	}
}

func TestNetworkRequestDoesNotInheritLoaderOrGHDebugOverrides(t *testing.T) {
	for _, key := range []string{"LD_PRELOAD", "LD_LIBRARY_PATH", "LD_AUDIT", "GCONV_PATH", "LOCPATH", "GLIBC_TUNABLES", "BASH_ENV", "ENV", "GODEBUG", "GH_INTERNAL_AT_EXPIRES_IN", "GH_INTERNAL_RT_EXPIRES_IN"} {
		t.Setenv(key, "synthetic-override")
	}
	c, err := newTestClient(Config{Host: "github.com", Owner: "example", Include: []string{"*"}})
	if err != nil {
		t.Fatal(err)
	}
	c.gh = fakeGH(t, `if [ "${LD_PRELOAD+x}${LD_LIBRARY_PATH+x}${LD_AUDIT+x}${GCONV_PATH+x}${LOCPATH+x}${GLIBC_TUNABLES+x}${BASH_ENV+x}${ENV+x}${GODEBUG+x}${GH_INTERNAL_AT_EXPIRES_IN+x}${GH_INTERNAL_RT_EXPIRES_IN+x}" != "" ]; then exit 3; fi
printf 'HTTP/2.0 200 OK\r\n\r\n{}'`)
	if _, err := c.Fetch(context.Background(), Request{Resource: Repository, Owner: "example", Repository: "app"}); err != nil {
		t.Fatalf("untrusted loader or debug override inherited: %s", code(err))
	}
}

func TestScriptExecutableIsRejectedBeforeRunning(t *testing.T) {
	c, err := New(Config{Host: "github.com", Owner: "example", Include: []string{"*"}})
	if err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(t.TempDir(), "executed")
	t.Setenv("REPORTGEN_FAKE_MARKER", marker)
	c.gh = fakeGHRaw(t, `printf invoked > "$REPORTGEN_FAKE_MARKER"`)
	if _, err := c.Fetch(context.Background(), Request{Resource: Repository, Owner: "example", Repository: "app"}); code(err) != "GH_EXECUTABLE_UNTRUSTED" {
		t.Fatalf("script executable accepted: %s", code(err))
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("script executable ran")
	}
}

func TestDynamicELFExecutableIsRejected(t *testing.T) {
	c, err := New(Config{Host: "github.com", Owner: "example", Include: []string{"*"}})
	if err != nil {
		t.Fatal(err)
	}
	// A minimal synthetic 64-bit ELF contains a PT_INTERP program header.
	data := make([]byte, 128)
	copy(data, []byte{0x7f, 'E', 'L', 'F', 2, 1, 1})
	binary.LittleEndian.PutUint16(data[16:18], 2)
	binary.LittleEndian.PutUint16(data[18:20], 62)
	binary.LittleEndian.PutUint32(data[20:24], 1)
	binary.LittleEndian.PutUint64(data[32:40], 64)
	binary.LittleEndian.PutUint16(data[52:54], 64)
	binary.LittleEndian.PutUint16(data[54:56], 56)
	binary.LittleEndian.PutUint16(data[56:58], 1)
	binary.LittleEndian.PutUint32(data[64:68], 3)
	path := filepath.Join(t.TempDir(), "gh")
	if err := os.WriteFile(path, data, 0o700); err != nil {
		t.Fatal(err)
	}
	c.gh = path
	if _, err := c.Fetch(context.Background(), Request{Resource: Repository, Owner: "example", Repository: "app"}); code(err) != "GH_EXECUTABLE_UNTRUSTED" {
		t.Fatalf("dynamic ELF accepted: %s", code(err))
	}
}

func TestUntrustedHostConfigCannotReachNetwork(t *testing.T) {
	for _, kind := range []string{"writable-directory", "writable-file", "symlink"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			if kind == "writable-directory" {
				var err error
				dir, err = os.MkdirTemp("/tmp", "rg-untrusted-")
				if err != nil {
					t.Fatal(err)
				}
				defer os.RemoveAll(dir)
				if err := os.Chmod(dir, 0o777); err != nil {
					t.Fatal(err)
				}
			}
			hosts := filepath.Join(dir, "hosts.yml")
			if kind == "symlink" {
				target := filepath.Join(t.TempDir(), "hosts")
				if err := os.WriteFile(target, []byte("synthetic"), 0o600); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(target, hosts); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := os.WriteFile(hosts, []byte("synthetic"), 0o600); err != nil {
					t.Fatal(err)
				}
				if kind == "writable-file" {
					if err := os.Chmod(hosts, 0o666); err != nil {
						t.Fatal(err)
					}
				}
			}
			t.Setenv("GH_CONFIG_DIR", dir)
			marker := filepath.Join(t.TempDir(), "network")
			t.Setenv("REPORTGEN_FAKE_MARKER", marker)
			c, err := newTestClient(Config{Host: "github.com", Owner: "example", Include: []string{"*"}})
			if err != nil {
				t.Fatal(err)
			}
			c.gh = fakeGH(t, `printf invoked > "$REPORTGEN_FAKE_MARKER"`)
			if _, err := c.Fetch(context.Background(), Request{Resource: Repository, Owner: "example", Repository: "app"}); code(err) != "GH_ISOLATION_UNAVAILABLE" {
				t.Fatalf("untrusted host path accepted: %s", code(err))
			}
			if _, err := os.Stat(marker); !os.IsNotExist(err) {
				t.Fatal("request ran with untrusted host configuration")
			}
		})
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
	c, err := newTestClient(Config{Host: "github.com", Owner: "example", Include: []string{"app-*"}, Exclude: []string{"app-private"}})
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
	c, err := newTestClient(Config{Host: "GITHUB.COM", Owner: "example", OwnerType: "organization", Include: []string{"*"}, Projects: []int{7}})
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
	c, err := newTestClient(Config{Host: "github.example.com", Owner: "example", Include: []string{"*"}})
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
	c, err := newTestClient(Config{Host: "github.com", Owner: "example", OwnerType: "organization", Projects: []int{7}})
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

func TestLinkHeadersAreCompleteAndBounded(t *testing.T) {
	raw := "HTTP/2.0 200 OK\r\nLink: <https://api.github.com/a>; rel=\"prev\"\r\nLink: <https://api.github.com/b>; rel=\"next\"\r\n\r\n[]"
	response, err := parseResponse(execution{stdout: []byte(raw), exitCode: 0}, false)
	if err != nil || !strings.Contains(response.Headers["Link"], `rel="prev"`) || !strings.Contains(response.Headers["Link"], `rel="next"`) {
		t.Fatal("multiple Link fields were not retained")
	}
	raw = "HTTP/2.0 200 OK\r\nLink: <https://api.github.com/" + strings.Repeat("a", 5000) + ">; rel=\"next\"\r\n\r\n[]"
	if _, err := parseResponse(execution{stdout: []byte(raw), exitCode: 0}, false); code(err) != "GH_RESPONSE_INVALID" {
		t.Fatalf("oversized Link silently dropped: %s", code(err))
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
			c, err := newTestClient(Config{Host: "github.com", Owner: "example", Include: []string{"*"}})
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
	c, err := newTestClient(Config{Host: "github.com", Owner: "example", OwnerType: "organization", Include: []string{"*"}, Projects: []int{7}})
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
	c, err := newTestClient(Config{Host: "github.com", Owner: "example", Include: []string{"*"}, Timeout: 100 * time.Millisecond, MaxStdout: 256, MaxStderr: 256})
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
	c, err := newTestClient(Config{Host: "github.com", Owner: "example", Include: []string{"*"}})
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
			c, err := newTestClient(Config{Host: "GITHUB.COM", Owner: "example", Include: []string{"*"}})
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

func TestCheckSourceClockUsesOnlyValidAuthenticatedResponseEvidence(t *testing.T) {
	const validDate = "Sun, 04 Jan 2026 00:00:00 GMT"
	for _, tc := range []struct {
		name, headers, body string
		wantClock           bool
		wantError           string
	}{
		{"valid", `Date: ` + validDate + `\r\n`, `{"id":42}`, true, ""},
		{"zero age", `Date: ` + validDate + `\r\nAge: 0\r\n`, `{"id":42}`, true, ""},
		{"missing date", ``, `{"id":42}`, false, ""},
		{"duplicate date", `Date: ` + validDate + `\r\nDate: ` + validDate + `\r\n`, `{"id":42}`, false, ""},
		{"invalid date", `Date: yesterday\r\n`, `{"id":42}`, false, ""},
		{"noncanonical date", `Date: Sunday, 04-Jan-26 00:00:00 GMT\r\n`, `{"id":42}`, false, ""},
		{"cached", `Date: ` + validDate + `\r\nAge: 5\r\n`, `{"id":42}`, false, ""},
		{"duplicate age", `Date: ` + validDate + `\r\nAge: 0\r\nAge: 0\r\n`, `{"id":42}`, false, ""},
		{"invalid principal", `Date: ` + validDate + `\r\n`, `{}`, false, "GH_RESPONSE_INVALID"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, err := newTestClient(Config{Host: "github.com", Owner: "example", Include: []string{"*"}})
			if err != nil {
				t.Fatal(err)
			}
			c.gh = fakeGH(t, `printf 'HTTP/2.0 200 OK\r\n`+tc.headers+`\r\n`+tc.body+`'`)
			before := time.Now()
			health, err := c.Check(context.Background())
			after := time.Now()
			if code(err) != tc.wantError || (health.SourceClock != nil) != tc.wantClock {
				t.Fatalf("unexpected clock availability or error: %s", code(err))
			}
			if tc.wantClock && (health.SourceClock.Date.Format(http.TimeFormat) != validDate || health.SourceClock.InvocationStartedAt.Before(before) || health.SourceClock.InvocationFinishedAt.After(after) || health.SourceClock.InvocationFinishedAt.Before(health.SourceClock.InvocationStartedAt) || health.PrincipalID != "42") {
				t.Fatal("clock not bound to the authenticated response and invocation")
			}
		})
	}
}

func TestCheckSourceClockIncludesProcessDelayAndRejectsFailedResponses(t *testing.T) {
	c, err := newTestClient(Config{Host: "github.com", Owner: "example", Include: []string{"*"}})
	if err != nil {
		t.Fatal(err)
	}
	c.gh = fakeGH(t, `printf 'HTTP/2.0 200 OK\r\nDate: Sun, 04 Jan 2026 00:00:00 GMT\r\n\r\n{"id":42}'; sleep 0.2`)
	health, err := c.Check(context.Background())
	if err != nil || health.SourceClock == nil || health.SourceClock.InvocationFinishedAt.Sub(health.SourceClock.InvocationStartedAt) < 150*time.Millisecond {
		t.Fatal("process delay was not included in clock evidence bounds", err)
	}
	for _, status := range []string{"401 Unauthorized", "403 Forbidden", "500 Internal Server Error"} {
		t.Run(status, func(t *testing.T) {
			c.gh = fakeGH(t, `printf 'HTTP/2.0 `+status+`\r\nDate: Sun, 04 Jan 2026 00:00:00 GMT\r\n\r\n{}'; exit 1`)
			health, err := c.Check(context.Background())
			if err == nil || health.SourceClock != nil {
				t.Fatal("failed response supplied source clock evidence", err)
			}
		})
	}
}

func TestResponseClockRejectsReversedLocalTimes(t *testing.T) {
	start := time.Date(2026, 1, 4, 0, 0, 1, 0, time.UTC)
	result, err := parseResponse(execution{
		stdout:  []byte("HTTP/2.0 200 OK\r\nDate: Sun, 04 Jan 2026 00:00:00 GMT\r\n\r\n{}"),
		started: start, finished: start.Add(-time.Second),
	}, false)
	if err != nil || result.responseClock != nil {
		t.Fatal("reversed invocation times supplied clock evidence", err)
	}
}

func TestUnsupportedVersionAndDisabledProjects(t *testing.T) {
	c, err := newTestClient(Config{Host: "github.com", Owner: "example", OwnerType: "organization", Include: []string{"*"}})
	if err != nil {
		t.Fatal(err)
	}
	c.gh = fakeGHRaw(t, `printf 'gh version 2.105.0 (synthetic)\n'`)
	health, err := c.Check(context.Background())
	if code(err) != "GH_UNSUPPORTED_VERSION" || health.Capabilities["gh"] != Unsupported {
		t.Fatalf("version classification: %+v %v", health, err)
	}
	response, err := c.Fetch(context.Background(), Request{Resource: Project, Owner: "example", ProjectNumber: 7})
	if code(err) != "GH_DISABLED" || response.Capability != Disabled {
		t.Fatalf("disabled classification: %+v %v", response, err)
	}
}

func TestUnverifiedCLIVersionCannotRunNetwork(t *testing.T) {
	c, err := newTestClient(Config{Host: "github.com", Owner: "example", Include: []string{"*"}})
	if err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(t.TempDir(), "network")
	t.Setenv("REPORTGEN_FAKE_MARKER", marker)
	c.gh = fakeGHRaw(t, `if [ "$1" = "--version" ]; then printf 'gh version 2.107.0 (synthetic)\n'; else printf invoked > "$REPORTGEN_FAKE_MARKER"; fi`)
	if _, err := c.Fetch(context.Background(), Request{Resource: Repository, Owner: "example", Repository: "app"}); code(err) != "GH_UNSUPPORTED_VERSION" {
		t.Fatalf("unverified version accepted: %s", code(err))
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("unverified CLI ran a network request")
	}
}

func TestVersionAndRequestUseSameExecutable(t *testing.T) {
	c, err := newTestClient(Config{Host: "github.com", Owner: "example", Include: []string{"*"}, Timeout: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	oldPath := filepath.Join(dir, "gh")
	newPath := filepath.Join(dir, "replacement")
	ready := filepath.Join(dir, "ready")
	proceed := filepath.Join(dir, "proceed")
	wrong := filepath.Join(dir, "wrong")
	t.Setenv("REPORTGEN_TEST_READY", ready)
	t.Setenv("REPORTGEN_TEST_PROCEED", proceed)
	t.Setenv("REPORTGEN_TEST_WRONG", wrong)
	old := `#!/bin/sh
if [ "$1" = "--version" ]; then
  printf ready > "$REPORTGEN_TEST_READY"
  while [ ! -f "$REPORTGEN_TEST_PROCEED" ]; do sleep 0.01; done
  printf 'gh version 2.106.1 (synthetic)\n'
else
  printf 'HTTP/2.0 200 OK\r\n\r\n{}'
fi
`
	replacement := `#!/bin/sh
printf wrong > "$REPORTGEN_TEST_WRONG"
printf 'HTTP/2.0 200 OK\r\n\r\n{}'
`
	if err := os.WriteFile(oldPath, []byte(old), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(newPath, []byte(replacement), 0o700); err != nil {
		t.Fatal(err)
	}
	c.gh = oldPath
	result := make(chan error, 1)
	go func() {
		_, err := c.Fetch(context.Background(), Request{Resource: Repository, Owner: "example", Repository: "app"})
		result <- err
	}()
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(ready); err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := os.Stat(ready); err != nil {
		t.Fatal("version process did not start")
	}
	if err := os.Rename(newPath, oldPath); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(proceed, []byte("continue"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := <-result; err != nil {
		t.Fatalf("request failed: %s", code(err))
	}
	if _, err := os.Stat(wrong); !os.IsNotExist(err) {
		t.Fatal("replacement executable handled the request")
	}
}

func TestWritableExecutableIsRejectedBeforeRunning(t *testing.T) {
	c, err := newTestClient(Config{Host: "github.com", Owner: "example", Include: []string{"*"}})
	if err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(t.TempDir(), "executed")
	t.Setenv("REPORTGEN_FAKE_MARKER", marker)
	c.gh = fakeGHRaw(t, `printf invoked > "$REPORTGEN_FAKE_MARKER"`)
	if err := os.Chmod(c.gh, 0o777); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Fetch(context.Background(), Request{Resource: Repository, Owner: "example", Repository: "app"}); code(err) != "GH_EXECUTABLE_UNTRUSTED" {
		t.Fatalf("writable executable accepted: %s", code(err))
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("untrusted executable ran")
	}
}

func TestIssueGraphQLUsesFixedQueryAndSafeVariables(t *testing.T) {
	c, err := newTestClient(Config{Host: "github.com", Owner: "example", Include: []string{"app"}})
	if err != nil {
		t.Fatal(err)
	}
	bodyFile := filepath.Join(t.TempDir(), "body")
	t.Setenv("REPORTGEN_FAKE_BODY", bodyFile)
	c.gh = fakeGH(t, `cat > "$REPORTGEN_FAKE_BODY"; printf 'HTTP/2.0 200 OK\r\n\r\n{"data":{"viewer":{"databaseId":100}}}'`)
	_, err = c.IssueGraphQL(context.Background(), IssueGraphQLRequest{Owner: "example", Repository: "app", After: "cursor+/=", IncludeBody: true})
	if err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(bodyFile)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Query     string         `json:"query"`
		Variables map[string]any `json:"variables"`
	}
	if json.Unmarshal(body, &doc) != nil || doc.Query != issuePageQuery || doc.Variables["after"] != "cursor+/=" || doc.Variables["includeBody"] != true {
		t.Fatal("query or variables changed")
	}
	_, err = c.IssueGraphQL(context.Background(), IssueGraphQLRequest{Owner: "example", Repository: "app", Since: "2026-01-02T00:00:00Z", ExcludeType: true})
	if err != nil {
		t.Fatal(err)
	}
	body, err = os.ReadFile(bodyFile)
	if err != nil || json.Unmarshal(body, &doc) != nil || doc.Query != strings.Replace(issueSincePageQuery, "issueType{id name}", "", 1) || doc.Variables["since"] != "2026-01-02T00:00:00Z" {
		t.Fatal("incremental query or lower bound changed")
	}
	for _, request := range []IssueGraphQLRequest{{Owner: "other", Repository: "app"}, {Owner: "example", Repository: "app", After: "invalid\n"}, {Owner: "example", Repository: "app", Number: 1, IncludeBody: true}, {Owner: "example", Repository: "app", Number: 1, Since: "2026-01-02T00:00:00Z"}, {Owner: "example", Repository: "app", Since: "not-a-date"}, {Owner: "example", Repository: "app", Since: "2026-01-02T03:30:00+03:30"}} {
		if _, err := c.IssueGraphQL(context.Background(), request); code(err) != "GH_SCOPE_DENIED" {
			t.Fatal("invalid query accepted")
		}
	}
}

func TestIssueTypeGraphQLFailuresAreClassifiedWithoutMessages(t *testing.T) {
	raw := `HTTP/2.0 200 OK

{"data":{"viewer":{"databaseId":100}},"errors":[{"type":"FORBIDDEN","path":["repository","issues","nodes",0,"issueType"],"message":"synthetic private detail"}]}`
	response, err := parseResponse(execution{stdout: []byte(strings.ReplaceAll(raw, `\r\n`, "\r\n"))}, true)
	if code(err) != "GH_PARTIAL" || len(response.GraphQLErrors) != 1 || strings.Join(response.GraphQLErrors[0].Path, "/") != "repository/issues/nodes/*/issueType" {
		t.Fatal("issue type permission path not retained safely")
	}
	raw = `HTTP/2.0 200 OK\r\n\r\n{"errors":[{"extensions":{"code":"undefinedField","typeName":"Issue","fieldName":"issueType"}}]}`
	response, err = parseResponse(execution{stdout: []byte(strings.ReplaceAll(raw, `\r\n`, "\r\n"))}, true)
	if err == nil || len(response.GraphQLErrors) != 1 || response.GraphQLErrors[0].Type != "ISSUE_TYPE_UNSUPPORTED" {
		t.Fatal("unsupported issue type was not classified")
	}
}

func TestRepositoryListUsesOnlyConfiguredOwnerAndEndpoint(t *testing.T) {
	for _, tc := range []struct{ ownerType, path, kind string }{{"user", "/users/example/repos?", "owner"}, {"organization", "/orgs/example/repos?", "public"}} {
		c, err := newTestClient(Config{Host: "github.com", Owner: "example", OwnerType: tc.ownerType, Include: []string{"*"}})
		if err != nil {
			t.Fatal(err)
		}
		argsFile := filepath.Join(t.TempDir(), "args")
		t.Setenv("REPORTGEN_FAKE_ARGS", argsFile)
		c.gh = fakeGH(t, `printf '%s\n' "$@" > "$REPORTGEN_FAKE_ARGS"; printf 'HTTP/2.0 200 OK\r\n\r\n[]'`)
		if _, err = c.Fetch(context.Background(), Request{Resource: RepositoryList, Owner: "example", Page: 2}); err != nil {
			t.Fatal(err)
		}
		args, err := os.ReadFile(argsFile)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(args), tc.path) || !strings.Contains(string(args), "type="+tc.kind) || !strings.Contains(string(args), "page=2") {
			t.Fatal("wrong bounded repository-list request")
		}
		if _, err = c.Fetch(context.Background(), Request{Resource: RepositoryList, Owner: "other", Page: 1}); code(err) != "GH_SCOPE_DENIED" {
			t.Fatal("other owner accepted")
		}
	}
}

func TestRepositoryListRejectsFilteredScopeBeforeExecution(t *testing.T) {
	c, err := newTestClient(Config{Host: "github.com", Owner: "example", OwnerType: "organization", Include: []string{"app*"}})
	if err != nil {
		t.Fatal(err)
	}
	c.gh = "unavailable"
	if _, err = c.Fetch(context.Background(), Request{Resource: RepositoryList, Owner: "example", Page: 1}); code(err) != "GH_SCOPE_DENIED" {
		t.Fatal("filtered owner-wide REST request was not denied")
	}
}
