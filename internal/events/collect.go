// Package events collects selected issue timeline evidence without inventing
// history for events that GitHub did not return.
package events

import (
	"context"
	"encoding/json"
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
	IssueTimelineGraphQL(context.Context, github.IssueTimelineRequest) (github.Response, error)
}
type Scope struct {
	Host, Owner, Repository, RepositoryID, IssueID string
	IssueNumber                                    int
	Since                                          *time.Time
}
type Subject struct {
	Type  string `json:"type"`
	ID    string `json:"id,omitempty"`
	Name  string `json:"name,omitempty"`
	Color string `json:"color,omitempty"`
}
type Event struct {
	ID            string   `json:"id"`
	Type          string   `json:"type"`
	OccurredAt    string   `json:"occurred_at"`
	ObservedAt    string   `json:"observed_at,omitempty"`
	Origin        string   `json:"origin"`
	Precision     string   `json:"precision"`
	SubjectStatus string   `json:"subject_status"`
	Subject       *Subject `json:"subject,omitempty"`
}

// MarshalJSON emits a null occurrence time when only observation is known.
func (e Event) MarshalJSON() ([]byte, error) {
	var occurred *string
	if e.OccurredAt != "" {
		value := e.OccurredAt
		occurred = &value
	}
	return json.Marshal(struct {
		ID            string   `json:"id"`
		Type          string   `json:"type"`
		OccurredAt    *string  `json:"occurred_at"`
		ObservedAt    string   `json:"observed_at,omitempty"`
		Origin        string   `json:"origin"`
		Precision     string   `json:"precision"`
		SubjectStatus string   `json:"subject_status"`
		Subject       *Subject `json:"subject,omitempty"`
	}{e.ID, e.Type, occurred, e.ObservedAt, e.Origin, e.Precision, e.SubjectStatus, e.Subject})
}

type Snapshot struct {
	RepositoryID string  `json:"repository_id"`
	IssueID      string  `json:"issue_id"`
	IssueNumber  int     `json:"issue_number"`
	Coverage     string  `json:"coverage"`
	Since        *string `json:"since,omitempty"`
	Events       []Event `json:"events"`
}
type Error struct{ Code string }

func (e *Error) Error() string { return e.Code }
func fail(s string) error      { return &Error{Code: s} }
func numeric(s string) bool {
	if s == "" || len(s) > 19 || s[0] == '0' {
		return false
	}
	_, err := strconv.ParseUint(s, 10, 63)
	return err == nil
}
func opaque(s string) bool {
	if s == "" || len(s) > 256 || !utf8.ValidString(s) {
		return false
	}
	for _, c := range s {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune("_-=+/", c)) {
			return false
		}
	}
	return true
}
func textOK(s string, max int, empty bool) bool {
	return (empty || s != "") && len(s) <= max && utf8.ValidString(s)
}
func fields(raw json.RawMessage, names ...string) bool {
	var object map[string]json.RawMessage
	if json.Unmarshal(raw, &object) != nil || object == nil {
		return false
	}
	for _, name := range names {
		if _, ok := object[name]; !ok {
			return false
		}
	}
	return true
}
func timestamp(value string) (string, bool) {
	t, err := time.Parse(time.RFC3339Nano, value)
	if err != nil || t.UTC().Year() < 1 || t.UTC().Year() > 9999 {
		return "", false
	}
	return t.UTC().Format(time.RFC3339Nano), true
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

type page struct {
	Viewer *struct {
		ID json.Number `json:"databaseId"`
	} `json:"viewer"`
	Repository *struct {
		ID       json.Number `json:"databaseId"`
		Name     string      `json:"name"`
		FullName string      `json:"nameWithOwner"`
		Owner    *struct {
			Login string `json:"login"`
		} `json:"owner"`
		Issue *struct {
			ID       json.Number `json:"databaseId"`
			Number   int         `json:"number"`
			Timeline *struct {
				PageInfo json.RawMessage   `json:"pageInfo"`
				Nodes    []json.RawMessage `json:"nodes"`
			} `json:"timelineItems"`
		} `json:"issue"`
	} `json:"repository"`
}

// Collect verifies every page against the verified principal and the exact
// retained repository and Issue identity. Only selected event types are covered.
func Collect(ctx context.Context, source Source, scope Scope, principal string) (Snapshot, error) {
	if err := ctx.Err(); err != nil {
		return Snapshot{}, err
	}
	if source == nil || !strings.EqualFold(source.Host(), scope.Host) || !numeric(principal) || !numeric(scope.RepositoryID) || !numeric(scope.IssueID) || scope.IssueNumber < 1 || int64(scope.IssueNumber) > 2147483647 {
		return Snapshot{}, fail("SCOPE_INVALID")
	}
	client, err := github.New(github.Config{Host: scope.Host, Owner: scope.Owner, Include: []string{scope.Repository}})
	if err != nil || !client.AllowsRepository(scope.Owner, scope.Repository) {
		return Snapshot{}, fail("SCOPE_INVALID")
	}
	out := Snapshot{RepositoryID: scope.RepositoryID, IssueID: scope.IssueID, IssueNumber: scope.IssueNumber, Coverage: "selected_types_only", Events: []Event{}}
	if scope.Since != nil {
		if scope.Since.IsZero() || scope.Since.UTC().Year() < 1 || scope.Since.UTC().Year() > 9999 {
			return Snapshot{}, fail("SCOPE_INVALID")
		}
		value := scope.Since.UTC().Format(time.RFC3339Nano)
		out.Since = &value
	}
	ids := map[string]Event{}
	cursors := map[string]bool{}
	after := ""
	var total int
	for pageNum := 0; pageNum < 1000; pageNum++ {
		if err := ctx.Err(); err != nil {
			return Snapshot{}, err
		}
		response, e := source.IssueTimelineGraphQL(ctx, github.IssueTimelineRequest{Owner: scope.Owner, Repository: scope.Repository, Number: scope.IssueNumber, After: after, Since: scope.Since})
		if err := ctx.Err(); err != nil {
			return Snapshot{}, err
		}
		if e != nil {
			return Snapshot{}, e
		}
		if response.Status != 200 || response.Partial || len(response.GraphQLErrors) > 0 {
			return Snapshot{}, fail("SOURCE_INCOMPLETE")
		}
		if len(response.Body) > 8<<20 {
			return Snapshot{}, fail("SOURCE_LIMIT")
		}
		if !validJSONUnicode(response.Body) {
			return Snapshot{}, fail("SOURCE_INVALID")
		}
		total += len(response.Body)
		if total > 64<<20 {
			return Snapshot{}, fail("SOURCE_LIMIT")
		}
		var p page
		if json.Unmarshal(response.Body, &p) != nil || p.Viewer == nil || p.Repository == nil || p.Repository.Owner == nil || p.Repository.Issue == nil || p.Repository.Issue.Timeline == nil || p.Repository.Issue.Timeline.Nodes == nil {
			return Snapshot{}, fail("SOURCE_INCOMPLETE")
		}
		if string(p.Viewer.ID) != principal {
			return Snapshot{}, fail("SOURCE_PRINCIPAL_MISMATCH")
		}
		if string(p.Repository.ID) != scope.RepositoryID || !strings.EqualFold(p.Repository.Name, scope.Repository) || !strings.EqualFold(p.Repository.Owner.Login, scope.Owner) || !strings.EqualFold(p.Repository.FullName, scope.Owner+"/"+scope.Repository) || string(p.Repository.Issue.ID) != scope.IssueID || p.Repository.Issue.Number != scope.IssueNumber {
			return Snapshot{}, fail("SOURCE_SCOPE_MISMATCH")
		}
		connection := p.Repository.Issue.Timeline
		if len(connection.Nodes) > 100 {
			return Snapshot{}, fail("SOURCE_LIMIT")
		}
		if !fields(connection.PageInfo, "hasNextPage", "endCursor") {
			return Snapshot{}, fail("SOURCE_INCOMPLETE")
		}
		var info struct {
			Next *bool   `json:"hasNextPage"`
			End  *string `json:"endCursor"`
		}
		if json.Unmarshal(connection.PageInfo, &info) != nil || info.Next == nil {
			return Snapshot{}, fail("SOURCE_INCOMPLETE")
		}
		for _, node := range connection.Nodes {
			if err := ctx.Err(); err != nil {
				return Snapshot{}, err
			}
			event, e := parseEvent(node)
			if err := ctx.Err(); err != nil {
				return Snapshot{}, err
			}
			if e != nil {
				return Snapshot{}, e
			}
			if prior, ok := ids[event.ID]; ok {
				a, _ := json.Marshal(prior)
				b, _ := json.Marshal(event)
				if string(a) != string(b) {
					return Snapshot{}, fail("SOURCE_INCONSISTENT")
				}
				continue
			}
			ids[event.ID] = event
			out.Events = append(out.Events, event)
			if len(out.Events) > 100000 {
				return Snapshot{}, fail("SOURCE_LIMIT")
			}
		}
		if *info.Next && len(connection.Nodes) == 0 {
			return Snapshot{}, fail("SOURCE_INCOMPLETE")
		}
		if !*info.Next {
			sort.Slice(out.Events, func(i, j int) bool {
				a, _ := time.Parse(time.RFC3339Nano, out.Events[i].OccurredAt)
				b, _ := time.Parse(time.RFC3339Nano, out.Events[j].OccurredAt)
				if a.Equal(b) {
					return out.Events[i].ID < out.Events[j].ID
				}
				return a.Before(b)
			})
			if err := ctx.Err(); err != nil {
				return Snapshot{}, err
			}
			return out, nil
		}
		if info.End == nil || *info.End == "" || len(*info.End) > 2048 || !utf8.ValidString(*info.End) || strings.IndexFunc(*info.End, unicode.IsControl) >= 0 || cursors[*info.End] {
			return Snapshot{}, fail("SOURCE_INCOMPLETE")
		}
		after = *info.End
		cursors[after] = true
	}
	return Snapshot{}, fail("SOURCE_LIMIT")
}

func parseEvent(raw json.RawMessage) (Event, error) {
	if !fields(raw, "__typename") {
		return Event{}, fail("SOURCE_INCOMPLETE")
	}
	var node struct {
		Type      string          `json:"__typename"`
		ID        string          `json:"id"`
		Created   string          `json:"createdAt"`
		Assignee  json.RawMessage `json:"assignee"`
		Label     json.RawMessage `json:"label"`
		Milestone json.RawMessage `json:"milestoneTitle"`
	}
	if json.Unmarshal(raw, &node) != nil {
		return Event{}, fail("SOURCE_INVALID")
	}
	mapping := map[string]string{"ClosedEvent": "closed", "ReopenedEvent": "reopened", "AssignedEvent": "assigned", "UnassignedEvent": "unassigned", "LabeledEvent": "labeled", "UnlabeledEvent": "unlabeled", "MilestonedEvent": "milestoned", "DemilestonedEvent": "demilestoned"}
	typ, ok := mapping[node.Type]
	if !ok {
		return Event{}, fail("SOURCE_UNSUPPORTED")
	}
	if !fields(raw, "id", "createdAt") {
		return Event{}, fail("SOURCE_INCOMPLETE")
	}
	if !opaque(node.ID) {
		return Event{}, fail("SOURCE_INVALID")
	}
	occurred, ok := timestamp(node.Created)
	if !ok {
		return Event{}, fail("SOURCE_INVALID")
	}
	event := Event{ID: node.ID, Type: typ, OccurredAt: occurred, Origin: "github_timeline", Precision: "exact", SubjectStatus: "not_applicable"}
	switch node.Type {
	case "AssignedEvent", "UnassignedEvent":
		if !fields(raw, "assignee") {
			return Event{}, fail("SOURCE_INCOMPLETE")
		}
		if string(node.Assignee) == "null" {
			event.SubjectStatus = "unavailable"
			break
		}
		if !fields(node.Assignee, "__typename") {
			return Event{}, fail("SOURCE_INCOMPLETE")
		}
		var person struct {
			Type  string `json:"__typename"`
			ID    string `json:"id"`
			Login string `json:"login"`
		}
		if json.Unmarshal(node.Assignee, &person) != nil {
			return Event{}, fail("SOURCE_INVALID")
		}
		switch person.Type {
		case "User", "Bot", "Mannequin", "Organization":
			if !fields(node.Assignee, "id", "login") || !opaque(person.ID) || !textOK(person.Login, 256, false) {
				return Event{}, fail("SOURCE_INVALID")
			}
			event.SubjectStatus = "available"
			event.Subject = &Subject{Type: strings.ToLower(person.Type), ID: person.ID, Name: person.Login}
		default:
			event.SubjectStatus = "unsupported"
		}
	case "LabeledEvent", "UnlabeledEvent":
		if !fields(raw, "label") || !fields(node.Label, "id", "name", "color") {
			return Event{}, fail("SOURCE_INCOMPLETE")
		}
		var label struct {
			ID    string `json:"id"`
			Name  string `json:"name"`
			Color string `json:"color"`
		}
		if json.Unmarshal(node.Label, &label) != nil || !opaque(label.ID) || !textOK(label.Name, 512, false) || !textOK(label.Color, 32, true) {
			return Event{}, fail("SOURCE_INVALID")
		}
		event.SubjectStatus = "available"
		event.Subject = &Subject{Type: "label", ID: label.ID, Name: label.Name, Color: label.Color}
	case "MilestonedEvent", "DemilestonedEvent":
		if !fields(raw, "milestoneTitle") {
			return Event{}, fail("SOURCE_INCOMPLETE")
		}
		var title string
		if json.Unmarshal(node.Milestone, &title) != nil || !textOK(title, 1024, false) {
			return Event{}, fail("SOURCE_INVALID")
		}
		event.SubjectStatus = "name_only"
		event.Subject = &Subject{Type: "milestone", Name: title}
	}
	return event, nil
}
