package workspace

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/agentiswho/reportgen/internal/issues"
)

// mergeIssueDelta constructs a detached candidate; it neither persists data nor
// advances a checkpoint. Callers must bind the delta to a verified source and
// commit the result, history and checkpoint in one transaction. A
// RECONCILIATION_REQUIRED result must not advance a checkpoint; a fresh full
// observation is needed when source metadata changes independently.
func mergeIssueDelta(base issues.Snapshot, delta issues.Delta, includeBodies bool) (issues.Snapshot, error) {
	if delta.Status != "pages_complete" || delta.Consistency != "non_atomic" {
		return issues.Snapshot{}, failure("SOURCE_INCONSISTENT")
	}
	lower, err := time.Parse(time.RFC3339Nano, delta.Since)
	if err != nil || lower.IsZero() || lower.UTC().Year() < 1 || lower.UTC().Year() > 9999 || lower.UTC().Format(time.RFC3339Nano) != delta.Since {
		return issues.Snapshot{}, failure("SOURCE_INVALID")
	}
	prior, _, err := canonicalIssues(base)
	if err != nil {
		return issues.Snapshot{}, err
	}
	incoming, _, err := canonicalIssues(issues.Snapshot{Repository: delta.Repository, TypeCapability: delta.TypeCapability, Issues: delta.Issues})
	if err != nil {
		// Non-atomic pages can disagree on independently changing references.
		// A later full observation must itself pass validation before commit.
		if Code(err) == "SOURCE_INCONSISTENT" {
			return issues.Snapshot{}, failure("RECONCILIATION_REQUIRED")
		}
		return issues.Snapshot{}, err
	}
	if prior.Repository.ID != incoming.Repository.ID || !strings.EqualFold(prior.Repository.Owner, incoming.Repository.Owner) || !strings.EqualFold(prior.Repository.Name, incoming.Repository.Name) {
		return issues.Snapshot{}, failure("SOURCE_SCOPE_MISMATCH")
	}
	if prior.TypeCapability != incoming.TypeCapability {
		return issues.Snapshot{}, failure("RECONCILIATION_REQUIRED")
	}
	if independentMetadataChanged(prior.Issues, incoming.Issues) {
		return issues.Snapshot{}, failure("RECONCILIATION_REQUIRED")
	}
	positions := make(map[string]int, len(prior.Issues))
	for i, item := range prior.Issues {
		if _, _, ok := issueCreationAndUpdate(item); !ok {
			return issues.Snapshot{}, failure("SOURCE_INCONSISTENT")
		}
		positions[item.ID] = i
	}
	for _, item := range incoming.Issues {
		created, updated, ok := issueCreationAndUpdate(item)
		if !ok || updated.Before(lower) {
			return issues.Snapshot{}, failure("SOURCE_INCONSISTENT")
		}
		index, exists := positions[item.ID]
		if !exists {
			positions[item.ID] = len(prior.Issues)
			prior.Issues = append(prior.Issues, item)
			continue
		}
		current := prior.Issues[index]
		if item.Number != current.Number {
			return issues.Snapshot{}, failure("SOURCE_INCONSISTENT")
		}
		oldCreated, previous, ok := issueCreationAndUpdate(current)
		if !ok || !oldCreated.Equal(created) {
			return issues.Snapshot{}, failure("SOURCE_INCONSISTENT")
		}
		if updated.Before(previous) {
			continue
		}
		if includeBodies && current.Body != nil && item.Body == nil {
			return issues.Snapshot{}, failure("RECONCILIATION_REQUIRED")
		}
		if updated.Equal(previous) {
			a, e1 := json.Marshal(issueComparableTimes(current))
			b, e2 := json.Marshal(issueComparableTimes(item))
			if e1 != nil || e2 != nil || string(a) != string(b) {
				return issues.Snapshot{}, failure("RECONCILIATION_REQUIRED")
			}
			continue
		}
		prior.Issues[index] = item
	}
	result, _, err := canonicalIssues(prior)
	if err != nil {
		if Code(err) == "SOURCE_INCONSISTENT" {
			return issues.Snapshot{}, failure("RECONCILIATION_REQUIRED")
		}
		return issues.Snapshot{}, err
	}
	return result, nil
}

// Metadata on shared references can change without changing Issue.updatedAt.
// Without independently ordered source evidence it must not be overwritten
// or discarded based on the Issue timestamp.
func independentMetadataChanged(prior, incoming []issues.Issue) bool {
	index := make(map[string]string)
	add := func(key string, value any) bool {
		encoded, err := json.Marshal(value)
		if err != nil {
			return false
		}
		index[key] = string(encoded)
		return true
	}
	compare := func(key string, value any) bool {
		old, exists := index[key]
		if !exists {
			return false
		}
		encoded, err := json.Marshal(value)
		return err != nil || old != string(encoded)
	}
	for _, item := range prior {
		for _, v := range item.Labels {
			if !add("label:"+v.ID, v) {
				return true
			}
		}
		for _, v := range item.Assignees {
			if !add("assignee:"+v.ID, v) {
				return true
			}
		}
		if item.Type != nil && !add("type:"+item.Type.ID, item.Type) {
			return true
		}
		if item.Milestone != nil && !add("milestone:"+item.Milestone.ID, item.Milestone) {
			return true
		}
	}
	for _, item := range incoming {
		for _, v := range item.Labels {
			if compare("label:"+v.ID, v) {
				return true
			}
		}
		for _, v := range item.Assignees {
			if compare("assignee:"+v.ID, v) {
				return true
			}
		}
		if item.Type != nil && compare("type:"+item.Type.ID, item.Type) {
			return true
		}
		if item.Milestone != nil && compare("milestone:"+item.Milestone.ID, item.Milestone) {
			return true
		}
	}
	return false
}

func issueCreationAndUpdate(item issues.Issue) (time.Time, time.Time, bool) {
	created, e1 := time.Parse(time.RFC3339Nano, item.CreatedAt)
	updated, e2 := time.Parse(time.RFC3339Nano, item.UpdatedAt)
	return created, updated, e1 == nil && e2 == nil && created.UTC().Year() >= 1 && created.UTC().Year() <= 9999 && updated.UTC().Year() >= 1 && updated.UTC().Year() <= 9999 && !created.After(updated)
}

func issueComparableTimes(item issues.Issue) issues.Issue {
	created, updated, _ := issueCreationAndUpdate(item)
	item.CreatedAt = created.UTC().Format(time.RFC3339Nano)
	item.UpdatedAt = updated.UTC().Format(time.RFC3339Nano)
	if item.ClosedAt != nil {
		closed, _ := time.Parse(time.RFC3339Nano, *item.ClosedAt)
		v := closed.UTC().Format(time.RFC3339Nano)
		item.ClosedAt = &v
	}
	return item
}

// validateFullIssueObservation does not infer deletion from a non-atomic full
// scan. It also refuses older issue versions and conflicting issue facts with
// equal timestamps. Independently changing reference details are compared
// within the full observation by canonicalIssues, not ordered by Issue time.
func validateFullIssueObservation(base, observed issues.Snapshot, includeBodies bool) (issues.Snapshot, error) {
	prior, _, err := canonicalIssues(base)
	if err != nil {
		return issues.Snapshot{}, err
	}
	current, _, err := canonicalIssues(observed)
	if err != nil {
		return issues.Snapshot{}, err
	}
	if prior.Repository.ID != current.Repository.ID || !strings.EqualFold(prior.Repository.Owner, current.Repository.Owner) || !strings.EqualFold(prior.Repository.Name, current.Repository.Name) {
		return issues.Snapshot{}, failure("SOURCE_SCOPE_MISMATCH")
	}
	// A complete observation can fill type data that was previously unavailable;
	// a loss of access cannot silently replace previously observed data.
	typeEnrichment := (prior.TypeCapability == "permission_denied" || prior.TypeCapability == "unsupported" || prior.TypeCapability == "unknown") && current.TypeCapability == "supported"
	if prior.TypeCapability != current.TypeCapability && !typeEnrichment {
		return issues.Snapshot{}, failure("RECONCILIATION_REQUIRED")
	}
	byID := make(map[string]issues.Issue, len(current.Issues))
	for _, item := range current.Issues {
		if _, _, ok := issueCreationAndUpdate(item); !ok {
			return issues.Snapshot{}, failure("SOURCE_INCONSISTENT")
		}
		byID[item.ID] = item
	}
	for _, old := range prior.Issues {
		next, ok := byID[old.ID]
		if !ok {
			return issues.Snapshot{}, failure("RECONCILIATION_REQUIRED")
		}
		created, updated, good := issueCreationAndUpdate(old)
		newCreated, newUpdated, newGood := issueCreationAndUpdate(next)
		if !good || !newGood || old.Number != next.Number || !created.Equal(newCreated) {
			return issues.Snapshot{}, failure("SOURCE_INCONSISTENT")
		}
		if newUpdated.Before(updated) {
			return issues.Snapshot{}, failure("RECONCILIATION_REQUIRED")
		}
		if includeBodies && old.Body != nil && next.Body == nil {
			return issues.Snapshot{}, failure("RECONCILIATION_REQUIRED")
		}
		// Legacy unknown-capability snapshots can still contain known types.
		// A later unavailable type is not evidence that the known type was removed.
		if typeEnrichment && old.Type != nil && next.Type == nil {
			return issues.Snapshot{}, failure("RECONCILIATION_REQUIRED")
		}
		if newUpdated.Equal(updated) {
			oldComparable := issueWithoutReferenceDetails(issueComparableTimes(old))
			newComparable := issueWithoutReferenceDetails(issueComparableTimes(next))
			// MappedType is derived from the current configuration; save checks it
			// against that configuration before any data is committed.
			oldComparable.MappedType, newComparable.MappedType = nil, nil
			if typeEnrichment && old.Type == nil {
				oldComparable.Type, newComparable.Type = nil, nil
				oldComparable.TypeStatus, newComparable.TypeStatus = "", ""
			}
			// A nil body is an unavailable field, not evidence of an empty body.
			// A full observation can add it or omit it when collection is disabled.
			if !includeBodies || oldComparable.Body == nil && newComparable.Body != nil {
				oldComparable.Body = nil
				newComparable.Body = nil
			}
			a, e1 := json.Marshal(oldComparable)
			b, e2 := json.Marshal(newComparable)
			if e1 != nil || e2 != nil || string(a) != string(b) {
				return issues.Snapshot{}, failure("RECONCILIATION_REQUIRED")
			}
		}
	}
	return current, nil
}

func issueWithoutReferenceDetails(item issues.Issue) issues.Issue {
	item.Labels = append([]issues.Label(nil), item.Labels...)
	if item.Labels == nil {
		item.Labels = []issues.Label{}
	}
	for i := range item.Labels {
		item.Labels[i].Name = ""
		item.Labels[i].Color = ""
	}
	item.Assignees = append([]issues.Assignee(nil), item.Assignees...)
	if item.Assignees == nil {
		item.Assignees = []issues.Assignee{}
	}
	for i := range item.Assignees {
		item.Assignees[i].Login = ""
	}
	if item.Type != nil {
		value := *item.Type
		value.Name = ""
		item.Type = &value
	}
	if item.Milestone != nil {
		value := *item.Milestone
		value.Title = ""
		value.OpenIssues = nil
		value.ClosedIssues = nil
		item.Milestone = &value
	}
	return item
}
