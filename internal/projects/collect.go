// Package projects collects explicitly scoped GitHub Project schemas.
package projects

import (
	"context"
	"encoding/json"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/agentiswho/reportgen/internal/github"
)

type Source interface {
	Host() string
	ProjectSchemaGraphQL(context.Context, github.ProjectSchemaRequest) (github.Response, error)
}
type Scope struct {
	Host, Owner, OwnerType string
	Number                 int
}
type Option struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Color       string `json:"color"`
	Description string `json:"description"`
}

// OptionOrder records the order observed in one GraphQL response. It does not
// claim a stable GitHub UI order. Nil means the source order is unavailable.
type OptionOrder struct {
	Source string   `json:"source"`
	IDs    []string `json:"ids"`
}
type Iteration struct {
	ID           string `json:"id"`
	Title        string `json:"title"`
	Start        string `json:"start_date"`
	EndExclusive string `json:"end_exclusive"`
	Duration     int    `json:"duration_days"`
	Completed    bool   `json:"completed"`
}
type IterationConfig struct {
	Duration   int         `json:"duration_days"`
	StartDay   int         `json:"start_day"`
	Iterations []Iteration `json:"iterations"`
}

const ObservationNonAtomic = "non_atomic"

type Field struct {
	ID            string           `json:"id"`
	Name          string           `json:"name"`
	Type          string           `json:"type"`
	DataType      string           `json:"data_type"`
	CreatedAt     string           `json:"created_at"`
	UpdatedAt     string           `json:"updated_at"`
	Options       []Option         `json:"options"`
	OptionOrder   *OptionOrder     `json:"option_order,omitempty"`
	Configuration *IterationConfig `json:"configuration"`
}
type Snapshot struct {
	ID                    string   `json:"id"`
	Number                int      `json:"number"`
	Owner                 string   `json:"owner"`
	OwnerType             string   `json:"owner_type"`
	Title                 string   `json:"title"`
	Description           *string  `json:"description"`
	URL                   string   `json:"url"`
	Closed                bool     `json:"closed"`
	CreatedAt             string   `json:"created_at"`
	UpdatedAt             string   `json:"updated_at"`
	Fields                []Field  `json:"fields"`
	UnsupportedFieldTypes []string `json:"unsupported_field_types"`
	// UnsupportedFields retains only the bounded common interface fields the
	// host actually returned; type-specific definitions remain unavailable.
	UnsupportedFields []Field `json:"unsupported_fields,omitempty"`
	Status            string  `json:"status"`
	// ObservationConsistency describes the source read, not field-type support.
	// Empty is retained for legacy snapshots where the evidence is unavailable.
	ObservationConsistency string `json:"observation_consistency,omitempty"`
}
type Error struct{ Code string }

func (e *Error) Error() string { return e.Code }
func fail(s string) error      { return &Error{Code: s} }
func textOK(s string, max int, empty bool) bool {
	return (empty || s != "") && len(s) <= max && utf8.ValidString(s)
}
func opaque(s string) bool {
	if !textOK(s, 256, false) {
		return false
	}
	for _, c := range s {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune("_-=+/", c)) {
			return false
		}
	}
	return true
}
func sameOptional(a, b *string) bool { return a == nil && b == nil || a != nil && b != nil && *a == *b }

func scalarFieldDataType(value string) bool {
	switch value {
	case "ASSIGNEES", "LINKED_PULL_REQUESTS", "REVIEWERS", "LABELS", "MILESTONE", "REPOSITORY", "TITLE", "TEXT", "NUMBER", "DATE", "TRACKS", "TRACKED_BY", "ISSUE_TYPE", "PARENT_ISSUE", "SUB_ISSUES_PROGRESS", "CREATED", "UPDATED", "CLOSED":
		return true
	}
	return false
}

func graphQLEnum(value string) bool {
	if len(value) == 0 || len(value) > 100 || value == "true" || value == "false" || value == "null" || strings.HasPrefix(value, "__") {
		return false
	}
	for i, c := range value {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_' || i > 0 && c >= '0' && c <= '9') {
			return false
		}
	}
	return true
}
func validProjectURL(raw string, scope Scope) bool {
	if !textOK(raw, 2048, false) {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || !strings.EqualFold(u.Host, scope.Host) || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	parts := strings.Split(u.EscapedPath(), "/")
	root := "users"
	if scope.OwnerType == "organization" {
		root = "orgs"
	}
	return len(parts) == 5 && parts[0] == "" && parts[1] == root && strings.EqualFold(parts[2], scope.Owner) && parts[3] == "projects" && parts[4] == strconv.Itoa(scope.Number)
}
func nullField(raw json.RawMessage, key string) bool {
	var m map[string]json.RawMessage
	if json.Unmarshal(raw, &m) != nil {
		return true
	}
	return string(m[key]) == "null"
}
func iterationEnd(start string, duration int) (string, bool) {
	date, err := time.Parse("2006-01-02", start)
	if err != nil || duration < 1 || duration > 3660 {
		return "", false
	}
	end := date.AddDate(0, 0, duration)
	if end.Year() < 1 || end.Year() > 9999 {
		return "", false
	}
	return end.Format("2006-01-02"), true
}
func dateTime(s string) bool { _, e := time.Parse(time.RFC3339Nano, s); return e == nil }
func fields(raw json.RawMessage, keys ...string) bool {
	var m map[string]json.RawMessage
	if json.Unmarshal(raw, &m) != nil || m == nil {
		return false
	}
	for _, k := range keys {
		if _, ok := m[k]; !ok {
			return false
		}
	}
	return true
}

// Reject malformed UTF-8 and unpaired escaped UTF-16 surrogates before
// encoding/json can replace them with a different character.
func validJSONUnicode(raw []byte) bool {
	if !utf8.Valid(raw) {
		return false
	}
	inString := false
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if !inString {
			if c == '"' {
				inString = true
			}
			continue
		}
		if c == '"' {
			inString = false
			continue
		}
		if c != '\\' {
			continue
		}
		i++
		if i >= len(raw) {
			return false
		}
		if raw[i] != 'u' {
			continue
		}
		if i+4 >= len(raw) {
			return false
		}
		value, err := strconv.ParseUint(string(raw[i+1:i+5]), 16, 16)
		if err != nil {
			return false
		}
		i += 4
		if value >= 0xd800 && value <= 0xdbff {
			if i+6 >= len(raw) || raw[i+1] != '\\' || raw[i+2] != 'u' {
				return false
			}
			low, err := strconv.ParseUint(string(raw[i+3:i+7]), 16, 16)
			if err != nil || low < 0xdc00 || low > 0xdfff {
				return false
			}
			i += 6
		} else if value >= 0xdc00 && value <= 0xdfff {
			return false
		}
	}
	return !inString
}

type pageInfo struct {
	HasNext *bool   `json:"hasNextPage"`
	End     *string `json:"endCursor"`
}
type rawPage struct {
	Viewer *struct {
		ID json.Number `json:"databaseId"`
	} `json:"viewer"`
	User         *json.RawMessage `json:"user"`
	Organization *json.RawMessage `json:"organization"`
}
type rawOwner struct {
	Project *struct {
		ID          string  `json:"id"`
		Number      int     `json:"number"`
		Title       string  `json:"title"`
		Description *string `json:"shortDescription"`
		URL         string  `json:"url"`
		Closed      *bool   `json:"closed"`
		CreatedAt   string  `json:"createdAt"`
		UpdatedAt   string  `json:"updatedAt"`
		Owner       *struct {
			Type  string `json:"__typename"`
			Login string `json:"login"`
		} `json:"owner"`
		Fields *struct {
			Nodes    []json.RawMessage `json:"nodes"`
			PageInfo *pageInfo         `json:"pageInfo"`
		} `json:"fields"`
	} `json:"projectV2"`
}

// Collect fails closed on identity changes or partial responses; unknown field
// union types are recorded as unsupported instead of being called complete.
func Collect(ctx context.Context, source Source, scope Scope, principal string) (Snapshot, error) {
	if err := ctx.Err(); err != nil {
		return Snapshot{}, err
	}
	if source == nil || !strings.EqualFold(source.Host(), scope.Host) || scope.Number < 1 || scope.OwnerType != "organization" && scope.OwnerType != "user" {
		return Snapshot{}, fail("SCOPE_INVALID")
	}
	if _, err := github.New(github.Config{Host: scope.Host, Owner: scope.Owner, OwnerType: scope.OwnerType, Projects: []int{scope.Number}}); err != nil {
		return Snapshot{}, fail("SCOPE_INVALID")
	}
	n, err := strconv.ParseUint(principal, 10, 63)
	if err != nil || n == 0 || strconv.FormatUint(n, 10) != principal {
		return Snapshot{}, fail("SOURCE_PRINCIPAL_MISMATCH")
	}
	result := Snapshot{Fields: []Field{}, UnsupportedFieldTypes: []string{}, Status: "complete", ObservationConsistency: ObservationNonAtomic}
	seenIDs := map[string]bool{}
	seenCursors := map[string]bool{}
	after := ""
	size := 0
	for page := 0; page < 10000; page++ {
		if err := ctx.Err(); err != nil {
			return Snapshot{}, err
		}
		response, err := source.ProjectSchemaGraphQL(ctx, github.ProjectSchemaRequest{Owner: scope.Owner, Number: scope.Number, After: after})
		if ctxErr := ctx.Err(); ctxErr != nil {
			return Snapshot{}, ctxErr
		}
		if err != nil {
			return Snapshot{}, err
		}
		if response.Status != 200 || response.Partial || len(response.GraphQLErrors) > 0 || !validJSONUnicode(response.Body) {
			return Snapshot{}, fail("SOURCE_INCOMPLETE")
		}
		size += len(response.Body)
		if size > 64<<20 {
			return Snapshot{}, fail("SOURCE_LIMIT")
		}
		var envelope rawPage
		if json.Unmarshal(response.Body, &envelope) != nil || envelope.Viewer == nil || string(envelope.Viewer.ID) != principal {
			return Snapshot{}, fail("SOURCE_PRINCIPAL_MISMATCH")
		}
		selected := envelope.User
		expectedType := "User"
		if scope.OwnerType == "organization" {
			selected = envelope.Organization
			expectedType = "Organization"
		}
		if selected == nil {
			return Snapshot{}, fail("SOURCE_INCOMPLETE")
		}
		var ownerFields map[string]json.RawMessage
		if json.Unmarshal(*selected, &ownerFields) != nil || !fields(ownerFields["projectV2"], "id", "number", "title", "shortDescription", "url", "closed", "createdAt", "updatedAt", "owner", "fields") {
			return Snapshot{}, fail("SOURCE_INCOMPLETE")
		}
		var projectFields map[string]json.RawMessage
		if json.Unmarshal(ownerFields["projectV2"], &projectFields) != nil || !fields(projectFields["fields"], "nodes", "pageInfo") {
			return Snapshot{}, fail("SOURCE_INCOMPLETE")
		}
		var relationFields map[string]json.RawMessage
		if json.Unmarshal(projectFields["fields"], &relationFields) != nil || !fields(relationFields["pageInfo"], "hasNextPage", "endCursor") {
			return Snapshot{}, fail("SOURCE_INCOMPLETE")
		}
		var owner rawOwner
		if json.Unmarshal(*selected, &owner) != nil || owner.Project == nil {
			return Snapshot{}, fail("SOURCE_INCOMPLETE")
		}
		p := owner.Project
		if !opaque(p.ID) || p.Number != scope.Number || p.Owner == nil || p.Owner.Type != expectedType || !strings.EqualFold(p.Owner.Login, scope.Owner) {
			return Snapshot{}, fail("SOURCE_SCOPE_MISMATCH")
		}
		if !validProjectURL(p.URL, scope) || !textOK(p.Title, 1024, false) || p.Description != nil && !textOK(*p.Description, 4096, true) || p.Closed == nil || !dateTime(p.CreatedAt) || !dateTime(p.UpdatedAt) {
			return Snapshot{}, fail("SOURCE_INVALID")
		}
		created, _ := time.Parse(time.RFC3339Nano, p.CreatedAt)
		updated, _ := time.Parse(time.RFC3339Nano, p.UpdatedAt)
		if updated.Before(created) {
			return Snapshot{}, fail("SOURCE_INCONSISTENT")
		}
		if result.ID == "" {
			result.ID = p.ID
			result.Number = p.Number
			result.Owner = p.Owner.Login
			result.OwnerType = scope.OwnerType
			result.Title = p.Title
			result.Description = p.Description
			result.URL = p.URL
			result.Closed = *p.Closed
			result.CreatedAt = p.CreatedAt
			result.UpdatedAt = p.UpdatedAt
		} else if result.ID != p.ID || result.Title != p.Title || !sameOptional(result.Description, p.Description) || result.URL != p.URL || result.Closed != *p.Closed || result.CreatedAt != p.CreatedAt || result.UpdatedAt != p.UpdatedAt {
			return Snapshot{}, fail("SOURCE_INCONSISTENT")
		}
		if p.Fields == nil || p.Fields.Nodes == nil || len(p.Fields.Nodes) > 100 || p.Fields.PageInfo == nil || p.Fields.PageInfo.HasNext == nil {
			return Snapshot{}, fail("SOURCE_INCOMPLETE")
		}
		for _, node := range p.Fields.Nodes {
			if err := ctx.Err(); err != nil {
				return Snapshot{}, err
			}
			if len(result.Fields)+len(result.UnsupportedFieldTypes) >= 10000 {
				return Snapshot{}, fail("SOURCE_LIMIT")
			}
			var kind struct {
				Type string `json:"__typename"`
			}
			if json.Unmarshal(node, &kind) == nil && kind.Type == "ProjectV2MultiSelectField" {
				hasOptions := fields(node, "multiSelectOptions")
				if strings.EqualFold(scope.Host, "github.com") && !hasOptions {
					return Snapshot{}, fail("SOURCE_INCOMPLETE")
				}
				if !strings.EqualFold(scope.Host, "github.com") && hasOptions {
					return Snapshot{}, fail("SOURCE_INCONSISTENT")
				}
			}
			field, unsupported, e := parseField(node)
			if err := ctx.Err(); err != nil {
				return Snapshot{}, err
			}
			if e != nil {
				return Snapshot{}, e
			}
			if unsupported {
				result.Status = "partial"
				result.UnsupportedFieldTypes = append(result.UnsupportedFieldTypes, field.Type)
				if field.ID != "" {
					if seenIDs[field.ID] {
						return Snapshot{}, fail("SOURCE_INCONSISTENT")
					}
					seenIDs[field.ID] = true
					result.UnsupportedFields = append(result.UnsupportedFields, field)
				}
				continue
			}
			if seenIDs[field.ID] {
				return Snapshot{}, fail("SOURCE_INCONSISTENT")
			}
			seenIDs[field.ID] = true
			result.Fields = append(result.Fields, field)
			if len(result.Fields)+len(result.UnsupportedFieldTypes) > 10000 {
				return Snapshot{}, fail("SOURCE_LIMIT")
			}
		}
		if !*p.Fields.PageInfo.HasNext {
			sort.Slice(result.Fields, func(i, j int) bool { return result.Fields[i].ID < result.Fields[j].ID })
			sort.Slice(result.UnsupportedFields, func(i, j int) bool { return result.UnsupportedFields[i].ID < result.UnsupportedFields[j].ID })
			sort.Strings(result.UnsupportedFieldTypes)
			if err := ctx.Err(); err != nil {
				return Snapshot{}, err
			}
			return result, nil
		}
		if len(p.Fields.Nodes) == 0 || p.Fields.PageInfo.End == nil {
			return Snapshot{}, fail("SOURCE_INCOMPLETE")
		}
		next := *p.Fields.PageInfo.End
		if !textOK(next, 2048, false) || strings.IndexFunc(next, unicode.IsControl) >= 0 || seenCursors[next] {
			return Snapshot{}, fail("SOURCE_INCONSISTENT")
		}
		seenCursors[next] = true
		after = next
	}
	return Snapshot{}, fail("SOURCE_LIMIT")
}

type rawField struct {
	Type          string            `json:"__typename"`
	ID            string            `json:"id"`
	Name          string            `json:"name"`
	DataType      string            `json:"dataType"`
	CreatedAt     string            `json:"createdAt"`
	UpdatedAt     string            `json:"updatedAt"`
	Options       []json.RawMessage `json:"options"`
	MultiOptions  []json.RawMessage `json:"multiSelectOptions"`
	Configuration json.RawMessage   `json:"configuration"`
}

func parseField(raw json.RawMessage) (Field, bool, error) {
	if !fields(raw, "__typename") {
		return Field{}, false, fail("SOURCE_INCOMPLETE")
	}
	var f rawField
	if json.Unmarshal(raw, &f) != nil || !textOK(f.Type, 100, false) {
		return Field{}, false, fail("SOURCE_INVALID")
	}
	for _, c := range f.Type {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_') {
			return Field{}, false, fail("SOURCE_INVALID")
		}
	}
	// Legacy snapshots and hosts without this fragment retain multi-select as
	// partial, rather than inventing an empty option list.
	multiSupported := f.Type == "ProjectV2MultiSelectField" && fields(raw, "multiSelectOptions")
	switch {
	case f.Type == "ProjectV2Field", f.Type == "ProjectV2SingleSelectField", f.Type == "ProjectV2IterationField", multiSupported:
	default:
		// Older hosts may provide only __typename. Do not invent identity or
		// metadata when the common interface was not selected by the source.
		if !fields(raw, "id") {
			for _, key := range []string{"name", "dataType", "createdAt", "updatedAt"} {
				if fields(raw, key) {
					return Field{}, false, fail("SOURCE_INVALID")
				}
			}
			return Field{Type: f.Type}, true, nil
		}
		if !fields(raw, "name", "dataType", "createdAt", "updatedAt") || !opaque(f.ID) || !textOK(f.Name, 512, false) || !textOK(f.DataType, 100, false) || !dateTime(f.CreatedAt) || !dateTime(f.UpdatedAt) {
			return Field{}, false, fail("SOURCE_INVALID")
		}
		created, _ := time.Parse(time.RFC3339Nano, f.CreatedAt)
		updated, _ := time.Parse(time.RFC3339Nano, f.UpdatedAt)
		if updated.Before(created) {
			return Field{}, false, fail("SOURCE_INCONSISTENT")
		}
		return Field{ID: f.ID, Name: f.Name, Type: f.Type, DataType: f.DataType, CreatedAt: f.CreatedAt, UpdatedAt: f.UpdatedAt}, true, nil
	}
	if !fields(raw, "id", "name", "dataType", "createdAt", "updatedAt") || !opaque(f.ID) || !textOK(f.Name, 512, false) || !textOK(f.DataType, 100, false) || !dateTime(f.CreatedAt) || !dateTime(f.UpdatedAt) {
		return Field{}, false, fail("SOURCE_INVALID")
	}
	unknownScalar := false
	switch f.Type {
	case "ProjectV2SingleSelectField":
		if f.DataType != "SINGLE_SELECT" {
			return Field{}, false, fail("SOURCE_INCONSISTENT")
		}
	case "ProjectV2MultiSelectField":
		if f.DataType != "MULTI_SELECT" {
			return Field{}, false, fail("SOURCE_INCONSISTENT")
		}
	case "ProjectV2IterationField":
		if f.DataType != "ITERATION" {
			return Field{}, false, fail("SOURCE_INCONSISTENT")
		}
	case "ProjectV2Field":
		if f.DataType == "SINGLE_SELECT" || f.DataType == "MULTI_SELECT" || f.DataType == "ITERATION" {
			return Field{}, false, fail("SOURCE_INCONSISTENT")
		}
		if !scalarFieldDataType(f.DataType) {
			if !graphQLEnum(f.DataType) {
				return Field{}, false, fail("SOURCE_INVALID")
			}
			unknownScalar = true
		}
	}
	a, _ := time.Parse(time.RFC3339Nano, f.CreatedAt)
	b, _ := time.Parse(time.RFC3339Nano, f.UpdatedAt)
	if b.Before(a) {
		return Field{}, false, fail("SOURCE_INCONSISTENT")
	}
	if unknownScalar {
		return Field{ID: f.ID, Name: f.Name, Type: f.Type, DataType: f.DataType, CreatedAt: f.CreatedAt, UpdatedAt: f.UpdatedAt}, true, nil
	}
	out := Field{ID: f.ID, Name: f.Name, Type: f.Type, DataType: f.DataType, CreatedAt: f.CreatedAt, UpdatedAt: f.UpdatedAt, Options: []Option{}}
	if f.Type == "ProjectV2SingleSelectField" || f.Type == "ProjectV2MultiSelectField" {
		options, key := f.Options, "options"
		if f.Type == "ProjectV2MultiSelectField" {
			options, key = f.MultiOptions, "multiSelectOptions"
		}
		if !fields(raw, key) || options == nil || len(options) > 10000 {
			return Field{}, false, fail("SOURCE_INCOMPLETE")
		}
		out.OptionOrder = &OptionOrder{Source: "graphql_response", IDs: make([]string, 0, len(options))}
		seen := map[string]bool{}
		for _, o := range options {
			if !fields(o, "id", "name", "color", "description") || nullField(o, "description") {
				return Field{}, false, fail("SOURCE_INCOMPLETE")
			}
			var v Option
			if json.Unmarshal(o, &v) != nil || !opaque(v.ID) || !textOK(v.Name, 512, false) || !textOK(v.Color, 100, false) || !textOK(v.Description, 4096, true) || seen[v.ID] {
				return Field{}, false, fail("SOURCE_INVALID")
			}
			seen[v.ID] = true
			out.Options = append(out.Options, v)
			out.OptionOrder.IDs = append(out.OptionOrder.IDs, v.ID)
		}
		sort.Slice(out.Options, func(i, j int) bool { return out.Options[i].ID < out.Options[j].ID })
	}
	if f.Type == "ProjectV2IterationField" {
		if !fields(f.Configuration, "duration", "startDay", "iterations", "completedIterations") {
			return Field{}, false, fail("SOURCE_INCOMPLETE")
		}
		var c struct {
			Duration   *int              `json:"duration"`
			StartDay   *int              `json:"startDay"`
			Iterations []json.RawMessage `json:"iterations"`
			Completed  []json.RawMessage `json:"completedIterations"`
		}
		if json.Unmarshal(f.Configuration, &c) != nil || c.Duration == nil || *c.Duration < 1 || *c.Duration > 3660 || c.StartDay == nil || *c.StartDay < 0 || *c.StartDay > 7 || c.Iterations == nil || c.Completed == nil || len(c.Iterations)+len(c.Completed) > 10000 {
			return Field{}, false, fail("SOURCE_INVALID")
		}
		out.Configuration = &IterationConfig{Duration: *c.Duration, StartDay: *c.StartDay, Iterations: []Iteration{}}
		seen := map[string]bool{}
		for kind, list := range [][]json.RawMessage{c.Iterations, c.Completed} {
			for _, item := range list {
				if !fields(item, "id", "title", "startDate", "duration") {
					return Field{}, false, fail("SOURCE_INCOMPLETE")
				}
				var v struct {
					ID, Title string
					Start     string `json:"startDate"`
					Duration  *int   `json:"duration"`
				}
				if json.Unmarshal(item, &v) != nil || !opaque(v.ID) || !textOK(v.Title, 512, false) || v.Duration == nil || *v.Duration < 1 || *v.Duration > 3660 || seen[v.ID] {
					return Field{}, false, fail("SOURCE_INVALID")
				}
				end, ok := iterationEnd(v.Start, *v.Duration)
				if !ok {
					return Field{}, false, fail("SOURCE_INVALID")
				}
				seen[v.ID] = true
				out.Configuration.Iterations = append(out.Configuration.Iterations, Iteration{ID: v.ID, Title: v.Title, Start: v.Start, EndExclusive: end, Duration: *v.Duration, Completed: kind == 1})
			}
		}
		sort.Slice(out.Configuration.Iterations, func(i, j int) bool { return out.Configuration.Iterations[i].ID < out.Configuration.Iterations[j].ID })
	}
	return out, false, nil
}
