package github

import (
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// conditionalKey identifies a fixed REST request and source scope. The caller
// must independently authenticate the principal and repository before using a
// cache; a digest is an index, not proof of authenticity or authorization.
func (c *Client) conditionalKey(workspaceID, principal, repositoryID string, req Request) ([sha256.Size]byte, error) {
	if c == nil || !conditionalWorkspaceID(workspaceID) || !conditionalNumericID(principal) || !conditionalNumericID(repositoryID) || !c.allowed(req.Owner, req.Repository) || req.ProjectNumber != 0 || req.Page < 0 || req.Page > 1000000 || len(req.After) > 2048 || !utf8.ValidString(req.After) || strings.IndexFunc(req.After, unicode.IsControl) >= 0 || !validConditionalValidators(req) {
		return [sha256.Size]byte{}, &Error{Code: "GH_SCOPE_DENIED"}
	}
	page := req.Page
	switch req.Resource {
	case Repository:
		if page != 0 || req.After != "" {
			return [sha256.Size]byte{}, &Error{Code: "GH_SCOPE_DENIED"}
		}
	case Issues, Pulls:
		if req.After != "" && (req.Resource != Issues || page < 2) {
			return [sha256.Size]byte{}, &Error{Code: "GH_SCOPE_DENIED"}
		}
		if page == 0 {
			page = 1
		}
	default:
		return [sha256.Size]byte{}, &Error{Code: "GH_SCOPE_DENIED"}
	}
	// These fixed fields describe the exact default request contract of the
	// pinned gh executable. Conditional validator values are not part of the
	// representation and are intentionally excluded.
	key := struct {
		Version, WorkspaceID, Host, Principal, RepositoryID, Owner, Repository, Resource string
		Method, Accept, APIVersion, CLI, After, OwnerType                                string
		Page                                                                             int
		Include, Exclude                                                                 []string
	}{"1", workspaceID, c.config.Host, principal, repositoryID, strings.ToLower(req.Owner), strings.ToLower(req.Repository), string(req.Resource), "GET", "gh-default", "unspecified", "gh-2.106.1", req.After, c.config.OwnerType, page, c.config.Include, c.config.Exclude}
	encoded, err := json.Marshal(key)
	if err != nil {
		return [sha256.Size]byte{}, &Error{Code: "GH_RESPONSE_INVALID"}
	}
	return sha256.Sum256(encoded), nil
}

func conditionalWorkspaceID(value string) bool {
	if len(value) != 32 {
		return false
	}
	for _, c := range value {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

func validConditionalValidators(req Request) bool {
	if req.ETag != "" && req.ModifiedSince != "" {
		return false
	}
	if len(req.ETag) > 512 || strings.ContainsAny(req.ETag, "\r\n\x00") {
		return false
	}
	if req.ModifiedSince != "" {
		parsed, err := time.Parse(http.TimeFormat, req.ModifiedSince)
		if err != nil || parsed.UTC().Format(http.TimeFormat) != req.ModifiedSince {
			return false
		}
	}
	return true
}

func conditionalNumericID(value string) bool {
	if value == "" || len(value) > 19 || value[0] == '0' {
		return false
	}
	_, err := strconv.ParseUint(value, 10, 63)
	return err == nil
}
