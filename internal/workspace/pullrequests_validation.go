package workspace

import (
	"encoding/json"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/agentiswho/reportgen/internal/pullrequests"
)

func validOpaqueID(value, prefix string) bool {
	if !strings.HasPrefix(value, prefix) || len(value) <= len(prefix) || len(value) > len(prefix)+256 {
		return false
	}
	for _, c := range value[len(prefix):] {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-' || c == '=' || c == '+' || c == '/') {
			return false
		}
	}
	return true
}
func canonicalPullRequests(source pullrequests.Snapshot) (pullrequests.Snapshot, []byte, error) {
	if !validIssueID(source.Repository.ID) || !issueOwnerName.MatchString(source.Repository.Owner) || !issueRepoName.MatchString(source.Repository.Name) || source.Repository.Name == "." || source.Repository.Name == ".." || source.PullRequests == nil || len(source.PullRequests) > 100000 {
		return pullrequests.Snapshot{}, nil, failure("SOURCE_INVALID")
	}
	prs, numbers, reviews, requests, events := map[string]bool{}, map[int]bool{}, map[string]bool{}, map[string]bool{}, map[string]bool{}
	dismissals := map[string]bool{}
	labelDefinitions, assigneeDefinitions := map[string]string{}, map[string]string{}
	size := int64(0)
	for _, item := range source.PullRequests {
		if !validOpaqueID(item.ID, "pr:") || item.Number <= 0 || prs[item.ID] || numbers[item.Number] || !validText(item.Title, 4096) || !validText(item.BaseBranch, 1024) || !validText(item.HeadBranch, 1024) || !validIssueTime(item.CreatedAt) || !validIssueTime(item.UpdatedAt) || item.ClosedAt != nil && !validIssueTime(*item.ClosedAt) || item.MergedAt != nil && !validIssueTime(*item.MergedAt) || item.Labels == nil || item.Assignees == nil || item.Reviews == nil || item.ReviewRequests == nil || item.ReviewRequestEvents == nil || item.ReviewRequestHistoryStatus != "collected" || item.ClosingIssues == nil || len(item.Labels) > 10000 || len(item.Assignees) > 10000 || len(item.Reviews) > 10000 || len(item.ReviewRequests) > 10000 || len(item.ReviewRequestEvents) > 10000 {
			return pullrequests.Snapshot{}, nil, failure("SOURCE_INVALID")
		}
		if item.State != "open" && item.State != "closed" && item.State != "merged" || item.State == "open" && (item.ClosedAt != nil || item.MergedAt != nil) || item.State == "closed" && (item.ClosedAt == nil || item.MergedAt != nil) || item.State == "merged" && (item.ClosedAt == nil || item.MergedAt == nil) {
			return pullrequests.Snapshot{}, nil, failure("SOURCE_INCONSISTENT")
		}
		created, _ := time.Parse(time.RFC3339Nano, item.CreatedAt)
		updated, _ := time.Parse(time.RFC3339Nano, item.UpdatedAt)
		if updated.Before(created) {
			return pullrequests.Snapshot{}, nil, failure("SOURCE_INCONSISTENT")
		}
		for _, value := range []*string{item.ClosedAt, item.MergedAt} {
			if value != nil {
				t, _ := time.Parse(time.RFC3339Nano, *value)
				if t.Before(created) || t.After(updated) {
					return pullrequests.Snapshot{}, nil, failure("SOURCE_INCONSISTENT")
				}
			}
		}
		if item.ReviewDecision != nil && *item.ReviewDecision != "APPROVED" && *item.ReviewDecision != "CHANGES_REQUESTED" && *item.ReviewDecision != "REVIEW_REQUIRED" || item.ReviewDecisionTimeStatus != "not_collected" || item.ClosingIssuesStatus != "not_collected" || len(item.ClosingIssues) != 0 || item.OutOfScopeClosingIssues != nil {
			return pullrequests.Snapshot{}, nil, failure("SOURCE_INVALID")
		}
		prs[item.ID], numbers[item.Number] = true, true
		size += int64(len(item.Title) + len(item.ID) + len(item.BaseBranch) + len(item.HeadBranch) + 256)
		local := map[string]bool{}
		for _, l := range item.Labels {
			if !validOpaqueID(l.ID, "node:") || !validText(l.Name, 512) || len(l.Color) > 32 || !utf8.ValidString(l.Color) || local[l.ID] {
				return pullrequests.Snapshot{}, nil, failure("SOURCE_INVALID")
			}
			local[l.ID] = true
			value := l.Name + "\x00" + l.Color
			if prior, ok := labelDefinitions[l.ID]; ok && prior != value {
				return pullrequests.Snapshot{}, nil, failure("SOURCE_INCONSISTENT")
			}
			labelDefinitions[l.ID] = value
			size += int64(len(value) + 64)
		}
		local = map[string]bool{}
		for _, a := range item.Assignees {
			if !validIssueID(a.ID) || !validText(a.Login, 256) || local[a.ID] {
				return pullrequests.Snapshot{}, nil, failure("SOURCE_INVALID")
			}
			local[a.ID] = true
			if prior, ok := assigneeDefinitions[a.ID]; ok && prior != a.Login {
				return pullrequests.Snapshot{}, nil, failure("SOURCE_INCONSISTENT")
			}
			assigneeDefinitions[a.ID] = a.Login
			size += int64(len(a.Login) + 64)
		}
		for _, r := range item.Reviews {
			if !validOpaqueID(r.ID, "review:") || reviews[r.ID] || !validIssueTime(r.CreatedAt) || r.SubmittedAt != nil && !validIssueTime(*r.SubmittedAt) {
				return pullrequests.Snapshot{}, nil, failure("SOURCE_INVALID")
			}
			reviewCreated, _ := time.Parse(time.RFC3339Nano, r.CreatedAt)
			if reviewCreated.Before(created) {
				return pullrequests.Snapshot{}, nil, failure("SOURCE_INCONSISTENT")
			}
			if r.SubmittedAt != nil {
				submitted, _ := time.Parse(time.RFC3339Nano, *r.SubmittedAt)
				if submitted.Before(reviewCreated) {
					return pullrequests.Snapshot{}, nil, failure("SOURCE_INCONSISTENT")
				}
			}
			switch r.State {
			case "PENDING", "COMMENTED", "APPROVED", "CHANGES_REQUESTED", "DISMISSED":
			default:
				return pullrequests.Snapshot{}, nil, failure("SOURCE_INVALID")
			}
			if r.Author != nil && (!validText(r.Author.Login, 256) || !validText(r.Author.Type, 64)) {
				return pullrequests.Snapshot{}, nil, failure("SOURCE_INVALID")
			}
			reviews[r.ID] = true
			size += 512
		}
		for _, r := range item.ReviewRequests {
			if !validOpaqueID(r.ID, "request:") || requests[r.ID] || r.RequestedAt != nil || r.TimeStatus != "not_collected" {
				return pullrequests.Snapshot{}, nil, failure("SOURCE_INVALID")
			}
			if r.Reviewer != nil && (!validOpaqueID(r.Reviewer.ID, "node:") || !validReviewerType(r.Reviewer.Type) || !validText(r.Reviewer.Name, 256)) {
				return pullrequests.Snapshot{}, nil, failure("SOURCE_INVALID")
			}
			requests[r.ID] = true
			size += 512
		}
		for _, event := range item.ReviewRequestEvents {
			if !validOpaqueID(event.ID, "request-event:") || events[event.ID] || !validIssueTime(event.CreatedAt) || event.Action != "requested" && event.Action != "removed" {
				return pullrequests.Snapshot{}, nil, failure("SOURCE_INVALID")
			}
			if event.Reviewer != nil && (!validOpaqueID(event.Reviewer.ID, "node:") || !validReviewerType(event.Reviewer.Type) || !validText(event.Reviewer.Name, 256)) {
				return pullrequests.Snapshot{}, nil, failure("SOURCE_INVALID")
			}
			eventTime, _ := time.Parse(time.RFC3339Nano, event.CreatedAt)
			if eventTime.Before(created) {
				return pullrequests.Snapshot{}, nil, failure("SOURCE_INCONSISTENT")
			}
			events[event.ID] = true
			size += 512
		}
		if item.ReviewDismissalHistoryStatus == "" {
			if item.ReviewDismissalEvents != nil {
				return pullrequests.Snapshot{}, nil, failure("SOURCE_INVALID")
			}
		} else if item.ReviewDismissalEvents == nil || item.ReviewDismissalHistoryStatus != "collected" && item.ReviewDismissalHistoryStatus != "not_collected" || item.ReviewDismissalHistoryStatus == "not_collected" && len(item.ReviewDismissalEvents) != 0 || len(item.ReviewDismissalEvents) > 10000 {
			return pullrequests.Snapshot{}, nil, failure("SOURCE_INVALID")
		}
		for _, event := range item.ReviewDismissalEvents {
			if !validOpaqueID(event.ID, "dismissal-event:") || dismissals[event.ID] || !validIssueTime(event.CreatedAt) || event.ReviewID != nil && !validOpaqueID(*event.ReviewID, "review:") {
				return pullrequests.Snapshot{}, nil, failure("SOURCE_INVALID")
			}
			switch event.PreviousReviewState {
			case "PENDING", "COMMENTED", "APPROVED", "CHANGES_REQUESTED", "DISMISSED":
			default:
				return pullrequests.Snapshot{}, nil, failure("SOURCE_INVALID")
			}
			eventTime, _ := time.Parse(time.RFC3339Nano, event.CreatedAt)
			if eventTime.Before(created) {
				return pullrequests.Snapshot{}, nil, failure("SOURCE_INCONSISTENT")
			}
			dismissals[event.ID] = true
			size += 512
		}
		if size > 64<<20 {
			return pullrequests.Snapshot{}, nil, failure("SOURCE_LIMIT")
		}
	}
	encoded, err := json.Marshal(source)
	if err != nil || len(encoded) > 64<<20 {
		return pullrequests.Snapshot{}, nil, failure("SOURCE_LIMIT")
	}
	var result pullrequests.Snapshot
	if json.Unmarshal(encoded, &result) != nil {
		return pullrequests.Snapshot{}, nil, failure("SOURCE_INVALID")
	}
	result.Repository.Owner = strings.ToLower(result.Repository.Owner)
	result.Repository.Name = strings.ToLower(result.Repository.Name)
	sort.Slice(result.PullRequests, func(i, j int) bool { return result.PullRequests[i].Number < result.PullRequests[j].Number })
	for i := range result.PullRequests {
		p := &result.PullRequests[i]
		if p.ReviewDismissalHistoryStatus == "" {
			p.ReviewDismissalHistoryStatus = "not_collected"
			p.ReviewDismissalEvents = []pullrequests.ReviewDismissalEvent{}
		}
		sort.Slice(p.ReviewDismissalEvents, func(i, j int) bool { return p.ReviewDismissalEvents[i].ID < p.ReviewDismissalEvents[j].ID })
		sort.Slice(p.ReviewRequestEvents, func(i, j int) bool { return p.ReviewRequestEvents[i].ID < p.ReviewRequestEvents[j].ID })
		sort.Slice(p.Labels, func(i, j int) bool { return p.Labels[i].ID < p.Labels[j].ID })
		sort.Slice(p.Assignees, func(i, j int) bool { return p.Assignees[i].ID < p.Assignees[j].ID })
		sort.Slice(p.Reviews, func(i, j int) bool { return p.Reviews[i].ID < p.Reviews[j].ID })
		sort.Slice(p.ReviewRequests, func(i, j int) bool { return p.ReviewRequests[i].ID < p.ReviewRequests[j].ID })
	}
	encoded, err = json.Marshal(result)
	if err != nil || len(encoded) > 64<<20 {
		return pullrequests.Snapshot{}, nil, failure("SOURCE_LIMIT")
	}
	return result, encoded, nil
}

func validReviewerType(s string) bool {
	switch s {
	case "User", "Bot", "Mannequin", "Team", "EnterpriseTeam":
		return true
	}
	return false
}
