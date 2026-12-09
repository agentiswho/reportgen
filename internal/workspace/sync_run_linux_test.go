//go:build linux

package workspace

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/agentiswho/reportgen/internal/issues"
	"github.com/santhosh-tekuri/jsonschema/v6"
)

func TestIssueSyncCommitsSnapshotAndCheckpointAtomically(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app"}}); err != nil {
		t.Fatal(err)
	}
	opts := Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}
	base := issueSnapshot("label")
	if _, err := SaveIssues(ctx, opts, base, time.Date(2026, 1, 3, 0, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	started := time.Date(2026, 1, 4, 0, 0, 0, 0, time.UTC)
	plan, err := beginIssueSync(ctx, opts, "app", started, 5*time.Minute, syncSourceClock{SourceDate: started, ReceivedAt: started})
	if err != nil || plan.Mode != "full" || plan.Since != "" {
		t.Fatal("first plan was not full", err)
	}
	fresh := issueSnapshot("label")
	fresh.Issues[0].Title = "Changed"
	fresh.Issues[0].UpdatedAt = "2026-01-03T00:00:00Z"
	store, err := openIssueStore(ctx, opts, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.db.db.ExecContext(ctx, `CREATE TRIGGER fail_sync_checkpoint BEFORE INSERT ON issue_sync_checkpoints BEGIN SELECT RAISE(ABORT,'synthetic failure'); END`); err != nil {
		store.close()
		t.Fatal(err)
	}
	store.close()
	if _, err = commitIssueSync(ctx, opts, plan, syncIssueEvidence{Full: &fresh}, started.Add(time.Minute)); err == nil {
		t.Fatal("failed checkpoint accepted")
	}
	store, err = openIssueStore(ctx, opts, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{`SELECT count(*) FROM issue_sync_checkpoints`, `SELECT count(*) FROM issue_sync_versions`, `SELECT count(*) FROM issue_sync_changes`, `SELECT count(*) FROM issue_snapshots WHERE id NOT IN (SELECT baseline_snapshot_id FROM issue_sync_runs)`} {
		var n int
		if err = store.db.db.QueryRowContext(ctx, query).Scan(&n); err != nil || n != 0 {
			store.close()
			t.Fatal("failed sync left partial data", err)
		}
	}
	if _, err = store.db.db.ExecContext(ctx, `DROP TRIGGER fail_sync_checkpoint`); err != nil {
		store.close()
		t.Fatal(err)
	}
	store.close()
	result, err := commitIssueSync(ctx, opts, plan, syncIssueEvidence{Full: &fresh}, started.Add(time.Minute))
	if err != nil || result.SnapshotID == "" || result.Status != "committed" {
		t.Fatal("retry failed", err)
	}
	different := fresh
	different.Issues = append([]issues.Issue(nil), fresh.Issues...)
	different.Issues[0].Title = "Unapplied input"
	again, err := commitIssueSync(ctx, opts, plan, syncIssueEvidence{Full: &different}, started.Add(2*time.Minute))
	if err != nil || again.SnapshotID != result.SnapshotID || again.Reused != result.Reused || again.Status != "already_completed" {
		t.Fatal("committed run was not idempotent", err)
	}
	store, err = openIssueStore(ctx, opts, false)
	if err != nil {
		t.Fatal(err)
	}
	var observations int
	if err = store.db.db.QueryRowContext(ctx, `SELECT count(*) FROM issue_observations`).Scan(&observations); err != nil || observations != 2 {
		store.close()
		t.Fatal("retry duplicated an observation", err)
	}
	store.close()
	store, err = openIssueStore(ctx, opts, false)
	if err != nil {
		t.Fatal(err)
	}
	var versions, changes int
	if err = store.db.db.QueryRowContext(ctx, `SELECT count(*) FROM issue_sync_versions`).Scan(&versions); err != nil || versions != 2 {
		store.close()
		t.Fatal("first observed change did not retain both versions", err)
	}
	if err = store.db.db.QueryRowContext(ctx, `SELECT count(*) FROM issue_sync_changes`).Scan(&changes); err != nil || changes != 1 {
		store.close()
		t.Fatal("retry duplicated or lost observed change", err)
	}
	store.close()
	next, err := beginIssueSync(ctx, opts, "app", started.Add(time.Hour), 5*time.Minute, syncSourceClock{SourceDate: started.Add(time.Hour), ReceivedAt: started.Add(time.Hour)})
	if err != nil || next.Mode != "incremental" || next.Since != "2026-01-03T23:54:59Z" {
		t.Fatal("checkpoint did not use start cutoff and overlap", err)
	}
	deltaItem := fresh.Issues[0]
	deltaItem.Title = "Latest"
	deltaItem.UpdatedAt = "2026-01-04T00:30:00Z"
	delta := issues.Delta{Repository: fresh.Repository, TypeCapability: "unknown", Since: next.Since, Status: "pages_complete", Consistency: "non_atomic", Issues: []issues.Issue{deltaItem}}
	done, err := commitIssueSync(ctx, opts, next, syncIssueEvidence{Delta: &delta}, started.Add(2*time.Hour))
	if err != nil || done.SnapshotID == result.SnapshotID {
		t.Fatal("delta commit failed", err)
	}
	newDelta := delta
	newDelta.Issues = append([]issues.Issue(nil), delta.Issues...)
	newDelta.Issues[0].Title = "Unapplied delta"
	already, err := commitIssueSync(ctx, opts, next, syncIssueEvidence{Delta: &newDelta}, started.Add(3*time.Hour))
	if err != nil || already.Status != "already_completed" || already.SnapshotID != done.SnapshotID {
		t.Fatal("completed delta retry did not report existing result", err)
	}
	store, err = openIssueStore(ctx, opts, false)
	if err != nil {
		t.Fatal(err)
	}
	if err = store.db.db.QueryRowContext(ctx, `SELECT count(*) FROM issue_sync_versions`).Scan(&versions); err != nil || versions != 3 {
		store.close()
		t.Fatal("delta did not preserve distinct versions", err)
	}
	if err = store.db.db.QueryRowContext(ctx, `SELECT count(*) FROM issue_sync_changes`).Scan(&changes); err != nil || changes != 2 {
		store.close()
		t.Fatal("delta did not record exactly one difference", err)
	}
	var previousTitle, currentTitle string
	if err = store.db.db.QueryRowContext(ctx, `SELECT previous.title, current.title FROM issue_sync_changes c JOIN issue_sync_versions pv ON pv.issue_id=c.issue_id AND pv.digest=c.previous_digest JOIN issue_snapshot_items previous ON previous.snapshot_id=pv.snapshot_id AND previous.issue_id=pv.issue_id JOIN issue_sync_versions cv ON cv.issue_id=c.issue_id AND cv.digest=c.current_digest JOIN issue_snapshot_items current ON current.snapshot_id=cv.snapshot_id AND current.issue_id=cv.issue_id WHERE c.run_id=?`, next.RunID).Scan(&previousTitle, &currentTitle); err != nil || previousTitle != "Changed" || currentTitle != "Latest" {
		store.close()
		t.Fatal("history did not retain the actual before and after versions", err)
	}
	store.close()
	dataset, err := QueryIssues(ctx, Options{Path: dir}, "app", done.SnapshotID, 10)
	if err != nil || len(dataset.Items) != 1 || dataset.Items[0].Title != "Latest" || dataset.Status != "partial" {
		t.Fatal("committed data unavailable", err)
	}
	var schemaDoc, value any
	data, err := json.Marshal(dataset)
	if err != nil || json.Unmarshal(data, &value) != nil || json.Unmarshal(issues.DatasetSchema(), &schemaDoc) != nil {
		t.Fatal("invalid partial dataset")
	}
	compiler := jsonschema.NewCompiler()
	if err = compiler.AddResource("https://reportgen.invalid/schema/issues-dataset-v1.json", schemaDoc); err != nil {
		t.Fatal(err)
	}
	schema, err := compiler.Compile("https://reportgen.invalid/schema/issues-dataset-v1.json")
	if err != nil || schema.Validate(value) != nil {
		t.Fatal("partial dataset violates schema", err)
	}
}

func TestIssueSyncRequiresFullAfterCollectionConfigChange(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app"}}); err != nil {
		t.Fatal(err)
	}
	opts := Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}
	base := issueSnapshot("label")
	if _, err := SaveIssues(ctx, opts, base, time.Now()); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 1, 4, 0, 0, 0, 0, time.UTC)
	plan, err := beginIssueSync(ctx, opts, "app", now, time.Minute, syncSourceClock{SourceDate: now, ReceivedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = commitIssueSync(ctx, opts, plan, syncIssueEvidence{Full: &base}, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "reportgen.yaml")
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.WriteString("\ncollection:\n  include_issue_bodies: true\n"); err != nil {
		f.Close()
		t.Fatal(err)
	}
	f.Close()
	then := now.Add(time.Hour)
	next, err := beginIssueSync(ctx, opts, "app", then, time.Minute, syncSourceClock{SourceDate: then, ReceivedAt: then})
	if err != nil || next.Mode != "full" || next.Since != "" {
		t.Fatal("changed collection config reused incremental checkpoint", err)
	}
	full := base
	full.Issues = append([]issues.Issue(nil), base.Issues...)
	body := "Newly collected body"
	full.Issues[0].Body = &body
	if _, err = commitIssueSync(ctx, opts, next, syncIssueEvidence{Full: &full}, then.Add(time.Minute)); err != nil {
		t.Fatal("full refresh could not add newly authorized body", err)
	}
	if err = os.WriteFile(path, original, 0600); err != nil {
		t.Fatal(err)
	}
	thirdTime := then.Add(time.Hour)
	third, err := beginIssueSync(ctx, opts, "app", thirdTime, time.Minute, syncSourceClock{SourceDate: thirdTime, ReceivedAt: thirdTime})
	if err != nil || third.Mode != "full" {
		t.Fatal("body restriction did not force full", err)
	}
	if _, err = commitIssueSync(ctx, opts, third, syncIssueEvidence{Full: &base}, thirdTime.Add(time.Minute)); err != nil {
		t.Fatal("restricted body could not be omitted", err)
	}
}

func TestIssueSyncHistoryRecordsNewItemsAndRollsBackOnFailure(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app"}}); err != nil {
		t.Fatal(err)
	}
	opts := Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}
	base := issueSnapshot("label")
	if _, err := SaveIssues(ctx, opts, base, time.Now()); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 1, 4, 0, 0, 0, 0, time.UTC)
	first, err := beginIssueSync(ctx, opts, "app", now, time.Minute, syncSourceClock{SourceDate: now, ReceivedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = commitIssueSync(ctx, opts, first, syncIssueEvidence{Full: &base}, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	then := now.Add(time.Hour)
	second, err := beginIssueSync(ctx, opts, "app", then, time.Minute, syncSourceClock{SourceDate: then, ReceivedAt: then})
	if err != nil {
		t.Fatal(err)
	}
	added := base.Issues[0]
	added.ID, added.Number, added.Title, added.UpdatedAt = "2", 11, "New", "2026-01-04T00:30:00Z"
	delta := issues.Delta{Repository: base.Repository, TypeCapability: "unknown", Since: second.Since, Status: "pages_complete", Consistency: "non_atomic", Issues: []issues.Issue{added}}
	store, err := openIssueStore(ctx, opts, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.db.db.ExecContext(ctx, `CREATE TRIGGER fail_sync_history BEFORE INSERT ON issue_sync_changes BEGIN SELECT RAISE(ABORT,'synthetic failure'); END`); err != nil {
		store.close()
		t.Fatal(err)
	}
	store.close()
	if _, err = commitIssueSync(ctx, opts, second, syncIssueEvidence{Delta: &delta}, then.Add(time.Minute)); err == nil {
		t.Fatal("history insertion failure committed")
	}
	store, err = openIssueStore(ctx, opts, true)
	if err != nil {
		t.Fatal(err)
	}
	var versions, changes, observations int
	var checkpointRun string
	if err = store.db.db.QueryRowContext(ctx, `SELECT count(*) FROM issue_sync_versions`).Scan(&versions); err != nil || versions != 0 {
		store.close()
		t.Fatal("failed history left versions", err)
	}
	if err = store.db.db.QueryRowContext(ctx, `SELECT count(*) FROM issue_sync_changes`).Scan(&changes); err != nil || changes != 0 {
		store.close()
		t.Fatal("failed history left changes", err)
	}
	if err = store.db.db.QueryRowContext(ctx, `SELECT count(*) FROM issue_observations`).Scan(&observations); err != nil || observations != 2 {
		store.close()
		t.Fatal("failed history left an observation", err)
	}
	if err = store.db.db.QueryRowContext(ctx, `SELECT run_id FROM issue_sync_checkpoints`).Scan(&checkpointRun); err != nil || checkpointRun != first.RunID {
		store.close()
		t.Fatal("failed history advanced checkpoint", err)
	}
	if _, err = store.db.db.ExecContext(ctx, `DROP TRIGGER fail_sync_history`); err != nil {
		store.close()
		t.Fatal(err)
	}
	store.close()
	if _, err = commitIssueSync(ctx, opts, second, syncIssueEvidence{Delta: &delta}, then.Add(time.Minute)); err != nil {
		t.Fatal("history retry failed", err)
	}
	store, err = openIssueStore(ctx, opts, false)
	if err != nil {
		t.Fatal(err)
	}
	defer store.close()
	var title string
	if err = store.db.db.QueryRowContext(ctx, `SELECT i.title FROM issue_sync_changes c JOIN issue_sync_versions v ON v.issue_id=c.issue_id AND v.digest=c.current_digest JOIN issue_snapshot_items i ON i.snapshot_id=v.snapshot_id AND i.issue_id=v.issue_id WHERE c.run_id=? AND c.issue_id='2' AND c.previous_digest IS NULL`, second.RunID).Scan(&title); err != nil || title != "New" {
		t.Fatal("new issue history missing or mislabeled", err)
	}
}

func TestIssueSyncRejectsCorruptReusedSnapshot(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app"}}); err != nil {
		t.Fatal(err)
	}
	opts := Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}
	base := issueSnapshot("label")
	if _, err := SaveIssues(ctx, opts, base, time.Now()); err != nil {
		t.Fatal(err)
	}
	other := issueSnapshot("label")
	other.Issues[0].Title, other.Issues[0].UpdatedAt = "Changed", "2026-01-03T00:00:00Z"
	otherInfo, err := SaveIssues(ctx, opts, other, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = SaveIssues(ctx, opts, base, time.Now()); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 1, 4, 0, 0, 0, 0, time.UTC)
	plan, err := beginIssueSync(ctx, opts, "app", now, time.Minute, syncSourceClock{SourceDate: now, ReceivedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	store, err := openIssueStore(ctx, opts, true)
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.db.db.ExecContext(ctx, `UPDATE issue_snapshot_items SET title='Corrupt' WHERE snapshot_id=?`, otherInfo.SnapshotID)
	store.close()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = commitIssueSync(ctx, opts, plan, syncIssueEvidence{Full: &other}, now.Add(time.Minute)); err == nil {
		t.Fatal("corrupt reused snapshot accepted")
	}
}

func TestIssueSyncRejectsCorruptHistoryVersionReference(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app"}}); err != nil {
		t.Fatal(err)
	}
	opts := Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}
	base := issueSnapshot("label")
	baseInfo, err := SaveIssues(ctx, opts, base, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 1, 4, 0, 0, 0, 0, time.UTC)
	first, err := beginIssueSync(ctx, opts, "app", now, time.Minute, syncSourceClock{SourceDate: now, ReceivedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	changed := issueSnapshot("label")
	changed.Issues[0].Title, changed.Issues[0].UpdatedAt = "Changed", "2026-01-03T00:00:00Z"
	if _, err = commitIssueSync(ctx, opts, first, syncIssueEvidence{Full: &changed}, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	then := now.Add(time.Hour)
	second, err := beginIssueSync(ctx, opts, "app", then, time.Minute, syncSourceClock{SourceDate: then, ReceivedAt: then})
	if err != nil {
		t.Fatal(err)
	}
	digest, err := issueVersionDigest(changed.Issues[0])
	if err != nil {
		t.Fatal(err)
	}
	store, err := openIssueStore(ctx, opts, true)
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.db.db.ExecContext(ctx, `UPDATE issue_sync_versions SET snapshot_id=? WHERE issue_id='1' AND digest=?`, baseInfo.SnapshotID, digest[:])
	store.close()
	if err != nil {
		t.Fatal(err)
	}
	latest := changed.Issues[0]
	latest.Title, latest.UpdatedAt = "Latest", "2026-01-04T00:30:00Z"
	delta := issues.Delta{Repository: changed.Repository, TypeCapability: "unknown", Since: second.Since, Status: "pages_complete", Consistency: "non_atomic", Issues: []issues.Issue{latest}}
	if _, err = commitIssueSync(ctx, opts, second, syncIssueEvidence{Delta: &delta}, then.Add(time.Minute)); Code(err) != "DATABASE_ERROR" {
		t.Fatal("corrupt version reference accepted", err)
	}
}

func TestIssueSyncMarksInterveningObservationsAsUnprocessed(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app"}}); err != nil {
		t.Fatal(err)
	}
	opts := Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}
	base := issueSnapshot("label")
	if _, err := SaveIssues(ctx, opts, base, time.Now()); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 1, 4, 0, 0, 0, 0, time.UTC)
	first, err := beginIssueSync(ctx, opts, "app", now, time.Minute, syncSourceClock{SourceDate: now, ReceivedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = commitIssueSync(ctx, opts, first, syncIssueEvidence{Full: &base}, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	changed := issueSnapshot("label")
	changed.Issues[0].Title, changed.Issues[0].UpdatedAt = "Changed", "2026-01-03T00:00:00Z"
	if _, err = SaveIssues(ctx, opts, changed, now.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	then := now.Add(time.Hour)
	second, err := beginIssueSync(ctx, opts, "app", then, time.Minute, syncSourceClock{SourceDate: then, ReceivedAt: then})
	if err != nil || second.Mode != "full" {
		t.Fatal("intervening observation did not require full", err)
	}
	if _, err = commitIssueSync(ctx, opts, second, syncIssueEvidence{Full: &changed}, then.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	store, err := openIssueStore(ctx, opts, false)
	if err != nil {
		t.Fatal(err)
	}
	defer store.close()
	var status string
	var baseline, checkpoint int64
	if err = store.db.db.QueryRowContext(ctx, `SELECT status,baseline_sequence,previous_checkpoint_sequence FROM issue_sync_history_coverage WHERE run_id=?`, second.RunID).Scan(&status, &baseline, &checkpoint); err != nil || status != "intervening_observations" || baseline <= checkpoint {
		t.Fatal("unprocessed intermediate observations were not disclosed", err)
	}
}

func TestIssueSyncFullRecoversTypeCapabilityWithoutDroppingPriorData(t *testing.T) {
	for _, unavailable := range []string{"permission_denied", "unsupported", "unknown"} {
		t.Run(unavailable, func(t *testing.T) {
			cleanConfigEnvironment(t)
			ctx := context.Background()
			dir := privateDir(t)
			if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app"}}); err != nil {
				t.Fatal(err)
			}
			opts := Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}
			base := issueSnapshot("label")
			base.TypeCapability = unavailable
			base.Issues[0].TypeStatus = unavailable
			if _, err := SaveIssues(ctx, opts, base, time.Now()); err != nil {
				t.Fatal(err)
			}
			observed := issueSnapshot("label")
			observed.TypeCapability = "supported"
			observed.Issues[0].TypeStatus = "supported"
			observed.Issues[0].Type = &issues.IssueType{ID: "node:type-1", Name: "Bug"}
			delta := issues.Delta{Repository: observed.Repository, TypeCapability: observed.TypeCapability, Since: "2026-01-01T00:00:00Z", Status: "pages_complete", Consistency: "non_atomic", Issues: observed.Issues}
			if _, err := mergeIssueDelta(base, delta, true); Code(err) != "RECONCILIATION_REQUIRED" {
				t.Fatal("capability change did not request a full observation", err)
			}
			now := time.Date(2026, 1, 4, 0, 0, 0, 0, time.UTC)
			plan, err := beginIssueSync(ctx, opts, "app", now, time.Minute, syncSourceClock{SourceDate: now, ReceivedAt: now})
			if err != nil {
				t.Fatal(err)
			}
			result, err := commitIssueSync(ctx, opts, plan, syncIssueEvidence{Full: &observed}, now.Add(time.Minute))
			if err != nil {
				t.Fatal("full observation failed to recover capability", err)
			}
			projected, err := QueryIssues(ctx, Options{Path: dir}, "app", result.SnapshotID, 10)
			if err != nil || len(projected.Items) != 1 || projected.Items[0].Type == nil || projected.Items[0].Type.ID != "node:type-1" {
				t.Fatal("recovered type not retained", err)
			}
			if _, err := validateFullIssueObservation(observed, base, false); Code(err) != "RECONCILIATION_REQUIRED" {
				t.Fatal("loss of access discarded prior type information", err)
			}
			conflict := observed
			conflict.Issues = append([]issues.Issue(nil), observed.Issues...)
			conflict.Issues[0].Title = "conflicting title"
			if _, err := validateFullIssueObservation(base, conflict, false); Code(err) != "RECONCILIATION_REQUIRED" {
				t.Fatal("unrelated equal-time conflict was ignored", err)
			}
		})
	}
}

func TestIssueSyncFullPreservesKnownTypesFromUnknownCapability(t *testing.T) {
	base := issueSnapshot("label")
	base.TypeCapability = "unknown"
	base.Issues[0].TypeStatus = "supported"
	base.Issues[0].Type = &issues.IssueType{ID: "node:type-1", Name: "Bug"}
	current := issueSnapshot("label")
	current.TypeCapability = "supported"
	current.Issues[0].UpdatedAt = "2026-01-03T00:00:00Z"
	if _, err := validateFullIssueObservation(base, current, false); Code(err) != "RECONCILIATION_REQUIRED" {
		t.Fatal("unavailable type removed known prior type", err)
	}
	current.Issues[0].TypeStatus = "supported"
	current.Issues[0].Type = &issues.IssueType{ID: "node:type-1", Name: "Bug"}
	if _, err := validateFullIssueObservation(base, current, false); err != nil {
		t.Fatal("known type did not survive capability recovery", err)
	}
	current.Issues[0].UpdatedAt = base.Issues[0].UpdatedAt
	current.Issues[0].Type = &issues.IssueType{ID: "node:type-2", Name: "Task"}
	if _, err := validateFullIssueObservation(base, current, false); Code(err) != "RECONCILIATION_REQUIRED" {
		t.Fatal("equal-time known type conflict accepted", err)
	}
}

func TestIssueSyncRefreshesDerivedMappingAfterConfigChange(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app"}}); err != nil {
		t.Fatal(err)
	}
	opts := Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}
	base := issueSnapshot("label")
	if _, err := SaveIssues(ctx, opts, base, time.Now()); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 1, 4, 0, 0, 0, 0, time.UTC)
	plan, err := beginIssueSync(ctx, opts, "app", now, time.Minute, syncSourceClock{SourceDate: now, ReceivedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = commitIssueSync(ctx, opts, plan, syncIssueEvidence{Full: &base}, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "reportgen.yaml")
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.WriteString("\nmapping:\n  issue_type_fallback:\n    label: defect\n"); err != nil {
		f.Close()
		t.Fatal(err)
	}
	f.Close()
	then := now.Add(time.Hour)
	newPlan, err := beginIssueSync(ctx, opts, "app", then, time.Minute, syncSourceClock{SourceDate: then, ReceivedAt: then})
	if err != nil || newPlan.Mode != "full" {
		t.Fatal("mapping change did not force full", err)
	}
	newFull := base
	newFull.Issues = append([]issues.Issue(nil), base.Issues...)
	mapped := "defect"
	newFull.Issues[0].MappedType = &mapped
	if _, err = commitIssueSync(ctx, opts, newPlan, syncIssueEvidence{Full: &newFull}, then.Add(time.Minute)); err != nil {
		t.Fatal("full refresh rejected new derived mapping", err)
	}
}

func TestIssueSyncRechecksRepositoryUniquenessAndRejectsUnsafeFull(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app"}}); err != nil {
		t.Fatal(err)
	}
	opts := Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}
	base := issueSnapshot("label")
	second := base.Issues[0]
	second.ID = "2"
	second.Number = 11
	base.Issues = append(base.Issues, second)
	if _, err := SaveIssues(ctx, opts, base, time.Now()); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 1, 4, 0, 0, 0, 0, time.UTC)
	plan, err := beginIssueSync(ctx, opts, "app", now, time.Minute, syncSourceClock{SourceDate: now, ReceivedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	missing := base
	missing.Issues = append([]issues.Issue(nil), base.Issues[:1]...)
	if _, err = commitIssueSync(ctx, opts, plan, syncIssueEvidence{Full: &missing}, now.Add(time.Minute)); Code(err) != "RECONCILIATION_REQUIRED" {
		t.Fatal("missing prior issue accepted", err)
	}
	stale := base
	stale.Issues = append([]issues.Issue(nil), base.Issues...)
	stale.Issues[0].UpdatedAt = "2026-01-01T12:00:00Z"
	if _, err = commitIssueSync(ctx, opts, plan, syncIssueEvidence{Full: &stale}, now.Add(time.Minute)); Code(err) != "RECONCILIATION_REQUIRED" {
		t.Fatal("older issue accepted", err)
	}
	store, err := openIssueStore(ctx, opts, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.db.db.ExecContext(ctx, `INSERT INTO issue_repositories(id,owner,name) VALUES('102','EXAMPLE','APP')`); err != nil {
		store.close()
		t.Fatal(err)
	}
	store.close()
	if _, err = commitIssueSync(ctx, opts, plan, syncIssueEvidence{Full: &base}, now.Add(time.Minute)); Code(err) != "SOURCE_INCONSISTENT" {
		t.Fatal("ambiguous repository accepted", err)
	}
	if err = finishIssueSync(ctx, opts, plan, "failed", "SOURCE_FAILED", now.Add(2*time.Minute)); err != nil {
		t.Fatal("could not record failure after repository ambiguity", err)
	}
	store, err = openIssueStore(ctx, opts, false)
	if err != nil {
		t.Fatal(err)
	}
	defer store.close()
	for query, want := range map[string]int{`SELECT count(*) FROM issue_observations`: 1, `SELECT count(*) FROM issue_sync_checkpoints`: 0} {
		var count int
		if err = store.db.db.QueryRowContext(ctx, query).Scan(&count); err != nil || count != want {
			t.Fatal("rejected run changed retained state", err)
		}
	}
}

func TestIssueSyncRequiresSourceClockAndRejectsRegressions(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app"}}); err != nil {
		t.Fatal(err)
	}
	opts := Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}
	base := issueSnapshot("label")
	if _, err := SaveIssues(ctx, opts, base, time.Now()); err != nil {
		t.Fatal(err)
	}
	local := time.Date(2026, 1, 4, 10, 0, 0, 0, time.UTC)
	source := time.Date(2026, 1, 4, 8, 0, 0, 0, time.UTC)
	for _, clock := range []syncSourceClock{{}, {SourceDate: source.Add(time.Nanosecond), ReceivedAt: local}, {SourceDate: source, ReceivedAt: local.Add(time.Second)}, {SourceDate: source, ReceivedAt: local.Add(-6 * time.Minute)}} {
		if _, err := beginIssueSync(ctx, opts, "app", local, time.Minute, clock); Code(err) != "SOURCE_INVALID" {
			t.Fatal("invalid clock accepted", err)
		}
	}
	clock := syncSourceClock{SourceDate: source, ReceivedAt: local}
	if _, err := beginIssueSync(ctx, opts, "app", local, 0, clock); Code(err) != "SOURCE_INVALID" {
		t.Fatal("zero overlap accepted", err)
	}
	plan, err := beginIssueSync(ctx, opts, "app", local, time.Minute, clock)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = commitIssueSync(ctx, opts, plan, syncIssueEvidence{Full: &base}, local.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	store, err := openIssueStore(ctx, opts, false)
	if err != nil {
		t.Fatal(err)
	}
	var watermark string
	if err = store.db.db.QueryRowContext(ctx, `SELECT watermark FROM issue_sync_checkpoints`).Scan(&watermark); err != nil || watermark != "2026-01-04T07:59:59Z" {
		store.close()
		t.Fatal("cutoff did not use source time", err)
	}
	store.close()
	if _, err = beginIssueSync(ctx, opts, "app", local.Add(time.Hour), time.Minute, syncSourceClock{SourceDate: source.Add(-time.Minute), ReceivedAt: local.Add(time.Hour)}); Code(err) != "SYNC_CLOCK_SKEW" {
		t.Fatal("source clock regression accepted", err)
	}
}

func TestIssueSyncRejectsCorruptCheckpointLineage(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app"}}); err != nil {
		t.Fatal(err)
	}
	opts := Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}
	base := issueSnapshot("label")
	if _, err := SaveIssues(ctx, opts, base, time.Now()); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 1, 4, 0, 0, 0, 0, time.UTC)
	clock := syncSourceClock{SourceDate: now, ReceivedAt: now}
	plan, err := beginIssueSync(ctx, opts, "app", now, time.Minute, clock)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = commitIssueSync(ctx, opts, plan, syncIssueEvidence{Full: &base}, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	store, err := openIssueStore(ctx, opts, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.db.db.ExecContext(ctx, `UPDATE issue_sync_checkpoints SET watermark='2026-01-05T00:00:00Z'`); err != nil {
		store.close()
		t.Fatal(err)
	}
	if _, err = store.db.db.ExecContext(ctx, `UPDATE issue_sync_runs SET cutoff='2026-01-05T00:00:00Z' WHERE id=?`, plan.RunID); err != nil {
		store.close()
		t.Fatal(err)
	}
	store.close()
	then := now.Add(48 * time.Hour)
	if _, err = beginIssueSync(ctx, opts, "app", then, time.Minute, syncSourceClock{SourceDate: then, ReceivedAt: then}); Code(err) != "DATABASE_ERROR" {
		t.Fatal("forged checkpoint accepted", err)
	}
}

func TestIssueSyncRejectsOversizedStoredMetadata(t *testing.T) {
	for _, mutation := range []string{
		`UPDATE issue_sync_runs SET config_digest=zeroblob(2097152)`,
		`UPDATE issue_sync_runs SET previous_watermark=zeroblob(2097152)`,
		`UPDATE issue_sync_runs SET source_date=zeroblob(2097152)`,
		`UPDATE source_scope SET principal_id=zeroblob(2097152)`,
	} {
		t.Run(mutation, func(t *testing.T) {
			cleanConfigEnvironment(t)
			ctx := context.Background()
			dir := privateDir(t)
			if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app"}}); err != nil {
				t.Fatal(err)
			}
			opts := Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}
			base := issueSnapshot("label")
			if _, err := SaveIssues(ctx, opts, base, time.Now()); err != nil {
				t.Fatal(err)
			}
			now := time.Date(2026, 1, 4, 0, 0, 0, 0, time.UTC)
			plan, err := beginIssueSync(ctx, opts, "app", now, time.Minute, syncSourceClock{SourceDate: now, ReceivedAt: now})
			if err != nil {
				t.Fatal(err)
			}
			store, err := openIssueStore(ctx, opts, true)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = store.db.db.ExecContext(ctx, mutation); err != nil {
				store.close()
				t.Fatal(err)
			}
			store.close()
			if _, err = commitIssueSync(ctx, opts, plan, syncIssueEvidence{Full: &base}, now.Add(time.Minute)); err == nil {
				t.Fatal("oversized metadata accepted")
			}
		})
	}
}

func TestIssueSyncMigrationPreservesAndRollsBackVersionThree(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	full := migrations
	t.Cleanup(func() { migrations = full })
	migrations = append([]migration(nil), full[:3]...)
	created, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app"}})
	migrations = full
	if err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(filepath.Join(dir, ".reportgen", "store"))
	if err != nil {
		t.Fatal(err)
	}
	db, err := openDatabase(ctx, root, false, time.Second)
	if err != nil {
		root.Close()
		t.Fatal(err)
	}
	if _, err = db.db.ExecContext(ctx, `INSERT INTO issue_repositories(id,owner,name) VALUES('101','example','app')`); err != nil {
		db.Close()
		root.Close()
		t.Fatal(err)
	}
	db.Close()
	root.Close()
	plan := append([]migration(nil), full...)
	apply := plan[3].apply
	plan[3].apply = func(ctx context.Context, tx *sql.Tx) error {
		if err := apply(ctx, tx); err != nil {
			return err
		}
		return errors.New("synthetic failure")
	}
	if _, err = upgradeWith(ctx, Options{Path: dir}, plan); Code(err) != "MIGRATION_FAILED" {
		t.Fatal("failed migration accepted", err)
	}
	if info, err := showVersion(ctx, Options{Path: dir}, 3); err != nil || info.WorkspaceID != created.WorkspaceID {
		t.Fatal("migration rollback failed", err)
	}
	if info, err := Upgrade(ctx, Options{Path: dir}); err != nil || info.DatabaseSchemaVersion != schemaVersion {
		t.Fatal("upgrade failed", err)
	}
	store, err := openIssueStore(ctx, Options{Path: dir}, false)
	if err != nil {
		t.Fatal(err)
	}
	defer store.close()
	var count int
	if err = store.db.db.QueryRowContext(ctx, `SELECT count(*) FROM issue_repositories WHERE id='101'`).Scan(&count); err != nil || count != 1 {
		t.Fatal("existing repository lost", err)
	}
}

func TestIssueSyncHistoryMigrationPreservesVersionFourOnFailure(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	full := migrations
	t.Cleanup(func() { migrations = full })
	migrations = append([]migration(nil), full[:4]...)
	created, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app"}})
	migrations = full
	if err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(filepath.Join(dir, ".reportgen", "store"))
	if err != nil {
		t.Fatal(err)
	}
	db, err := openDatabase(ctx, root, false, time.Second)
	if err != nil {
		root.Close()
		t.Fatal(err)
	}
	if _, err = db.db.ExecContext(ctx, `INSERT INTO issue_repositories(id,owner,name) VALUES('101','example','app')`); err != nil {
		db.Close()
		root.Close()
		t.Fatal(err)
	}
	db.Close()
	root.Close()
	plan := append([]migration(nil), full...)
	apply := plan[4].apply
	plan[4].apply = func(ctx context.Context, tx *sql.Tx) error {
		if err := apply(ctx, tx); err != nil {
			return err
		}
		return errors.New("synthetic failure")
	}
	if _, err = upgradeWith(ctx, Options{Path: dir}, plan); Code(err) != "MIGRATION_FAILED" {
		t.Fatal("failed history migration accepted", err)
	}
	if info, err := showVersion(ctx, Options{Path: dir}, 4); err != nil || info.WorkspaceID != created.WorkspaceID {
		t.Fatal("history migration did not roll back", err)
	}
	if info, err := Upgrade(ctx, Options{Path: dir}); err != nil || info.DatabaseSchemaVersion != schemaVersion {
		t.Fatal("history migration upgrade failed", err)
	}
	store, err := openIssueStore(ctx, Options{Path: dir}, false)
	if err != nil {
		t.Fatal(err)
	}
	defer store.close()
	var count int
	if err = store.db.db.QueryRowContext(ctx, `SELECT count(*) FROM issue_repositories WHERE id='101'`).Scan(&count); err != nil || count != 1 {
		t.Fatal("history migration lost repository", err)
	}
}

func TestIssueSyncHistoryMigrationPreservesCheckpointLineage(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app"}}); err != nil {
		t.Fatal(err)
	}
	opts := Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}
	base := issueSnapshot("label")
	if _, err := SaveIssues(ctx, opts, base, time.Now()); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 1, 4, 0, 0, 0, 0, time.UTC)
	first, err := beginIssueSync(ctx, opts, "app", now, time.Minute, syncSourceClock{SourceDate: now, ReceivedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = commitIssueSync(ctx, opts, first, syncIssueEvidence{Full: &base}, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	store, err := openIssueStore(ctx, opts, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{`DROP TABLE issue_sync_history_coverage`, `DROP TABLE issue_sync_changes`, `DROP TABLE issue_sync_versions`, `PRAGMA user_version=4`} {
		if _, err = store.db.db.ExecContext(ctx, statement); err != nil {
			store.close()
			t.Fatal(err)
		}
	}
	store.close()
	plan := append([]migration(nil), migrations...)
	apply := plan[4].apply
	plan[4].apply = func(ctx context.Context, tx *sql.Tx) error {
		if err := apply(ctx, tx); err != nil {
			return err
		}
		return errors.New("synthetic failure")
	}
	if _, err = upgradeWith(ctx, Options{Path: dir}, plan); Code(err) != "MIGRATION_FAILED" {
		t.Fatal("failed migration accepted", err)
	}
	if _, err = showVersion(ctx, Options{Path: dir}, 4); err != nil {
		t.Fatal("version four did not survive rollback", err)
	}
	if _, err = Upgrade(ctx, Options{Path: dir}); err != nil {
		t.Fatal("upgrade failed", err)
	}
	then := now.Add(time.Hour)
	second, err := beginIssueSync(ctx, opts, "app", then, time.Minute, syncSourceClock{SourceDate: then, ReceivedAt: then})
	if err != nil || second.Mode != "incremental" || second.checkpoint.run != first.RunID {
		t.Fatal("checkpoint lineage lost", err)
	}
	item := base.Issues[0]
	item.Title, item.UpdatedAt = "Updated", "2026-01-04T00:30:00Z"
	delta := issues.Delta{Repository: base.Repository, TypeCapability: "unknown", Since: second.Since, Status: "pages_complete", Consistency: "non_atomic", Issues: []issues.Issue{item}}
	if _, err = commitIssueSync(ctx, opts, second, syncIssueEvidence{Delta: &delta}, then.Add(time.Minute)); err != nil {
		t.Fatal("post-migration sync failed", err)
	}
}

func TestIssueSyncRejectsChangedConfigAndRunStart(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app"}}); err != nil {
		t.Fatal(err)
	}
	opts := Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}
	base := issueSnapshot("label")
	if _, err := SaveIssues(ctx, opts, base, time.Now()); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 1, 4, 0, 0, 0, 0, time.UTC)
	plan, err := beginIssueSync(ctx, opts, "app", now, time.Minute, syncSourceClock{SourceDate: now, ReceivedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "reportgen.yaml")
	config, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, append(append([]byte(nil), config...), []byte("\ncollection:\n  include_issue_bodies: true\n")...), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = commitIssueSync(ctx, opts, plan, syncIssueEvidence{Full: &base}, now.Add(time.Hour)); Code(err) != "SOURCE_INCONSISTENT" {
		t.Fatal("changed configuration accepted", err)
	}
	if err = finishIssueSync(ctx, opts, plan, "failed", "SOURCE_FAILED", now.Add(time.Hour)); err != nil {
		t.Fatal("could not record failure after config change", err)
	}
	if err = os.WriteFile(path, config, 0600); err != nil {
		t.Fatal(err)
	}
	then := now.Add(2 * time.Hour)
	plan, err = beginIssueSync(ctx, opts, "app", then, time.Minute, syncSourceClock{SourceDate: then, ReceivedAt: then})
	if err != nil {
		t.Fatal(err)
	}
	store, err := openIssueStore(ctx, opts, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.db.db.ExecContext(ctx, `UPDATE issue_sync_runs SET started_at='2026-01-04T02:30:00Z' WHERE id=?`, plan.RunID); err != nil {
		store.close()
		t.Fatal(err)
	}
	store.close()
	if _, err = commitIssueSync(ctx, opts, plan, syncIssueEvidence{Full: &base}, then.Add(time.Hour)); Code(err) != "SOURCE_INCONSISTENT" {
		t.Fatal("changed run start accepted", err)
	}
	store, err = openIssueStore(ctx, opts, false)
	if err != nil {
		t.Fatal(err)
	}
	defer store.close()
	var count int
	if err = store.db.db.QueryRowContext(ctx, `SELECT count(*) FROM issue_sync_checkpoints`).Scan(&count); err != nil || count != 0 {
		t.Fatal("rejected run advanced checkpoint", err)
	}
}

func TestIssueSyncCanRecordFailureOrCancellationWithoutCheckpoint(t *testing.T) {
	for _, kind := range []struct{ status, code string }{{"failed", "SOURCE_FAILED"}, {"cancelled", "CANCELED"}} {
		t.Run(kind.status, func(t *testing.T) {
			cleanConfigEnvironment(t)
			ctx := context.Background()
			dir := privateDir(t)
			if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app"}}); err != nil {
				t.Fatal(err)
			}
			opts := Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}
			base := issueSnapshot("label")
			if _, err := SaveIssues(ctx, opts, base, time.Now()); err != nil {
				t.Fatal(err)
			}
			now := time.Date(2026, 1, 4, 0, 0, 0, 0, time.UTC)
			plan, err := beginIssueSync(ctx, opts, "app", now, time.Minute, syncSourceClock{SourceDate: now, ReceivedAt: now})
			if err != nil {
				t.Fatal(err)
			}
			if err = finishIssueSync(ctx, opts, plan, kind.status, kind.code, now.Add(time.Minute)); err != nil {
				t.Fatal(err)
			}
			if _, err = commitIssueSync(ctx, opts, plan, syncIssueEvidence{Full: &base}, now.Add(2*time.Minute)); err == nil {
				t.Fatal("finished run committed")
			}
			store, err := openIssueStore(ctx, opts, false)
			if err != nil {
				t.Fatal(err)
			}
			defer store.close()
			var status, code string
			if err = store.db.db.QueryRowContext(ctx, `SELECT status,error_code FROM issue_sync_runs WHERE id=?`, plan.RunID).Scan(&status, &code); err != nil || status != kind.status || code != kind.code {
				t.Fatal("terminal state not retained", err)
			}
			var count int
			if err = store.db.db.QueryRowContext(ctx, `SELECT count(*) FROM issue_sync_checkpoints`).Scan(&count); err != nil || count != 0 {
				t.Fatal("failed run advanced checkpoint", err)
			}
		})
	}
}

func TestIssueSyncFinishRequiresRestoredWorkspaceScope(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app"}}); err != nil {
		t.Fatal(err)
	}
	opts := Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}
	base := issueSnapshot("label")
	if _, err := SaveIssues(ctx, opts, base, time.Now()); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 1, 4, 0, 0, 0, 0, time.UTC)
	plan, err := beginIssueSync(ctx, opts, "app", now, time.Minute, syncSourceClock{SourceDate: now, ReceivedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "reportgen.yaml")
	config, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	changed := bytes.Replace(config, []byte("- app"), []byte("- other"), 1)
	if bytes.Equal(changed, config) {
		t.Fatal("fixture did not change scope")
	}
	if err = os.WriteFile(path, changed, 0600); err != nil {
		t.Fatal(err)
	}
	if err = finishIssueSync(ctx, opts, plan, "failed", "SOURCE_FAILED", now.Add(time.Minute)); err == nil {
		t.Fatal("changed scope was accepted")
	}
	if err = os.WriteFile(path, config, 0600); err != nil {
		t.Fatal(err)
	}
	if err = finishIssueSync(ctx, opts, plan, "failed", "SOURCE_FAILED", now.Add(2*time.Minute)); err != nil {
		t.Fatal("restored scope could not close run", err)
	}
}

func TestIssueSyncRejectsConcurrentPlanAndChangedPrincipal(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app"}}); err != nil {
		t.Fatal(err)
	}
	opts := Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}
	base := issueSnapshot("label")
	if _, err := SaveIssues(ctx, opts, base, time.Now()); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 1, 4, 0, 0, 0, 0, time.UTC)
	first, err := beginIssueSync(ctx, opts, "app", now, time.Minute, syncSourceClock{SourceDate: now, ReceivedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	second, err := beginIssueSync(ctx, opts, "app", now, time.Minute, syncSourceClock{SourceDate: now, ReceivedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	wrong := opts
	wrong.Principal = &Principal{Host: "github.com", ID: "101"}
	if _, err = commitIssueSync(ctx, wrong, first, syncIssueEvidence{Full: &base}, now.Add(time.Minute)); Code(err) != "WORKSPACE_PRINCIPAL_MISMATCH" {
		t.Fatal("source principal changed", err)
	}
	firstResult, err := commitIssueSync(ctx, opts, first, syncIssueEvidence{Full: &base}, now.Add(time.Minute))
	if err != nil || !firstResult.Reused {
		t.Fatal(err)
	}
	unchangedStore, err := openIssueStore(ctx, opts, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{`SELECT count(*) FROM issue_sync_versions`, `SELECT count(*) FROM issue_sync_changes`} {
		var count int
		if err = unchangedStore.db.db.QueryRowContext(ctx, query).Scan(&count); err != nil || count != 0 {
			unchangedStore.close()
			t.Fatal("unchanged observation created synthetic history", err)
		}
	}
	unchangedStore.close()
	projected, err := QueryIssues(ctx, Options{Path: dir}, "app", firstResult.SnapshotID, 10)
	if err != nil || projected.Status != "partial" {
		t.Fatal("reused snapshot concealed non-atomic observation", err)
	}
	if _, err = SaveIssues(ctx, opts, base, now.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	projected, err = QueryIssues(ctx, Options{Path: dir}, "app", firstResult.SnapshotID, 10)
	if err != nil || projected.Status != "partial" {
		t.Fatal("ordinary repeated observation became complete", err)
	}
	if _, err = commitIssueSync(ctx, opts, second, syncIssueEvidence{Full: &base}, now.Add(time.Minute)); Code(err) != "SYNC_CONFLICT" {
		t.Fatal("concurrent stale plan accepted", err)
	}
	store, err := openIssueStore(ctx, opts, true)
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.db.db.ExecContext(ctx, `UPDATE issue_sync_runs SET status='failed', result_observation_sequence=NULL WHERE id=?`, first.RunID)
	store.close()
	if err != nil {
		t.Fatal(err)
	}
	projected, err = QueryIssues(ctx, Options{Path: dir}, "app", firstResult.SnapshotID, 10)
	if err != nil || projected.Status != "partial" {
		t.Fatal("modified run metadata concealed non-atomic observation", err)
	}
}
