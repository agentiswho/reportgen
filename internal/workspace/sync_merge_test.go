//go:build linux

package workspace

import (
	"encoding/json"
	"testing"

	"github.com/agentiswho/reportgen/internal/issues"
)

func TestIssueDeltaMergePreservesUnchangedAndPriorInput(t *testing.T) {
	base := issueSnapshot("label")
	second := base.Issues[0]
	second.ID = "2"
	second.Number = 11
	second.Title = "Second"
	base.Issues = append(base.Issues, second)
	original, _ := json.Marshal(base)
	changed := base.Issues[0]
	changed.Title = "Changed"
	changed.UpdatedAt = "2026-01-03T00:00:00Z"
	delta := issues.Delta{Repository: base.Repository, TypeCapability: "unknown", Since: "2026-01-01T00:00:00Z", Status: "pages_complete", Consistency: "non_atomic", Issues: []issues.Issue{changed}}
	merged, err := mergeIssueDelta(base, delta, true)
	if err != nil || len(merged.Issues) != 2 || merged.Issues[0].Title != "Changed" || merged.Issues[1].Title != "Second" {
		t.Fatal("partial observation did not preserve existing data", err)
	}
	after, _ := json.Marshal(base)
	if string(original) != string(after) {
		t.Fatal("input snapshot mutated")
	}
	merged.Issues[0].Labels[0].Name = "Detached"
	after, _ = json.Marshal(base)
	if string(original) != string(after) {
		t.Fatal("output aliases prior input")
	}
}

func TestIssueDeltaMergeRejectsConflictsAndIgnoresOlderData(t *testing.T) {
	base := issueSnapshot("label")
	item := base.Issues[0]
	delta := issues.Delta{Repository: base.Repository, TypeCapability: "unknown", Since: "2026-01-01T00:00:00Z", Status: "pages_complete", Consistency: "non_atomic", Issues: []issues.Issue{item}}
	if result, err := mergeIssueDelta(base, delta, true); err != nil || len(result.Issues) != 1 || result.Issues[0].Title != "Example" {
		t.Fatal("unchanged overlap rejected", err)
	}
	delta.Issues[0].Number = 12
	if _, err := mergeIssueDelta(base, delta, true); Code(err) != "SOURCE_INCONSISTENT" {
		t.Fatal("changed stable issue identity accepted", err)
	}
	delta.Issues[0].Number = item.Number
	delta.Issues[0].Title = "Conflicting"
	if _, err := mergeIssueDelta(base, delta, true); Code(err) != "RECONCILIATION_REQUIRED" {
		t.Fatal("equal timestamp conflict accepted", err)
	}
	delta.Issues[0].UpdatedAt = "2026-01-01T12:00:00Z"
	if result, err := mergeIssueDelta(base, delta, true); err != nil || result.Issues[0].Title != "Example" {
		t.Fatal("older evidence replaced current state", err)
	}
	delta.Issues[0].UpdatedAt = "2025-12-31T23:59:59Z"
	if _, err := mergeIssueDelta(base, delta, true); Code(err) != "SOURCE_INCONSISTENT" {
		t.Fatal("record before lower bound accepted", err)
	}
	delta.Issues = nil
	if _, err := mergeIssueDelta(base, delta, true); Code(err) != "SOURCE_INVALID" {
		t.Fatal("missing data treated as empty", err)
	}
	delta.Issues = []issues.Issue{}
	delta.Status = "partial"
	if _, err := mergeIssueDelta(base, delta, true); Code(err) != "SOURCE_INCONSISTENT" {
		t.Fatal("partial observation accepted", err)
	}
	delta.Status = "pages_complete"
	delta.Repository.ID = "102"
	if _, err := mergeIssueDelta(base, delta, true); Code(err) != "SOURCE_SCOPE_MISMATCH" {
		t.Fatal("different repository accepted", err)
	}
}

func TestIssueDeltaMergeRequiresReconciliationForSharedMetadata(t *testing.T) {
	base := issueSnapshot("old")
	second := base.Issues[0]
	second.ID = "2"
	second.Number = 11
	base.Issues = append(base.Issues, second)
	changed := base.Issues[0]
	changed.Labels = append([]issues.Label(nil), changed.Labels...)
	changed.Labels[0].Name = "renamed"
	delta := issues.Delta{Repository: base.Repository, TypeCapability: "unknown", Since: "2026-01-01T00:00:00Z", Status: "pages_complete", Consistency: "non_atomic", Issues: []issues.Issue{changed}}
	if _, err := mergeIssueDelta(base, delta, true); Code(err) != "RECONCILIATION_REQUIRED" {
		t.Fatal("equal timestamp reference change did not request reconciliation", err)
	}
	delta.Issues[0].UpdatedAt = "2026-01-03T00:00:00Z"
	if _, err := mergeIssueDelta(base, delta, true); Code(err) != "RECONCILIATION_REQUIRED" {
		t.Fatal("shared reference conflict did not request reconciliation", err)
	}
	milestone := *base.Issues[0].Milestone
	count := *milestone.OpenIssues + 1
	milestone.OpenIssues = &count
	changed = base.Issues[0]
	changed.UpdatedAt = "2026-01-03T00:00:00Z"
	changed.Milestone = &milestone
	delta.Issues[0] = changed
	if _, err := mergeIssueDelta(base, delta, true); Code(err) != "RECONCILIATION_REQUIRED" {
		t.Fatal("shared milestone conflict did not request reconciliation", err)
	}
}

func TestIssueDeltaMergeRequiresReconciliationForIndependentMetadata(t *testing.T) {
	base := issueSnapshot("old")
	changed := base.Issues[0]
	changed.Labels = append([]issues.Label(nil), changed.Labels...)
	changed.Labels[0].Name = "renamed"
	delta := issues.Delta{Repository: base.Repository, TypeCapability: "unknown", Since: "2026-01-01T00:00:00Z", Status: "pages_complete", Consistency: "non_atomic", Issues: []issues.Issue{changed}}
	for _, updated := range []string{"2026-01-01T12:00:00Z", "2026-01-03T00:00:00Z"} {
		delta.Issues[0].UpdatedAt = updated
		if _, err := mergeIssueDelta(base, delta, true); Code(err) != "RECONCILIATION_REQUIRED" {
			t.Fatal("independent label metadata was silently accepted", err)
		}
	}
	other := base.Issues[0]
	other.ID = "2"
	other.Number = 11
	delta.Issues = append(delta.Issues, other)
	if _, err := mergeIssueDelta(base, delta, true); Code(err) != "RECONCILIATION_REQUIRED" {
		t.Fatal("conflicting shared metadata within delta did not request reconciliation", err)
	}
}

func TestIssueDeltaMergeProtectsOtherSharedReferenceMetadata(t *testing.T) {
	for _, kind := range []string{"assignee", "issue_type", "milestone"} {
		t.Run(kind, func(t *testing.T) {
			base := issueSnapshot("label")
			if kind == "issue_type" {
				base.TypeCapability = "supported"
				base.Issues[0].TypeStatus = "supported"
				base.Issues[0].Type = &issues.IssueType{ID: "50", Name: "Task"}
			}
			changed := base.Issues[0]
			switch kind {
			case "assignee":
				changed.Assignees = append([]issues.Assignee(nil), changed.Assignees...)
				changed.Assignees[0].Login = "new-login"
			case "issue_type":
				typ := *changed.Type
				typ.Name = "New Type"
				changed.Type = &typ
			case "milestone":
				milestone := *changed.Milestone
				count := *milestone.OpenIssues + 1
				milestone.OpenIssues = &count
				changed.Milestone = &milestone
			}
			changed.UpdatedAt = "2026-01-03T00:00:00Z"
			delta := issues.Delta{Repository: base.Repository, TypeCapability: base.TypeCapability, Since: "2026-01-01T00:00:00Z", Status: "pages_complete", Consistency: "non_atomic", Issues: []issues.Issue{changed}}
			if _, err := mergeIssueDelta(base, delta, true); Code(err) != "RECONCILIATION_REQUIRED" {
				t.Fatal("independent reference change was accepted", err)
			}
		})
	}
}

func TestIssueDeltaMergeProtectsReferenceMetadataAcrossMembershipChanges(t *testing.T) {
	base := issueSnapshot("old")
	second := base.Issues[0]
	second.ID = "2"
	second.Number = 11
	second.Labels = []issues.Label{}
	base.Issues = append(base.Issues, second)
	changed := second
	changed.UpdatedAt = "2026-01-03T00:00:00Z"
	changed.Labels = []issues.Label{{ID: "20", Name: "new", Color: "abcdef"}}
	first := base.Issues[0]
	first.UpdatedAt = "2026-01-03T00:00:00Z"
	first.Labels = []issues.Label{}
	delta := issues.Delta{Repository: base.Repository, TypeCapability: "unknown", Since: "2026-01-01T00:00:00Z", Status: "pages_complete", Consistency: "non_atomic", Issues: []issues.Issue{first, changed}}
	if _, err := mergeIssueDelta(base, delta, true); Code(err) != "RECONCILIATION_REQUIRED" {
		t.Fatal("moved reference metadata was accepted without freshness", err)
	}
	changed.UpdatedAt = "2026-01-01T12:00:00Z"
	delta.Issues = []issues.Issue{changed}
	if _, err := mergeIssueDelta(base, delta, true); Code(err) != "RECONCILIATION_REQUIRED" {
		t.Fatal("older item hid changed shared metadata", err)
	}
}

func TestIssueDeltaMergePreservesCreationIdentityAndNormalizesTimesForComparison(t *testing.T) {
	base := issueSnapshot("label")
	item := base.Issues[0]
	delta := issues.Delta{Repository: base.Repository, TypeCapability: "unknown", Since: "2026-01-01T00:00:00Z", Status: "pages_complete", Consistency: "non_atomic", Issues: []issues.Issue{item}}
	delta.Issues[0].CreatedAt = "2026-01-01T03:30:00+03:30"
	delta.Issues[0].UpdatedAt = "2026-01-02T03:30:00+03:30"
	if _, err := mergeIssueDelta(base, delta, true); err != nil {
		t.Fatal("equivalent timestamps conflicted", err)
	}
	delta.Issues[0].CreatedAt = "2026-01-01T01:00:00Z"
	delta.Issues[0].UpdatedAt = "2026-01-03T00:00:00Z"
	if _, err := mergeIssueDelta(base, delta, true); Code(err) != "SOURCE_INCONSISTENT" {
		t.Fatal("changed creation time accepted", err)
	}
	delta.Issues[0].ID = "2"
	delta.Issues[0].Number = 11
	delta.Issues[0].CreatedAt = "2026-01-04T00:00:00Z"
	if _, err := mergeIssueDelta(base, delta, true); Code(err) != "SOURCE_INCONSISTENT" {
		t.Fatal("issue created after its update accepted", err)
	}
}

func TestIssueSyncRequiresReconciliationWhenKnownBodyBecomesUnavailable(t *testing.T) {
	body := "Known text"
	empty := ""
	for _, updated := range []string{"2026-01-02T00:00:00Z", "2026-01-03T00:00:00Z"} {
		t.Run(updated, func(t *testing.T) {
			base := issueSnapshot("label")
			base.Issues[0].Body = &body
			current := issueSnapshot("label")
			current.Issues[0].UpdatedAt = updated
			delta := issues.Delta{Repository: current.Repository, TypeCapability: current.TypeCapability, Since: "2026-01-01T00:00:00Z", Status: "pages_complete", Consistency: "non_atomic", Issues: current.Issues}
			if _, err := validateFullIssueObservation(base, current, true); Code(err) != "RECONCILIATION_REQUIRED" {
				t.Fatalf("full accepted unavailable body: %v", err)
			}
			if _, err := mergeIssueDelta(base, delta, true); Code(err) != "RECONCILIATION_REQUIRED" {
				t.Fatalf("delta accepted unavailable body: %v", err)
			}
			if got, err := validateFullIssueObservation(base, current, false); err != nil || got.Issues[0].Body != nil {
				t.Fatalf("disabled collection rejected: %v", err)
			}
			if updated == "2026-01-03T00:00:00Z" {
				if got, err := mergeIssueDelta(base, delta, false); err != nil || got.Issues[0].Body != nil {
					t.Fatalf("disabled delta collection rejected: %v", err)
				}
				current.Issues[0].Body = &empty
				delta.Issues = current.Issues
				if got, err := validateFullIssueObservation(base, current, true); err != nil || got.Issues[0].Body == nil || *got.Issues[0].Body != "" {
					t.Fatalf("explicit empty full body lost: %v", err)
				}
				if got, err := mergeIssueDelta(base, delta, true); err != nil || got.Issues[0].Body == nil || *got.Issues[0].Body != "" {
					t.Fatalf("explicit empty delta body lost: %v", err)
				}
			}
		})
	}
}
