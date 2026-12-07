// Package github provides a bounded, read-only GitHub CLI transport.
package github

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type Resource string

const (
	Repository Resource = "repository"
	Issues     Resource = "issues"
	Pulls      Resource = "pulls"
	Project    Resource = "project"
)

type Capability string

const (
	Supported        Capability = "supported"
	Unsupported      Capability = "unsupported"
	PermissionDenied Capability = "permission_denied"
	Disabled         Capability = "disabled"
	Unknown          Capability = "unknown"
)

// Config is a fixed permission boundary, not an arbitrary command interface.
type Config struct {
	Host, Owner, OwnerType string
	Include, Exclude       []string
	Projects               []int
	Timeout                time.Duration
	MaxStdout, MaxStderr   int
}

type Request struct {
	Resource      Resource
	Owner         string
	Repository    string
	ProjectNumber int
	Page          int
	ETag          string
}

type GraphQLError struct {
	Type string   `json:"type"`
	Path []string `json:"path,omitempty"`
}

// Response data is untrusted source data for internal consumers; it is never
// written to stdout or logs by this package. Error messages are not retained.
type Response struct {
	Status         int
	ExitCode       int
	Duration       time.Duration
	Body           []byte
	Headers        map[string]string
	Capability     Capability
	Retryable      bool
	RetryAfter     time.Duration
	RateLimitReset *time.Time
	Partial        bool
	GraphQLErrors  []GraphQLError
}

type Error struct {
	Code string
}

func (e *Error) Error() string { return e.Code }

type Client struct {
	config Config
	gh     string
}

var ownerName = regexp.MustCompile(`(?i)^[a-z0-9](?:[a-z0-9-]{0,37}[a-z0-9])?$`)
var repoName = regexp.MustCompile(`(?i)^[a-z0-9._-]{1,100}$`)
var hostPart = regexp.MustCompile(`(?i)^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)
var patternChars = regexp.MustCompile(`(?i)^[a-z0-9*?._\[\]-]{1,100}$`)

func validHost(host string) bool {
	if len(host) == 0 || len(host) > 253 {
		return false
	}
	for _, part := range strings.Split(host, ".") {
		if !hostPart.MatchString(part) {
			return false
		}
	}
	return true
}

func New(c Config) (*Client, error) {
	if !validHost(c.Host) || !ownerName.MatchString(c.Owner) || (c.OwnerType != "" && c.OwnerType != "user" && c.OwnerType != "organization") {
		return nil, &Error{Code: "GH_SCOPE_INVALID"}
	}
	c.Host = strings.ToLower(c.Host)
	if len(c.Include) > 1000 || len(c.Exclude) > 1000 || len(c.Projects) > 1000 {
		return nil, &Error{Code: "GH_SCOPE_INVALID"}
	}
	for _, p := range append(append([]string(nil), c.Include...), c.Exclude...) {
		if !patternChars.MatchString(p) {
			return nil, &Error{Code: "GH_SCOPE_INVALID"}
		}
		if _, err := path.Match(strings.ToLower(p), "sample"); err != nil {
			return nil, &Error{Code: "GH_SCOPE_INVALID"}
		}
	}
	seen := map[int]bool{}
	for _, number := range c.Projects {
		if number <= 0 || seen[number] {
			return nil, &Error{Code: "GH_SCOPE_INVALID"}
		}
		seen[number] = true
	}
	if c.Timeout == 0 {
		c.Timeout = 30 * time.Second
	}
	if c.MaxStdout == 0 {
		c.MaxStdout = 4 << 20
	}
	if c.MaxStderr == 0 {
		c.MaxStderr = 64 << 10
	}
	if c.Timeout < 0 || c.Timeout > 10*time.Minute || c.MaxStdout < 1 || c.MaxStdout > 16<<20 || c.MaxStderr < 1 || c.MaxStderr > 1<<20 {
		return nil, &Error{Code: "GH_SCOPE_INVALID"}
	}
	c.Include = append([]string(nil), c.Include...)
	c.Exclude = append([]string(nil), c.Exclude...)
	c.Projects = append([]int(nil), c.Projects...)
	return &Client{config: c, gh: "gh"}, nil
}

func (c *Client) allowed(owner, repo string) bool {
	if !strings.EqualFold(owner, c.config.Owner) || !repoName.MatchString(repo) || repo == "." || repo == ".." {
		return false
	}
	matches := func(patterns []string) bool {
		for _, pattern := range patterns {
			if ok, _ := path.Match(strings.ToLower(pattern), strings.ToLower(repo)); ok {
				return true
			}
		}
		return false
	}
	return matches(c.config.Include) && !matches(c.config.Exclude)
}

const orgProjectQuery = `query($owner:String!,$number:Int!){organization(login:$owner){projectV2(number:$number){id number}}}`
const userProjectQuery = `query($owner:String!,$number:Int!){user(login:$owner){projectV2(number:$number){id number}}}`

// Absolute endpoints prevent gh's api_host setting from changing the initial
// request target. gh can still follow a server-provided redirect afterwards.
func endpointBase(host string) string {
	if host == "github.com" || strings.HasSuffix(host, ".ghe.com") {
		return "https://api." + host
	}
	return "https://" + host + "/api/v3"
}

func graphqlEndpoint(host string) string {
	if host == "github.com" || strings.HasSuffix(host, ".ghe.com") {
		return "https://api." + host + "/graphql"
	}
	return "https://" + host + "/api/graphql"
}

func (c *Client) Fetch(ctx context.Context, req Request) (Response, error) {
	var args []string
	var input []byte
	graphql := false
	if req.Resource == Project {
		if !strings.EqualFold(req.Owner, c.config.Owner) || c.config.OwnerType == "" || req.Repository != "" || req.Page != 0 || req.ETag != "" {
			return Response{ExitCode: -1, Capability: Unknown}, &Error{Code: "GH_SCOPE_DENIED"}
		}
		if len(c.config.Projects) == 0 {
			return Response{ExitCode: -1, Capability: Disabled}, &Error{Code: "GH_DISABLED"}
		}
		allowed := false
		for _, number := range c.config.Projects {
			if number == req.ProjectNumber {
				allowed = true
				break
			}
		}
		if !allowed {
			return Response{ExitCode: -1, Capability: Unknown}, &Error{Code: "GH_SCOPE_DENIED"}
		}
		query := orgProjectQuery
		if c.config.OwnerType == "user" {
			query = userProjectQuery
		}
		input, _ = json.Marshal(struct {
			Query     string `json:"query"`
			Variables struct {
				Owner  string `json:"owner"`
				Number int    `json:"number"`
			} `json:"variables"`
		}{Query: query, Variables: struct {
			Owner  string `json:"owner"`
			Number int    `json:"number"`
		}{Owner: c.config.Owner, Number: req.ProjectNumber}})
		args = []string{"api", graphqlEndpoint(c.config.Host), "--hostname", c.config.Host, "--method", "POST", "--include", "--header", "Content-Type: application/json", "--input", "-"}
		graphql = true
	} else {
		if !c.allowed(req.Owner, req.Repository) || req.ProjectNumber != 0 || req.Page < 0 || req.Page > 1000000 {
			return Response{ExitCode: -1, Capability: Unknown}, &Error{Code: "GH_SCOPE_DENIED"}
		}
		endpoint := endpointBase(c.config.Host) + "/repos/" + req.Owner + "/" + req.Repository
		switch req.Resource {
		case Repository:
			if req.Page != 0 {
				return Response{ExitCode: -1, Capability: Unknown}, &Error{Code: "GH_SCOPE_DENIED"}
			}
		case Issues:
			endpoint += "/issues"
		case Pulls:
			endpoint += "/pulls"
		default:
			return Response{ExitCode: -1, Capability: Unknown}, &Error{Code: "GH_SCOPE_DENIED"}
		}
		if req.Resource == Issues || req.Resource == Pulls {
			page := req.Page
			if page == 0 {
				page = 1
			}
			q := url.Values{"per_page": {"100"}, "page": {strconv.Itoa(page)}, "state": {"all"}}
			endpoint += "?" + q.Encode()
		}
		args = []string{"api", endpoint, "--hostname", c.config.Host, "--method", "GET", "--include"}
		if req.ETag != "" {
			if len(req.ETag) > 512 || strings.ContainsAny(req.ETag, "\r\n\x00") {
				return Response{ExitCode: -1, Capability: Unknown}, &Error{Code: "GH_SCOPE_DENIED"}
			}
			args = append(args, "--header", "If-None-Match: "+req.ETag)
		}
	}
	return c.requestInput(ctx, args, graphql, input)
}

type boundedWriter struct {
	buffer   bytes.Buffer
	limit    int
	exceeded bool
	cancel   context.CancelFunc
	discard  bool
}

func (w *boundedWriter) Write(p []byte) (int, error) {
	remaining := w.limit - w.buffer.Len()
	if len(p) > remaining {
		w.exceeded = true
		w.cancel()
		return 0, errors.New("output limit exceeded")
	}
	if w.discard {
		// Count discarded stderr without retaining potentially sensitive bytes.
		_, _ = w.buffer.Write(make([]byte, len(p)))
		return len(p), nil
	}
	return w.buffer.Write(p)
}

type execution struct {
	stdout   []byte
	exitCode int
	duration time.Duration
}

func (c *Client) run(ctx context.Context, args ...string) (execution, error) {
	return c.runInput(ctx, nil, args...)
}

func (c *Client) runInput(ctx context.Context, input []byte, args ...string) (execution, error) {
	start := time.Now()
	runCtx, cancel := context.WithTimeout(ctx, c.config.Timeout)
	defer cancel()
	stdout := &boundedWriter{limit: c.config.MaxStdout, cancel: cancel}
	stderr := &boundedWriter{limit: c.config.MaxStderr, cancel: cancel, discard: true}
	cmd := exec.CommandContext(runCtx, c.gh, args...)
	if input != nil {
		cmd.Stdin = bytes.NewReader(input)
	}
	cmd.Env = append(os.Environ(), "GH_PROMPT_DISABLED=1", "GH_NO_UPDATE_NOTIFIER=1", "GH_NO_EXTENSION_UPDATE_NOTIFIER=1", "GH_DEBUG=", "GH_FORCE_TTY=", "GH_TELEMETRY=0", "NO_COLOR=1", "TERM=dumb")
	cmd.Stdout, cmd.Stderr = stdout, stderr
	cmd.WaitDelay = 2 * time.Second
	err := cmd.Run()
	result := execution{stdout: stdout.buffer.Bytes(), exitCode: -1, duration: time.Since(start)}
	if cmd.ProcessState != nil {
		result.exitCode = cmd.ProcessState.ExitCode()
	}
	if stdout.exceeded || stderr.exceeded {
		return result, &Error{Code: "GH_OUTPUT_LIMIT"}
	}
	if errors.Is(ctx.Err(), context.Canceled) {
		return result, &Error{Code: "CANCELED"}
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(runCtx.Err(), context.DeadlineExceeded) {
		return result, &Error{Code: "GH_TIMEOUT"}
	}
	var execErr *exec.Error
	if errors.Is(err, os.ErrNotExist) || errors.As(err, &execErr) && errors.Is(execErr.Err, exec.ErrNotFound) {
		return result, &Error{Code: "GH_NOT_FOUND"}
	}
	if err != nil {
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			return result, &Error{Code: "GH_REQUEST_FAILED"}
		}
	}
	return result, nil
}

func (c *Client) request(ctx context.Context, args []string, graphql bool) (Response, error) {
	return c.requestInput(ctx, args, graphql, nil)
}

func (c *Client) requestInput(ctx context.Context, args []string, graphql bool, input []byte) (Response, error) {
	execResult, err := c.runInput(ctx, input, args...)
	result := Response{ExitCode: execResult.exitCode, Duration: execResult.duration, Capability: Unknown}
	if err != nil {
		var typed *Error
		if errors.As(err, &typed) && typed.Code == "GH_TIMEOUT" {
			result.Retryable = true
		}
		return result, err
	}
	return parseResponse(execResult, graphql)
}

func parseResponse(execResult execution, graphql bool) (Response, error) {
	result := Response{ExitCode: execResult.exitCode, Duration: execResult.duration, Capability: Unknown}
	parsed, err := http.ReadResponse(bufio.NewReader(bytes.NewReader(execResult.stdout)), &http.Request{Method: "GET"})
	if err != nil {
		if result.ExitCode == 4 {
			return result, &Error{Code: "GH_AUTH_REQUIRED"}
		}
		if result.ExitCode != 0 {
			return result, &Error{Code: "GH_REQUEST_FAILED"}
		}
		return result, &Error{Code: "GH_RESPONSE_INVALID"}
	}
	defer parsed.Body.Close()
	result.Status = parsed.StatusCode
	result.Headers = map[string]string{}
	for _, key := range []string{"ETag", "Link", "Retry-After", "X-RateLimit-Remaining", "X-RateLimit-Reset", "X-RateLimit-Resource"} {
		if value := parsed.Header.Get(key); value != "" && len(value) <= 4096 && !strings.ContainsAny(value, "\r\n\x00") {
			result.Headers[key] = value
		}
	}
	if value := result.Headers["Retry-After"]; value != "" {
		if seconds, err := strconv.ParseInt(value, 10, 32); err == nil && seconds >= 0 {
			result.RetryAfter = time.Duration(seconds) * time.Second
		} else if until, err := http.ParseTime(value); err == nil {
			if duration := time.Until(until); duration > 0 {
				result.RetryAfter = duration
			}
		}
	}
	if value := result.Headers["X-RateLimit-Reset"]; value != "" {
		if seconds, err := strconv.ParseInt(value, 10, 64); err == nil && seconds > 0 {
			reset := time.Unix(seconds, 0).UTC()
			result.RateLimitReset = &reset
		}
	}
	body, err := io.ReadAll(parsed.Body)
	if err != nil {
		return result, &Error{Code: "GH_RESPONSE_INVALID"}
	}
	if result.Status == http.StatusNotModified {
		if result.ExitCode == 4 {
			return result, &Error{Code: "GH_AUTH_REQUIRED"}
		}
		if result.ExitCode != 0 && result.ExitCode != 1 {
			return result, &Error{Code: "GH_REQUEST_FAILED"}
		}
		result.Capability = Supported
		return result, nil
	}
	switch {
	case result.Status == http.StatusUnauthorized:
		return result, &Error{Code: "GH_AUTH_REQUIRED"}
	case result.Status == http.StatusForbidden:
		if result.Headers["X-RateLimit-Remaining"] == "0" || result.Headers["Retry-After"] != "" || secondaryRateLimit(body) {
			result.Retryable = true
			return result, &Error{Code: "GH_RATE_LIMITED"}
		}
		result.Capability = PermissionDenied
		return result, &Error{Code: "GH_PERMISSION_DENIED"}
	case result.Status == http.StatusTooManyRequests:
		result.Retryable = true
		return result, &Error{Code: "GH_RATE_LIMITED"}
	case result.Status >= 500:
		result.Retryable = true
		return result, &Error{Code: "GH_REQUEST_FAILED"}
	case result.Status < 200 || result.Status >= 300:
		return result, &Error{Code: "GH_REQUEST_FAILED"}
	}
	if result.ExitCode != 0 && !graphql {
		return result, &Error{Code: "GH_REQUEST_FAILED"}
	}
	if !json.Valid(body) {
		return result, &Error{Code: "GH_RESPONSE_INVALID"}
	}
	if graphql {
		var envelope struct {
			Data   json.RawMessage `json:"data"`
			Errors []struct {
				Type string `json:"type"`
				Path []any  `json:"path"`
			} `json:"errors"`
		}
		if err := json.Unmarshal(body, &envelope); err != nil || (len(envelope.Data) == 0 && len(envelope.Errors) == 0) {
			return result, &Error{Code: "GH_RESPONSE_INVALID"}
		}
		result.Body = append([]byte(nil), envelope.Data...)
		for _, problem := range envelope.Errors {
			kind := "UNKNOWN"
			switch problem.Type {
			case "FORBIDDEN", "NOT_FOUND", "RATE_LIMITED", "UNPROCESSABLE":
				kind = problem.Type
			}
			result.GraphQLErrors = append(result.GraphQLErrors, GraphQLError{Type: kind, Path: safeGraphQLPath(problem.Path)})
			if kind == "FORBIDDEN" {
				result.Capability = PermissionDenied
			}
			if kind == "RATE_LIMITED" {
				result.Retryable = true
			}
		}
		if len(result.GraphQLErrors) > 0 {
			result.Partial = hasGraphQLData(result.Body)
			if result.Partial {
				return result, &Error{Code: "GH_PARTIAL"}
			}
			for _, problem := range result.GraphQLErrors {
				switch problem.Type {
				case "FORBIDDEN":
					result.Capability = PermissionDenied
					return result, &Error{Code: "GH_PERMISSION_DENIED"}
				case "RATE_LIMITED":
					result.Retryable = true
					return result, &Error{Code: "GH_RATE_LIMITED"}
				}
			}
			return result, &Error{Code: "GH_REQUEST_FAILED"}
		}
		if result.ExitCode != 0 {
			return result, &Error{Code: "GH_REQUEST_FAILED"}
		}
	} else {
		result.Body = append([]byte(nil), body...)
	}
	result.Capability = Supported
	return result, nil
}

func hasGraphQLData(raw []byte) bool {
	var value any
	if json.Unmarshal(raw, &value) != nil {
		return false
	}
	var useful func(any) bool
	useful = func(v any) bool {
		switch x := v.(type) {
		case nil:
			return false
		case map[string]any:
			for _, child := range x {
				if useful(child) {
					return true
				}
			}
			return false
		case []any:
			for _, child := range x {
				if useful(child) {
					return true
				}
			}
			return false
		default:
			return true
		}
	}
	return useful(value)
}

func safeGraphQLPath(path []any) []string {
	if len(path) > 16 {
		return nil
	}
	result := make([]string, 0, len(path))
	for _, value := range path {
		name, ok := value.(string)
		if !ok {
			return nil
		}
		switch name {
		case "organization", "user", "projectV2", "id", "number":
			result = append(result, name)
		default:
			return nil
		}
	}
	return result
}

func secondaryRateLimit(body []byte) bool {
	var response struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(body, &response) != nil {
		return false
	}
	message := strings.ToLower(response.Message)
	return strings.Contains(message, "secondary rate limit") || strings.Contains(message, "api rate limit exceeded")
}

type Health struct {
	Version      string
	PrincipalID  string
	Capabilities map[string]Capability
}

var ghVersion = regexp.MustCompile(`^gh version ([0-9]+)\.([0-9]+)\.([0-9]+)(?:\s|$)`)

// ProbeVersion checks the local CLI independently of workspace configuration.
func ProbeVersion(ctx context.Context) (Health, error) {
	c := &Client{gh: "gh", config: Config{Timeout: 30 * time.Second, MaxStdout: 4 << 20, MaxStderr: 64 << 10}}
	return c.ProbeVersion(ctx)
}

// ProbeVersion verifies the installed CLI without contacting GitHub or changing authentication.
func (c *Client) ProbeVersion(ctx context.Context) (Health, error) {
	h := Health{Capabilities: map[string]Capability{"gh": Unknown, "authentication": Unknown}}
	version, err := c.run(ctx, "--version")
	if err != nil {
		return h, err
	}
	match := ghVersion.FindSubmatch(version.stdout)
	if version.exitCode != 0 || match == nil {
		return h, &Error{Code: "GH_RESPONSE_INVALID"}
	}
	major, e1 := strconv.Atoi(string(match[1]))
	minor, e2 := strconv.Atoi(string(match[2]))
	patch, e3 := strconv.Atoi(string(match[3]))
	if e1 != nil || e2 != nil || e3 != nil {
		return h, &Error{Code: "GH_RESPONSE_INVALID"}
	}
	if major != 2 || minor < 106 || minor == 106 && patch < 1 {
		h.Capabilities["gh"] = Unsupported
		return h, &Error{Code: "GH_UNSUPPORTED_VERSION"}
	}
	h.Version = fmt.Sprintf("%d.%d.%d", major, minor, patch)
	h.Capabilities["gh"] = Supported
	return h, nil
}

// Check verifies the CLI and active principal without extracting credentials.
func (c *Client) Check(ctx context.Context) (Health, error) {
	h := Health{Capabilities: map[string]Capability{"gh": Unknown, "authentication": Unknown, "repository": Unknown, "projects": Unknown, "issue_types": Unknown, "sub_issues": Unknown, "dependencies": Unknown, "iterations": Unknown, "timeline": Unknown, "conditional_requests": Unknown}}
	version, err := c.run(ctx, "--version")
	if err != nil {
		return h, err
	}
	match := ghVersion.FindSubmatch(version.stdout)
	if version.exitCode != 0 || match == nil {
		return h, &Error{Code: "GH_RESPONSE_INVALID"}
	}
	major, err1 := strconv.Atoi(string(match[1]))
	minor, err2 := strconv.Atoi(string(match[2]))
	patch, err3 := strconv.Atoi(string(match[3]))
	if err1 != nil || err2 != nil || err3 != nil {
		return h, &Error{Code: "GH_RESPONSE_INVALID"}
	}
	if major != 2 || minor < 106 || minor == 106 && patch < 1 {
		h.Capabilities["gh"] = Unsupported
		return h, &Error{Code: "GH_UNSUPPORTED_VERSION"}
	}
	h.Version = fmt.Sprintf("%d.%d.%d", major, minor, patch)
	h.Capabilities["gh"] = Supported
	viewer, err := c.request(ctx, []string{"api", endpointBase(c.config.Host) + "/user", "--hostname", c.config.Host, "--method", "GET", "--include"}, false)
	if err != nil {
		return h, err
	}
	var identity struct {
		ID json.Number `json:"id"`
	}
	if json.Unmarshal(viewer.Body, &identity) != nil || identity.ID == "" {
		return h, &Error{Code: "GH_RESPONSE_INVALID"}
	}
	if id, err := strconv.ParseUint(string(identity.ID), 10, 64); err != nil || id == 0 {
		return h, &Error{Code: "GH_RESPONSE_INVALID"}
	}
	h.Capabilities["authentication"] = Supported
	h.PrincipalID = string(identity.ID)
	if len(c.config.Projects) == 0 {
		h.Capabilities["projects"] = Disabled
	}
	return h, nil
}
