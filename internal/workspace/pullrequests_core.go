package workspace

import (
	"encoding/json"
	"time"

	"github.com/agentiswho/reportgen/internal/pullrequests"
)

// decodePullRequestCore retains the existing reader bound, including for old snapshots.
func decodePullRequestCore(data, id string, number int) (pullrequests.PullRequest, error) {
	var item pullrequests.PullRequest
	if len(data) > 1<<20 || json.Unmarshal([]byte(data), &item) != nil || item.ID != id || item.Number != number {
		return pullrequests.PullRequest{}, failure("DATABASE_ERROR")
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal([]byte(data), &fields) != nil {
		return pullrequests.PullRequest{}, failure("DATABASE_ERROR")
	}
	_, hasEvents := fields["review_dismissal_events"]
	_, hasStatus := fields["review_dismissal_history_status"]
	if !hasEvents && !hasStatus {
		item.ReviewDismissalEvents = []pullrequests.ReviewDismissalEvent{}
		item.ReviewDismissalHistoryStatus = "not_collected"
	} else if !hasEvents || !hasStatus || item.ReviewDismissalEvents == nil || item.ReviewDismissalHistoryStatus != "collected" && item.ReviewDismissalHistoryStatus != "not_collected" || item.ReviewDismissalHistoryStatus == "not_collected" && len(item.ReviewDismissalEvents) != 0 {
		return pullrequests.PullRequest{}, failure("DATABASE_ERROR")
	}
	if hasEvents {
		var events []map[string]json.RawMessage
		if json.Unmarshal(fields["review_dismissal_events"], &events) != nil {
			return pullrequests.PullRequest{}, failure("DATABASE_ERROR")
		}
		for _, event := range events {
			for _, key := range []string{"id", "created_at", "previous_review_state", "review_id"} {
				if _, ok := event[key]; !ok {
					return pullrequests.PullRequest{}, failure("DATABASE_ERROR")
				}
			}
		}
	}
	if !validStoredDismissalEvents(item) {
		return pullrequests.PullRequest{}, failure("DATABASE_ERROR")
	}
	return item, nil
}

func validStoredDismissalEvents(item pullrequests.PullRequest) bool {
	if len(item.ReviewDismissalEvents) > 10000 {
		return false
	}
	if len(item.ReviewDismissalEvents) == 0 {
		return true
	}
	if !validIssueTime(item.CreatedAt) {
		return false
	}
	created, _ := time.Parse(time.RFC3339Nano, item.CreatedAt)
	seen := make(map[string]bool, len(item.ReviewDismissalEvents))
	for _, event := range item.ReviewDismissalEvents {
		if !validOpaqueID(event.ID, "dismissal-event:") || seen[event.ID] || !validIssueTime(event.CreatedAt) || event.ReviewID != nil && !validOpaqueID(*event.ReviewID, "review:") {
			return false
		}
		switch event.PreviousReviewState {
		case "PENDING", "COMMENTED", "APPROVED", "CHANGES_REQUESTED", "DISMISSED":
		default:
			return false
		}
		eventTime, _ := time.Parse(time.RFC3339Nano, event.CreatedAt)
		if eventTime.Before(created) {
			return false
		}
		seen[event.ID] = true
	}
	return true
}
