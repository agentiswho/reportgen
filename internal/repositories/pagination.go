// Package repositories discovers repository identities within a workspace scope.
package repositories

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/agentiswho/reportgen/internal/github"
)

type Scope struct {
	Host, Owner, OwnerType, OwnerID string
	Include, Exclude                []string
}
type Error struct{ Code string }

func (e *Error) Error() string { return e.Code }
func fail(code string) error   { return &Error{Code: code} }
func validScope(scope Scope) bool {
	if scope.OwnerType != "organization" && scope.OwnerType != "user" {
		return false
	}
	if scope.OwnerID == "" || scope.OwnerID[0] == '0' {
		return false
	}
	if _, err := strconv.ParseUint(scope.OwnerID, 10, 63); err != nil {
		return false
	}
	_, err := github.New(github.Config{Host: scope.Host, Owner: scope.Owner, OwnerType: scope.OwnerType, Include: scope.Include, Exclude: scope.Exclude})
	return err == nil
}

// nextPage validates source pagination metadata and never follows a Link URL.
func nextPage(header string, scope Scope, page int) (int, error) {
	if !validScope(scope) || page < 1 || page > 10000 {
		return 0, fail("SCOPE_INVALID")
	}
	if header == "" {
		return 0, nil
	}
	var next, last int
	for _, part := range strings.Split(header, ",") {
		part = strings.TrimSpace(part)
		close := strings.IndexByte(part, '>')
		if len(part) < 3 || part[0] != '<' || close < 2 {
			return 0, fail("SOURCE_INCOMPLETE")
		}
		var relations []string
		for _, attr := range strings.Split(part[close+1:], ";") {
			a := strings.TrimSpace(attr)
			if strings.HasPrefix(a, "rel=") {
				if relations != nil {
					return 0, fail("SOURCE_INCOMPLETE")
				}
				relations = strings.Fields(strings.Trim(strings.TrimPrefix(a, "rel="), `"`))
			}
		}
		if len(relations) == 0 {
			return 0, fail("SOURCE_INCOMPLETE")
		}
		u, err := url.Parse(part[1:close])
		if err != nil || u.Scheme != "https" || u.User != nil || u.Fragment != "" || u.Port() != "" {
			return 0, fail("SOURCE_INCOMPLETE")
		}
		host, prefix := "api."+strings.ToLower(scope.Host), ""
		if !strings.EqualFold(scope.Host, "github.com") && !strings.HasSuffix(strings.ToLower(scope.Host), ".ghe.com") {
			host, prefix = strings.ToLower(scope.Host), "/api/v3"
		}
		ownerPath, numericPath, kind := fmt.Sprintf("%s/users/%s/repos", prefix, scope.Owner), fmt.Sprintf("%s/user/%s/repos", prefix, scope.OwnerID), "owner"
		if scope.OwnerType == "organization" {
			ownerPath = fmt.Sprintf("%s/orgs/%s/repos", prefix, scope.Owner)
			numericPath = fmt.Sprintf("%s/organizations/%s/repos", prefix, scope.OwnerID)
			kind = "public"
		}
		if !strings.EqualFold(u.Hostname(), host) || !strings.EqualFold(u.EscapedPath(), ownerPath) && u.EscapedPath() != numericPath {
			return 0, fail("SOURCE_INCOMPLETE")
		}
		values, err := url.ParseQuery(u.RawQuery)
		if err != nil || len(values) != 5 || values.Get("per_page") != "100" || values.Get("sort") != "full_name" || values.Get("direction") != "asc" || values.Get("type") != kind {
			return 0, fail("SOURCE_INCOMPLETE")
		}
		for _, key := range []string{"page", "per_page", "sort", "direction", "type"} {
			if len(values[key]) != 1 {
				return 0, fail("SOURCE_INCOMPLETE")
			}
		}
		number, err := strconv.Atoi(values.Get("page"))
		if err != nil || number < 1 || number > 10000 {
			return 0, fail("SOURCE_INCOMPLETE")
		}
		for _, rel := range relations {
			switch rel {
			case "next":
				if next != 0 || number != page+1 {
					return 0, fail("SOURCE_INCOMPLETE")
				}
				next = number
			case "last":
				if last != 0 {
					return 0, fail("SOURCE_INCOMPLETE")
				}
				last = number
			case "prev", "first":
			default:
				return 0, fail("SOURCE_INCOMPLETE")
			}
		}
	}
	if last != 0 && (last < page || next == 0 && last > page || next != 0 && last < next) {
		return 0, fail("SOURCE_INCOMPLETE")
	}
	return next, nil
}
