package workspace

import (
	"encoding/json"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/agentiswho/reportgen/internal/issues"
)

var issueRepoName = regexp.MustCompile(`(?i)^[a-z0-9._-]{1,100}$`)
var issueOwnerName = regexp.MustCompile(`(?i)^[a-z0-9](?:[a-z0-9-]{0,37}[a-z0-9])?$`)

func validIssueID(s string) bool {
	if s == "" || len(s) > 19 || s[0] == '0' {
		return false
	}
	_, err := strconv.ParseUint(s, 10, 63)
	return err == nil
}
func validRelationID(s string) bool {
	if strings.HasPrefix(s, "node:") && len(s) > 5 && len(s) <= 261 {
		for _, c := range s[5:] {
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-' || c == '=' || c == '+' || c == '/') {
				return false
			}
		}
		return true
	}
	return validIssueID(s)
}
func validIssueTime(s string) bool     { _, err := time.Parse(time.RFC3339Nano, s); return err == nil }
func validText(s string, max int) bool { return s != "" && len(s) <= max && utf8.ValidString(s) }

// canonicalIssues validates untrusted source data before it can enter storage.
// A private copy is sorted so equivalent input has one deterministic digest.
func canonicalIssues(source issues.Snapshot) (issues.Snapshot, []byte, error) {
	if !validIssueID(source.Repository.ID) || !issueOwnerName.MatchString(source.Repository.Owner) || !issueRepoName.MatchString(source.Repository.Name) || source.Repository.Name == "." || source.Repository.Name == ".." || source.Issues == nil || len(source.Issues) > 100000 {
		return issues.Snapshot{}, nil, failure("SOURCE_INVALID")
	}
	if source.TypeCapability == "" {
		source.TypeCapability = "unknown"
	}
	if source.TypeCapability != "supported" && source.TypeCapability != "unsupported" && source.TypeCapability != "permission_denied" && source.TypeCapability != "unknown" {
		return issues.Snapshot{}, nil, failure("SOURCE_INVALID")
	}
	issueIDs := map[string]bool{}
	numbers := map[int]bool{}
	labels := map[string]string{}
	assignees := map[string]string{}
	milestones := map[string]string{}
	types := map[string]string{}
	estimated := int64(0)
	for _, item := range source.Issues {
		if source.TypeCapability == "unsupported" && (item.Type != nil || item.TypeStatus != "unsupported") || source.TypeCapability == "permission_denied" && (item.Type != nil || item.TypeStatus != "unknown" && item.TypeStatus != "permission_denied") || source.TypeCapability == "supported" && item.TypeStatus != "supported" && item.TypeStatus != "unknown" {
			return issues.Snapshot{}, nil, failure("SOURCE_INCONSISTENT")
		}
		if !validIssueID(item.ID) || item.Number <= 0 || !validText(item.Title, 4096) || item.State != "open" && item.State != "closed" || !validIssueTime(item.CreatedAt) || !validIssueTime(item.UpdatedAt) || item.ClosedAt != nil && !validIssueTime(*item.ClosedAt) || item.StateReason != nil && (!utf8.ValidString(*item.StateReason) || len(*item.StateReason) > 100) || item.Labels == nil || item.Assignees == nil || len(item.Labels) > 1000 || len(item.Assignees) > 1000 || issueIDs[item.ID] || numbers[item.Number] {
			return issues.Snapshot{}, nil, failure("SOURCE_INVALID")
		}
		issueIDs[item.ID], numbers[item.Number] = true, true
		estimated += int64(len(item.Title) + len(item.ID) + len(item.CreatedAt) + len(item.UpdatedAt) + 256)
		if item.Body != nil {
			if !utf8.ValidString(*item.Body) || len(*item.Body) > 1<<20 {
				return issues.Snapshot{}, nil, failure("SOURCE_INVALID")
			}
			estimated += int64(len(*item.Body))
		}
		if item.MappedType != nil && (!validText(*item.MappedType, 256) || item.Type != nil) {
			return issues.Snapshot{}, nil, failure("SOURCE_INVALID")
		}
		if item.Type != nil {
			if item.TypeStatus != "supported" || !validRelationID(item.Type.ID) || !validText(item.Type.Name, 256) {
				return issues.Snapshot{}, nil, failure("SOURCE_INVALID")
			}
			if prior, ok := types[item.Type.ID]; ok && prior != item.Type.Name {
				return issues.Snapshot{}, nil, failure("SOURCE_INCONSISTENT")
			}
			types[item.Type.ID] = item.Type.Name
			estimated += int64(len(item.Type.Name) + 32)
		} else if item.TypeStatus != "unknown" && item.TypeStatus != "unsupported" && item.TypeStatus != "permission_denied" && item.TypeStatus != "disabled" {
			return issues.Snapshot{}, nil, failure("SOURCE_INVALID")
		}
		seen := map[string]bool{}
		for _, label := range item.Labels {
			if !validRelationID(label.ID) || !validText(label.Name, 512) || len(label.Color) > 32 || !utf8.ValidString(label.Color) || seen[label.ID] {
				return issues.Snapshot{}, nil, failure("SOURCE_INVALID")
			}
			seen[label.ID] = true
			value := label.Name + "\x00" + label.Color
			if prior, ok := labels[label.ID]; ok && prior != value {
				return issues.Snapshot{}, nil, failure("SOURCE_INCONSISTENT")
			}
			labels[label.ID] = value
			estimated += int64(len(value) + 32)
		}
		seen = map[string]bool{}
		for _, person := range item.Assignees {
			if !validIssueID(person.ID) || !validText(person.Login, 256) || seen[person.ID] {
				return issues.Snapshot{}, nil, failure("SOURCE_INVALID")
			}
			seen[person.ID] = true
			if prior, ok := assignees[person.ID]; ok && prior != person.Login {
				return issues.Snapshot{}, nil, failure("SOURCE_INCONSISTENT")
			}
			assignees[person.ID] = person.Login
			estimated += int64(len(person.Login) + 32)
		}
		if item.Milestone != nil {
			m := item.Milestone
			if !validRelationID(m.ID) || m.Number <= 0 || !validText(m.Title, 1024) || m.OpenIssues != nil && *m.OpenIssues < 0 || m.ClosedIssues != nil && *m.ClosedIssues < 0 {
				return issues.Snapshot{}, nil, failure("SOURCE_INVALID")
			}
			b, _ := json.Marshal(m)
			if prior, ok := milestones[m.ID]; ok && prior != string(b) {
				return issues.Snapshot{}, nil, failure("SOURCE_INCONSISTENT")
			}
			milestones[m.ID] = string(b)
			estimated += int64(len(b) + 32)
		}
		if estimated > 64<<20 {
			return issues.Snapshot{}, nil, failure("SOURCE_LIMIT")
		}
	}
	encoded, err := json.Marshal(source)
	if err != nil || len(encoded) > 64<<20 {
		return issues.Snapshot{}, nil, failure("SOURCE_LIMIT")
	}
	var result issues.Snapshot
	if err := json.Unmarshal(encoded, &result); err != nil {
		return issues.Snapshot{}, nil, failure("SOURCE_INVALID")
	}
	result.Repository.Owner = strings.ToLower(result.Repository.Owner)
	result.Repository.Name = strings.ToLower(result.Repository.Name)
	sort.Slice(result.Issues, func(i, j int) bool { return result.Issues[i].Number < result.Issues[j].Number })
	for i := range result.Issues {
		sort.Slice(result.Issues[i].Labels, func(a, b int) bool { return result.Issues[i].Labels[a].ID < result.Issues[i].Labels[b].ID })
		sort.Slice(result.Issues[i].Assignees, func(a, b int) bool { return result.Issues[i].Assignees[a].ID < result.Issues[i].Assignees[b].ID })
	}
	encoded, err = json.Marshal(result)
	if err != nil || len(encoded) > 64<<20 {
		return issues.Snapshot{}, nil, failure("SOURCE_LIMIT")
	}
	return result, encoded, nil
}
