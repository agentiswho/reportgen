package github

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// conditionalEntry is retained input, not proof of source identity or current
// permission. Only a trusted, policy-authorized adapter may supply it, and it
// must verify the source principal, scope and content before persistence/use.
type conditionalEntry struct {
	Key            [sha256.Size]byte
	ETag, Modified string
	Link           string
	Body           []byte
	Digest         [sha256.Size]byte
}

type conditionalResult struct {
	Response Response
	// Attempts retains source evidence even when a later attempt fails.
	// Callers must inspect it on both success and error.
	Attempts       []Response
	OriginalStatus int
	NotModified    bool
	Refetched      bool
	Candidate      *conditionalEntry
}

type conditionalVerify func(Response) error
type conditionalFetch func(context.Context, Request) (Response, error)

func copyConditionalResponse(response Response) Response {
	response.Body = bytes.Clone(response.Body)
	if response.RateLimitReset != nil {
		reset := *response.RateLimitReset
		response.RateLimitReset = &reset
	}
	if response.Headers != nil {
		headers := make(map[string]string, len(response.Headers))
		for key, value := range response.Headers {
			headers[key] = value
		}
		response.Headers = headers
	}
	return response
}

func conditionalAttempt(response Response) Response {
	// Retain only operational evidence, never unverified source content.
	evidence := Response{Status: response.Status, ExitCode: response.ExitCode, Duration: response.Duration, Capability: Unknown, Retryable: response.Retryable, RetryAfter: response.RetryAfter, Partial: response.Partial, Headers: map[string]string{}}
	switch response.Capability {
	case Supported, Unsupported, PermissionDenied, Disabled, Unknown:
		evidence.Capability = response.Capability
	}
	for _, key := range []string{"Retry-After", "X-RateLimit-Remaining", "X-RateLimit-Reset"} {
		value := response.Headers[key]
		if value == "" || len(value) > 20 {
			continue
		}
		if number, err := strconv.ParseUint(value, 10, 63); err == nil && strconv.FormatUint(number, 10) == value {
			evidence.Headers[key] = value
		}
	}
	if value := response.Headers["Retry-After"]; len(value) == len(http.TimeFormat) {
		if parsed, err := time.Parse(http.TimeFormat, value); err == nil && parsed.UTC().Format(http.TimeFormat) == value {
			evidence.Headers["Retry-After"] = value
		}
	}
	switch resource := response.Headers["X-RateLimit-Resource"]; resource {
	case "core", "search", "graphql", "integration_manifest", "source_import", "code_scanning_upload", "actions_runner_registration", "scim", "dependency_snapshots", "code_search":
		evidence.Headers["X-RateLimit-Resource"] = resource
	}
	if response.RateLimitReset != nil {
		reset := *response.RateLimitReset
		evidence.RateLimitReset = &reset
	}
	return evidence
}

func conditionalDigest(entry conditionalEntry) [sha256.Size]byte {
	h := sha256.New()
	_, _ = h.Write(entry.Key[:])
	for _, value := range [][]byte{[]byte(entry.ETag), []byte(entry.Modified), []byte(entry.Link), entry.Body} {
		var size [8]byte
		binary.BigEndian.PutUint64(size[:], uint64(len(value)))
		_, _ = h.Write(size[:])
		_, _ = h.Write(value)
	}
	var result [sha256.Size]byte
	copy(result[:], h.Sum(nil))
	return result
}

func validCacheETag(value string) bool {
	if len(value) > 512 {
		return false
	}
	if strings.HasPrefix(value, "W/") {
		value = value[2:]
	}
	if len(value) < 2 || value[0] != '"' || value[len(value)-1] != '"' {
		return false
	}
	for _, b := range []byte(value[1 : len(value)-1]) {
		if b < 0x21 || b == '"' || b > 0x7e {
			return false
		}
	}
	return true
}

func validConditionalEntry(entry conditionalEntry, key [sha256.Size]byte, limit int) bool {
	if entry.Key != key || len(entry.Body) == 0 || len(entry.Body) > limit || len(entry.Link) > 4096 || !utf8.ValidString(entry.Link) || strings.ContainsAny(entry.Link, "\r\n\x00") || !json.Valid(entry.Body) || !validJSONUnicode(entry.Body) || entry.ETag == "" && entry.Modified == "" {
		return false
	}
	if entry.ETag != "" && !validCacheETag(entry.ETag) {
		return false
	}
	if entry.Modified != "" && !validConditionalValidators(Request{ModifiedSince: entry.Modified}) {
		return false
	}
	return entry.Digest == conditionalDigest(entry)
}

// conditionalRead never treats 304 as an empty result. It retries once without
// validators when a matching verified entry is absent. A fresh candidate is
// returned only after verify accepts the response; persistence is the caller's
// responsibility and must honor its disclosure and retention policy.
func (c *Client) conditionalRead(ctx context.Context, workspaceID, principal, repositoryID string, req Request, cached *conditionalEntry, verify conditionalVerify, fetch conditionalFetch) (conditionalResult, error) {
	if verify == nil || fetch == nil {
		return conditionalResult{}, &Error{Code: "GH_SCOPE_DENIED"}
	}
	key, err := c.conditionalKey(workspaceID, principal, repositoryID, req)
	if err != nil {
		return conditionalResult{}, err
	}
	if err = ctx.Err(); err != nil {
		return conditionalResult{}, err
	}
	limit := c.config.MaxStdout
	var entry conditionalEntry
	valid := false
	if cached != nil && len(cached.Body) <= limit {
		entry = *cached
		entry.Body = bytes.Clone(cached.Body)
		valid = validConditionalEntry(entry, key, limit)
		if valid {
			candidate := Response{Status: 200, Capability: Supported, Body: bytes.Clone(entry.Body), Headers: map[string]string{"ETag": entry.ETag, "Last-Modified": entry.Modified, "Link": entry.Link}}
			valid = verify(candidate) == nil
		}
	}
	if valid && req.ETag == "" && req.ModifiedSince == "" && entry.ETag != "" && !strings.HasPrefix(entry.ETag, "W/") {
		req.ETag = entry.ETag
	}
	response, err := fetch(ctx, req)
	result := conditionalResult{Attempts: []Response{conditionalAttempt(response)}}
	if err != nil {
		return result, err
	}
	if err = ctx.Err(); err != nil {
		return result, err
	}
	refetched := false
	if response.Status == 304 {
		if response.ExitCode != 0 && response.ExitCode != 1 || response.Partial || len(response.GraphQLErrors) != 0 {
			return result, &Error{Code: "GH_RESPONSE_INVALID"}
		}
		// A second-granularity date or weak entity tag cannot establish that
		// these exact bytes remain current after multiple changes.
		matches := valid && req.ETag != "" && !strings.HasPrefix(req.ETag, "W/") && req.ETag == entry.ETag && response.Headers["ETag"] == req.ETag
		// A 304 need not contain Link. On paginated resources its absence is
		// ambiguous, so a full response is required to establish page links.
		link := response.Headers["Link"]
		if (req.Resource == Issues || req.Resource == Pulls) && (link == "" || len(link) > 4096 || !utf8.ValidString(link) || strings.ContainsAny(link, "\r\n\x00")) {
			matches = false
		}
		if matches {
			reused := copyConditionalResponse(response)
			reused.Status = 200 // normalized body-bearing response; OriginalStatus preserves 304
			reused.Body = bytes.Clone(entry.Body)
			if err := verify(copyConditionalResponse(reused)); err != nil {
				return result, &Error{Code: "GH_RESPONSE_INVALID"}
			}
			result.Response, result.OriginalStatus, result.NotModified = reused, 304, true
			return result, nil
		}
		if response.RetryAfter > 0 || response.Headers["Retry-After"] != "" || response.Headers["X-RateLimit-Remaining"] == "0" || response.Retryable {
			return result, &Error{Code: "GH_RATE_LIMITED"}
		}
		req.ETag, req.ModifiedSince = "", ""
		refetched = true
		result.Refetched = true
		response, err = fetch(ctx, req)
		result.Attempts = append(result.Attempts, conditionalAttempt(response))
		if err != nil {
			return result, err
		}
		if err = ctx.Err(); err != nil {
			return result, err
		}
	}
	if response.Status != 200 || response.ExitCode != 0 || response.Partial || len(response.GraphQLErrors) != 0 || len(response.Body) == 0 || len(response.Body) > limit || !json.Valid(response.Body) || !validJSONUnicode(response.Body) || verify(copyConditionalResponse(response)) != nil {
		return result, &Error{Code: "GH_RESPONSE_INVALID"}
	}
	result.Response, result.OriginalStatus, result.Refetched = response, 200, refetched
	entry = conditionalEntry{Key: key, ETag: response.Headers["ETag"], Modified: response.Headers["Last-Modified"], Link: response.Headers["Link"], Body: bytes.Clone(response.Body)}
	entry.Digest = conditionalDigest(entry)
	if validConditionalEntry(entry, key, limit) {
		result.Candidate = &entry
	}
	return result, nil
}
