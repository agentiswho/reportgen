//go:build linux

package workspace

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/agentiswho/reportgen/internal/issues"
	"github.com/agentiswho/reportgen/internal/pullrequests"
)

func pullRequestSnapshot(reviewState string) pullrequests.Snapshot {
	decision := "APPROVED"
	submitted := "2026-01-02T01:00:00Z"
	closed := "2026-01-02T00:00:00Z"
	return pullrequests.Snapshot{Repository: issues.Repository{ID: "101", Owner: "example", Name: "app"}, PullRequests: []pullrequests.PullRequest{{ID: "pr:PR_node", Number: 10, Title: "Example PR", State: "merged", ReviewDecision: &decision, ReviewDecisionTimeStatus: "not_collected", BaseBranch: "main", HeadBranch: "feature", CreatedAt: "2026-01-01T00:00:00Z", UpdatedAt: "2026-01-02T00:00:00Z", ClosedAt: &closed, MergedAt: &closed, Labels: []issues.Label{{ID: "node:label_a", Name: "triage", Color: "abcdef"}}, Assignees: []issues.Assignee{{ID: "30", Login: "person"}}, Reviews: []pullrequests.Review{{ID: "review:review_a", State: reviewState, CreatedAt: "2026-01-01T00:00:00Z", SubmittedAt: &submitted, Author: &pullrequests.Actor{Type: "User", Login: "reviewer"}}}, ReviewRequests: []pullrequests.ReviewRequest{}, ReviewRequestEvents: []pullrequests.ReviewRequestEvent{}, ReviewRequestHistoryStatus: "collected", ClosingIssues: []pullrequests.IssueReference{}, ClosingIssuesStatus: "not_collected"}}}
}
func TestPullRequestReviewsPersistIndependentlyAndPreserveHistory(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app"}}); err != nil {
		t.Fatal(err)
	}
	opts := Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}
	if _, err := SaveIssues(ctx, opts, issueSnapshot("label"), time.Now()); err != nil {
		t.Fatal(err)
	}
	first, err := SavePullRequests(ctx, opts, pullRequestSnapshot("CHANGES_REQUESTED"), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	repeated, err := SavePullRequests(ctx, opts, pullRequestSnapshot("CHANGES_REQUESTED"), time.Now())
	if err != nil || !repeated.Reused || repeated.SnapshotID != first.SnapshotID {
		t.Fatal("same input duplicated snapshot")
	}
	second, err := SavePullRequests(ctx, opts, pullRequestSnapshot("APPROVED"), time.Now())
	if err != nil || second.SnapshotID == first.SnapshotID {
		t.Fatal("changed review did not make snapshot")
	}
	old, err := QueryPullRequests(ctx, Options{Path: dir}, "app", first.SnapshotID, 10)
	if err != nil || len(old.Items) != 1 || len(old.Items[0].Reviews) != 1 || old.Items[0].Reviews[0].State != "CHANGES_REQUESTED" {
		t.Fatal("historical review changed")
	}
	latest, err := QueryPullRequests(ctx, Options{Path: dir}, "app", "", 10)
	if err != nil || len(latest.Items) != 1 || latest.Items[0].Reviews[0].State != "APPROVED" || latest.Items[0].Number != 10 || latest.Items[0].ID == "1" {
		t.Fatal("PR and issue identity or latest review lost")
	}
	store, err := os.OpenRoot(filepath.Join(dir, ".reportgen", "store"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	db, err := openDatabase(ctx, store, true, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var count int
	if err = db.db.QueryRow("SELECT COUNT(*) FROM pr_reviews").Scan(&count); err != nil || count != 1 {
		t.Fatal("review identity duplicated")
	}
}

func TestPullRequestMigrationFromVersionThree(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	full := migrations
	migrations = append([]migration(nil), full[:3]...)
	created, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app"}, Principal: &Principal{Host: "github.com", ID: "100"}})
	migrations = full
	if err != nil {
		t.Fatal(err)
	}
	if _, err = Show(ctx, Options{Path: dir}); Code(err) != "MIGRATION_REQUIRED" {
		t.Fatal("v3 database was not recognized")
	}
	plan := append([]migration(nil), full...)
	original := plan[3].apply
	plan[3].apply = func(ctx context.Context, tx *sql.Tx) error {
		if err := original(ctx, tx); err != nil {
			return err
		}
		return errors.New("synthetic failure")
	}
	if _, err = upgradeWith(ctx, Options{Path: dir}, plan); Code(err) != "MIGRATION_FAILED" {
		t.Fatal("failed migration not reported")
	}
	old, err := showVersion(ctx, Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}, 3)
	if err != nil || old.WorkspaceID != created.WorkspaceID {
		t.Fatal("v3 data was not preserved")
	}
	result, err := Upgrade(ctx, Options{Path: dir})
	if err != nil || result.WorkspaceID != created.WorkspaceID || result.DatabaseSchemaVersion != schemaVersion {
		t.Fatal("v3 upgrade failed")
	}
	opts := Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}
	if _, err = SavePullRequests(ctx, opts, pullRequestSnapshot("APPROVED"), time.Now()); err != nil {
		t.Fatal(err)
	}
	if got, err := QueryPullRequests(ctx, Options{Path: dir}, "app", "", 100); err != nil || got.Status != "partial" || len(got.Items) != 1 {
		t.Fatal("PR snapshot not available after upgrade")
	}
}

func TestPullRequestPersistenceRejectsInvalidReviewTimes(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app"}}); err != nil {
		t.Fatal(err)
	}
	bad := pullRequestSnapshot("APPROVED")
	early := "2025-01-01T00:00:00Z"
	bad.PullRequests[0].Reviews[0].SubmittedAt = &early
	if _, err := SavePullRequests(ctx, Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}, bad, time.Now()); Code(err) != "SOURCE_INCONSISTENT" {
		t.Fatal("invalid review times entered storage")
	}
}

func TestPullRequestPersistenceRejectsReviewBeforePullRequest(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app"}}); err != nil {
		t.Fatal(err)
	}
	snapshot := pullRequestSnapshot("APPROVED")
	snapshot.PullRequests[0].Reviews[0].CreatedAt = "2025-12-31T23:59:59Z"
	if _, err := SavePullRequests(ctx, Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}, snapshot, time.Now()); Code(err) != "SOURCE_INCONSISTENT" {
		t.Fatal("review created before its PR entered storage")
	}
}

func TestRequestTimelinePersistsAndRejectsUnsupportedTimes(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app"}}); err != nil {
		t.Fatal(err)
	}
	opts := Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}
	snapshot := pullRequestSnapshot("APPROVED")
	pr := &snapshot.PullRequests[0]
	reviewer := &pullrequests.Reviewer{ID: "node:user_a", Type: "User", Name: "reviewer"}
	pr.ReviewRequests = []pullrequests.ReviewRequest{{ID: "request:a", Reviewer: reviewer, TimeStatus: "not_collected"}}
	pr.ReviewRequestEvents = []pullrequests.ReviewRequestEvent{{ID: "request-event:a", Action: "requested", CreatedAt: "2026-01-01T01:00:00Z", Reviewer: reviewer}}
	first, err := SavePullRequests(ctx, opts, snapshot, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	got, err := QueryPullRequests(ctx, Options{Path: dir}, "app", first.SnapshotID, 10)
	if err != nil || len(got.Items) != 1 || len(got.Items[0].ReviewRequestEvents) != 1 || got.Items[0].ReviewRequests[0].TimeStatus != "not_collected" || got.Items[0].ReviewRequests[0].RequestedAt != nil {
		t.Fatal("event evidence lost")
	}
	fake := "2026-01-01T02:00:00Z"
	pr.ReviewRequests[0].RequestedAt = &fake
	if _, err = SavePullRequests(ctx, opts, snapshot, time.Now()); Code(err) != "SOURCE_INVALID" {
		t.Fatal("unsupported timestamp accepted")
	}
}

func TestRequestEventBeforePRRejectedByStorage(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app"}}); err != nil {
		t.Fatal(err)
	}
	snapshot := pullRequestSnapshot("APPROVED")
	snapshot.PullRequests[0].ReviewRequestEvents = []pullrequests.ReviewRequestEvent{{ID: "request-event:a", Action: "requested", CreatedAt: "2025-01-01T00:00:00Z"}}
	if _, err := SavePullRequests(ctx, Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}, snapshot, time.Now()); Code(err) != "SOURCE_INCONSISTENT" {
		t.Fatal("event before PR entered storage")
	}
}

func TestRequestEventsMigrationPreservesVersionFourSnapshot(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	full := migrations
	migrations = append([]migration(nil), full[:4]...)
	_, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app"}, Principal: &Principal{Host: "github.com", ID: "100"}})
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
	old := pullRequestSnapshot("APPROVED").PullRequests[0]
	old.Labels = []issues.Label{}
	old.Assignees = []issues.Assignee{}
	old.Reviews = []pullrequests.Review{}
	old.ReviewRequests = []pullrequests.ReviewRequest{}
	data, _ := json.Marshal(old)
	var core map[string]any
	_ = json.Unmarshal(data, &core)
	delete(core, "review_dismissal_events")
	delete(core, "review_dismissal_history_status")
	delete(core, "review_request_events")
	delete(core, "review_request_history_status")
	data, _ = json.Marshal(core)
	snapshotID := "0123456789abcdef0123456789abcdef"
	for _, operation := range []struct {
		q    string
		args []any
	}{
		{"INSERT INTO issue_repositories(id,owner,name) VALUES(?,?,?)", []any{"101", "example", "app"}},
		{"INSERT INTO pr_entities(id,repository_id,number) VALUES(?,?,?)", []any{old.ID, "101", 10}},
		{"INSERT INTO pr_snapshots(id,repository_id,owner,repository_name,content_digest,created_at) VALUES(?,?,?,?,?,?)", []any{snapshotID, "101", "example", "app", []byte("old-digest"), "2026-01-03T00:00:00Z"}},
		{"INSERT INTO pr_observations(snapshot_id,observed_at) VALUES(?,?)", []any{snapshotID, "2026-01-03T00:00:00Z"}},
		{"INSERT INTO pr_snapshot_items(snapshot_id,pr_id,number,data) VALUES(?,?,?,?)", []any{snapshotID, old.ID, 10, string(data)}},
		{"INSERT INTO pr_requests(id,pr_id) VALUES(?,?)", []any{"request:a", old.ID}},
		{"INSERT INTO pr_snapshot_requests(snapshot_id,pr_id,request_id,reviewer_id,reviewer_type,reviewer_name,requested_at,time_status) VALUES(?,?,?,?,?,?,?,?)", []any{snapshotID, old.ID, "request:a", "node:user_a", "User", "reviewer", nil, "not_collected"}},
	} {
		if _, err = db.db.ExecContext(ctx, operation.q, operation.args...); err != nil {
			db.Close()
			root.Close()
			t.Fatal(err)
		}
	}
	db.Close()
	root.Close()
	if _, err = Upgrade(ctx, Options{Path: dir}); err != nil {
		t.Fatal(err)
	}
	got, err := QueryPullRequests(ctx, Options{Path: dir}, "app", snapshotID, 10)
	if err != nil || len(got.Items) != 1 || got.Items[0].ReviewDismissalHistoryStatus != "not_collected" || got.Items[0].ReviewDismissalEvents == nil || got.Items[0].ReviewRequestHistoryStatus != "not_collected" || got.Items[0].ReviewRequestEvents == nil || len(got.Items[0].ReviewRequestEvents) != 0 || got.Items[0].ReviewRequests[0].TimeStatus != "not_collected" {
		t.Fatal("v4 snapshot changed on migration")
	}
	fresh := pullRequestSnapshot("APPROVED")
	fresh.PullRequests[0].ReviewRequestEvents = []pullrequests.ReviewRequestEvent{{ID: "request-event:a", Action: "requested", CreatedAt: "2026-01-01T01:00:00Z"}}
	if _, err = SavePullRequests(ctx, Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}, fresh, time.Now()); err != nil {
		t.Fatal(err)
	}
}

func TestDismissalEvidencePersistsAndLegacyIsExplicit(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app"}}); err != nil {
		t.Fatal(err)
	}
	opts := Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}
	legacy := pullRequestSnapshot("APPROVED")
	old, err := SavePullRequests(ctx, opts, legacy, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	// Recreate a pre-dismissal core from the synthetic snapshot fixture.
	root, err := os.OpenRoot(filepath.Join(dir, ".reportgen", "store"))
	if err != nil {
		t.Fatal(err)
	}
	db, err := openDatabase(ctx, root, false, time.Second)
	if err != nil {
		root.Close()
		t.Fatal(err)
	}
	var data string
	if err := db.db.QueryRowContext(ctx, "SELECT data FROM pr_snapshot_items WHERE snapshot_id=?", old.SnapshotID).Scan(&data); err != nil {
		t.Fatal(err)
	}
	var core map[string]any
	if err := json.Unmarshal([]byte(data), &core); err != nil {
		t.Fatal(err)
	}
	delete(core, "review_dismissal_events")
	delete(core, "review_dismissal_history_status")
	oldData, err := json.Marshal(core)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.db.ExecContext(ctx, "UPDATE pr_snapshot_items SET data=?,dismissal_storage='inline' WHERE snapshot_id=?", string(oldData), old.SnapshotID); err != nil {
		t.Fatal(err)
	}
	db.Close()
	root.Close()
	id := "review:review_a"
	current := pullRequestSnapshot("APPROVED")
	current.PullRequests[0].ReviewDismissalHistoryStatus = "collected"
	current.PullRequests[0].ReviewDismissalEvents = []pullrequests.ReviewDismissalEvent{{ID: "dismissal-event:a", CreatedAt: "2026-01-02T03:00:00Z", PreviousReviewState: "CHANGES_REQUESTED", ReviewID: &id}, {ID: "dismissal-event:b", CreatedAt: "2026-01-02T04:00:00Z", PreviousReviewState: "APPROVED"}}
	fresh, err := SavePullRequests(ctx, opts, current, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	got, err := QueryPullRequests(ctx, Options{Path: dir}, "app", fresh.SnapshotID, 10)
	if err != nil || len(got.Items) != 1 {
		t.Fatalf("query failed: %v", err)
	}
	pr := got.Items[0]
	if pr.ReviewDismissalHistoryStatus != "collected" || len(pr.ReviewDismissalEvents) != 2 || pr.ReviewDismissalEvents[0].ReviewID == nil || *pr.ReviewDismissalEvents[0].ReviewID != id || pr.ReviewDismissalEvents[1].ReviewID != nil || pr.ReviewDismissalEvents[0].CreatedAt != "2026-01-02T03:00:00Z" || pr.ReviewDecisionTimeStatus != "not_collected" {
		t.Fatal("dismissal evidence lost")
	}
	prior, err := QueryPullRequests(ctx, Options{Path: dir}, "app", old.SnapshotID, 10)
	if err != nil || prior.Items[0].ReviewDismissalHistoryStatus != "not_collected" || prior.Items[0].ReviewDismissalEvents == nil || len(prior.Items[0].ReviewDismissalEvents) != 0 {
		t.Fatal("legacy history misrepresented")
	}
	current.PullRequests[0].ReviewDismissalEvents[0].CreatedAt = "2025-01-01T00:00:00Z"
	if _, err = SavePullRequests(ctx, opts, current, time.Now()); Code(err) != "SOURCE_INCONSISTENT" {
		t.Fatal("invalid event accepted")
	}
}

func TestDismissalMigrationPreservesInlineHistory(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	full := migrations
	migrations = append([]migration(nil), full[:5]...)
	_, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app"}, Principal: &Principal{Host: "github.com", ID: "100"}})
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
	old := pullRequestSnapshot("APPROVED").PullRequests[0]
	old.Labels, old.Assignees, old.Reviews = []issues.Label{}, []issues.Assignee{}, []pullrequests.Review{}
	old.ReviewRequests, old.ReviewRequestEvents = []pullrequests.ReviewRequest{}, []pullrequests.ReviewRequestEvent{}
	old.ReviewDismissalHistoryStatus = "collected"
	old.ReviewDismissalEvents = []pullrequests.ReviewDismissalEvent{{ID: "dismissal-event:legacy", CreatedAt: "2026-01-02T03:00:00Z", PreviousReviewState: "APPROVED"}}
	data, err := json.Marshal(old)
	if err != nil {
		db.Close()
		root.Close()
		t.Fatal(err)
	}
	snapshot := "0123456789abcdef0123456789abcdef"
	for _, operation := range []struct {
		q    string
		args []any
	}{
		{"INSERT INTO issue_repositories(id,owner,name) VALUES(?,?,?)", []any{"101", "example", "app"}},
		{"INSERT INTO pr_entities(id,repository_id,number) VALUES(?,?,?)", []any{old.ID, "101", 10}},
		{"INSERT INTO pr_snapshots(id,repository_id,owner,repository_name,content_digest,created_at) VALUES(?,?,?,?,?,?)", []any{snapshot, "101", "example", "app", []byte("old-digest"), "2026-01-03T00:00:00Z"}},
		{"INSERT INTO pr_observations(snapshot_id,observed_at) VALUES(?,?)", []any{snapshot, "2026-01-03T00:00:00Z"}},
		{"INSERT INTO pr_snapshot_items(snapshot_id,pr_id,number,data) VALUES(?,?,?,?)", []any{snapshot, old.ID, 10, string(data)}},
	} {
		if _, err = db.db.ExecContext(ctx, operation.q, operation.args...); err != nil {
			db.Close()
			root.Close()
			t.Fatal(err)
		}
	}
	db.Close()
	root.Close()
	if _, err = Upgrade(ctx, Options{Path: dir}); err != nil {
		t.Fatal(err)
	}
	got, err := QueryPullRequests(ctx, Options{Path: dir}, "app", snapshot, 10)
	if err != nil || len(got.Items) != 1 || got.Items[0].ReviewDismissalHistoryStatus != "collected" || len(got.Items[0].ReviewDismissalEvents) != 1 || got.Items[0].ReviewDismissalEvents[0].ID != "dismissal-event:legacy" {
		t.Fatal("inline dismissal evidence lost during migration", err)
	}
	newSnapshot := pullRequestSnapshot("APPROVED")
	newSnapshot.PullRequests[0].ID, newSnapshot.PullRequests[0].Number = "pr:PR_second", 11
	newSnapshot.PullRequests[0].ReviewDismissalHistoryStatus = "collected"
	newSnapshot.PullRequests[0].ReviewDismissalEvents = old.ReviewDismissalEvents
	_, err = SavePullRequests(ctx, Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}, newSnapshot, time.Now())
	if Code(err) != "SOURCE_INCONSISTENT" {
		t.Fatal("legacy event identity was reassigned", err)
	}
}

func TestDismissalMigrationRollsBackInvalidInlineCore(t *testing.T) {
	for _, value := range []string{`{`, strings.Repeat("x", (1<<20)+1)} {
		db, err := sql.Open("sqlite", ":memory:")
		if err != nil {
			t.Fatal(err)
		}
		db.SetMaxOpenConns(1)
		ctx := context.Background()
		for _, statement := range []string{
			`CREATE TABLE pr_entities(id TEXT PRIMARY KEY)`,
			`CREATE TABLE pr_snapshot_items(snapshot_id TEXT, pr_id TEXT, number INTEGER, data TEXT, PRIMARY KEY(snapshot_id,pr_id))`,
			`PRAGMA user_version=5`,
		} {
			if _, err = db.ExecContext(ctx, statement); err != nil {
				db.Close()
				t.Fatal(err)
			}
		}
		if _, err = db.ExecContext(ctx, `INSERT INTO pr_snapshot_items VALUES(?,?,?,?)`, "snapshot", "pr:old", 1, value); err != nil {
			db.Close()
			t.Fatal(err)
		}
		if err = migrate(ctx, db, migrations); Code(err) != "MIGRATION_FAILED" {
			db.Close()
			t.Fatal("invalid core did not stop migration", err)
		}
		var version, tables int
		if err = db.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&version); err != nil {
			db.Close()
			t.Fatal(err)
		}
		if err = db.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master WHERE type='table' AND name='pr_dismissal_events'`).Scan(&tables); err != nil {
			db.Close()
			t.Fatal(err)
		}
		var stored string
		if err = db.QueryRowContext(ctx, `SELECT data FROM pr_snapshot_items`).Scan(&stored); err != nil {
			db.Close()
			t.Fatal(err)
		}
		db.Close()
		if version != 5 || tables != 0 || stored != value {
			t.Fatal("failed migration changed old data")
		}
	}
}

func TestDismissalRelationsRejectCorruptStorage(t *testing.T) {
	for _, kind := range []string{"inline with relations", "missing inline fields", "orphan", "wrong owner", "oversized time", "invalid review id", "invalid state"} {
		t.Run(kind, func(t *testing.T) {
			cleanConfigEnvironment(t)
			ctx := context.Background()
			dir := privateDir(t)
			if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app"}}); err != nil {
				t.Fatal(err)
			}
			opts := Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}
			snapshot := pullRequestSnapshot("APPROVED")
			snapshot.PullRequests[0].ReviewDismissalHistoryStatus = "collected"
			snapshot.PullRequests[0].ReviewDismissalEvents = []pullrequests.ReviewDismissalEvent{{ID: "dismissal-event:one", CreatedAt: "2026-01-02T03:00:00Z", PreviousReviewState: "APPROVED"}}
			info, err := SavePullRequests(ctx, opts, snapshot, time.Now())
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
			if _, err = db.db.ExecContext(ctx, "PRAGMA foreign_keys=OFF"); err != nil {
				t.Fatal(err)
			}
			var statement string
			switch kind {
			case "inline with relations":
				statement = `UPDATE pr_snapshot_items SET dismissal_storage='inline'`
			case "missing inline fields":
				statement = `UPDATE pr_snapshot_items SET data=json_remove(data,'$.review_dismissal_events','$.review_dismissal_history_status')`
			case "orphan":
				statement = `DELETE FROM pr_dismissal_events`
			case "wrong owner":
				statement = `UPDATE pr_dismissal_events SET pr_id='pr:wrong'`
			case "oversized time":
				statement = `UPDATE pr_snapshot_dismissal_events SET created_at=printf('%02000000d',1)`
			case "invalid review id":
				statement = `UPDATE pr_snapshot_dismissal_events SET review_id=zeroblob(4)`
			case "invalid state":
				statement = `UPDATE pr_snapshot_dismissal_events SET previous_review_state='BAD'`
			}
			_, err = db.db.ExecContext(ctx, statement)
			db.Close()
			root.Close()
			if err != nil {
				t.Fatal(err)
			}
			if got, err := QueryPullRequests(ctx, Options{Path: dir}, "app", info.SnapshotID, 10); Code(err) != "DATABASE_ERROR" || len(got.Items) != 0 {
				t.Fatal("corruption was accepted", err)
			}
		})
	}
}

func TestDismissalIdentityConflictRollsBackSnapshot(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app"}}); err != nil {
		t.Fatal(err)
	}
	opts := Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}
	snapshot := pullRequestSnapshot("APPROVED")
	first := &snapshot.PullRequests[0]
	first.ReviewDismissalHistoryStatus = "collected"
	first.ReviewDismissalEvents = []pullrequests.ReviewDismissalEvent{{ID: "dismissal-event:shared", CreatedAt: "2026-01-02T03:00:00Z", PreviousReviewState: "APPROVED"}}
	old, err := SavePullRequests(ctx, opts, snapshot, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	second := *first
	second.ID, second.Number = "pr:PR_second", 11
	second.Reviews = []pullrequests.Review{}
	snapshot.PullRequests = []pullrequests.PullRequest{second}
	if _, err = SavePullRequests(ctx, opts, snapshot, time.Now()); Code(err) != "SOURCE_INCONSISTENT" {
		t.Fatal("conflicting identity was accepted", err)
	}
	got, err := QueryPullRequests(ctx, Options{Path: dir}, "app", "", 10)
	if err != nil || got.SnapshotID != old.SnapshotID || len(got.Items) != 1 {
		t.Fatal("failed save changed the visible snapshot", err)
	}
}

func TestPullRequestCoreSizeBoundaryAndAtomicSave(t *testing.T) {
	core := `{"id":"pr:PR_node","number":10}`
	atLimit := core + strings.Repeat(" ", (1<<20)-len(core))
	if _, err := decodePullRequestCore(atLimit, "pr:PR_node", 10); err != nil {
		t.Fatalf("existing limit rejected: %v", err)
	}
	if _, err := decodePullRequestCore(atLimit+" ", "pr:PR_node", 10); Code(err) != "DATABASE_ERROR" {
		t.Fatal("oversized prior core was not rejected")
	}
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app"}}); err != nil {
		t.Fatal(err)
	}
	opts := Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}
	old, err := SavePullRequests(ctx, opts, pullRequestSnapshot("APPROVED"), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	large := pullRequestSnapshot("APPROVED")
	large.PullRequests[0].ReviewDismissalHistoryStatus = "collected"
	for i := 0; i < 5000; i++ {
		large.PullRequests[0].ReviewDismissalEvents = append(large.PullRequests[0].ReviewDismissalEvents, pullrequests.ReviewDismissalEvent{ID: fmt.Sprintf("dismissal-event:%05d%s", i, strings.Repeat("x", 200)), CreatedAt: "2026-01-02T03:00:00Z", PreviousReviewState: "APPROVED"})
	}
	newSnapshot, err := SavePullRequests(ctx, opts, large, time.Now())
	if err != nil {
		t.Fatalf("large dismissal history rejected: %v", err)
	}
	got, err := QueryPullRequests(ctx, Options{Path: dir}, "app", newSnapshot.SnapshotID, 10)
	if err != nil || len(got.Items) != 1 || len(got.Items[0].ReviewDismissalEvents) != 5000 || got.Items[0].ReviewDismissalEvents[4999].ID != large.PullRequests[0].ReviewDismissalEvents[4999].ID {
		t.Fatal("large dismissal history not retained", err)
	}
	prior, err := QueryPullRequests(ctx, Options{Path: dir}, "app", old.SnapshotID, 10)
	if err != nil || prior.SnapshotID != old.SnapshotID || len(prior.Items) != 1 || len(prior.Items[0].ReviewDismissalEvents) != 0 {
		t.Fatal("new save changed the prior snapshot", err)
	}
}

func TestDecodeDismissalHistoryRequiresPairedConsistentFields(t *testing.T) {
	const event = `{"id":"dismissal-event:a","created_at":"2026-01-02T03:00:00Z","previous_review_state":"APPROVED","review_id":null}`
	tests := []struct {
		name, fields, status string
		count                int
		valid                bool
	}{
		{"legacy both absent", "", "not_collected", 0, true},
		{"empty collected", `,"review_dismissal_events":[],"review_dismissal_history_status":"collected"`, "collected", 0, true},
		{"empty uncollected", `,"review_dismissal_events":[],"review_dismissal_history_status":"not_collected"`, "not_collected", 0, true},
		{"collected event", `,"review_dismissal_events":[` + event + `],"review_dismissal_history_status":"collected"`, "collected", 1, true},
		{"events only empty", `,"review_dismissal_events":[]`, "", 0, false},
		{"events only populated", `,"review_dismissal_events":[` + event + `]`, "", 0, false},
		{"status only", `,"review_dismissal_history_status":"not_collected"`, "", 0, false},
		{"empty status", `,"review_dismissal_events":[],"review_dismissal_history_status":""`, "", 0, false},
		{"null status", `,"review_dismissal_events":[],"review_dismissal_history_status":null`, "", 0, false},
		{"null events", `,"review_dismissal_events":null,"review_dismissal_history_status":"collected"`, "", 0, false},
		{"unknown status", `,"review_dismissal_events":[],"review_dismissal_history_status":"partial"`, "", 0, false},
		{"uncollected with event", `,"review_dismissal_events":[` + event + `],"review_dismissal_history_status":"not_collected"`, "", 0, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			item, err := decodePullRequestCore(`{"id":"pr:PR_node","number":10,"created_at":"2026-01-01T00:00:00Z"`+tc.fields+`}`, "pr:PR_node", 10)
			if !tc.valid {
				if Code(err) != "DATABASE_ERROR" {
					t.Fatalf("expected DATABASE_ERROR, got %v", err)
				}
				return
			}
			if err != nil || item.ReviewDismissalHistoryStatus != tc.status || item.ReviewDismissalEvents == nil || len(item.ReviewDismissalEvents) != tc.count {
				t.Fatalf("incorrect dismissal history: %v", err)
			}
		})
	}
}

func TestDecodeDismissalHistoryRejectsInvalidEvents(t *testing.T) {
	const valid = `{"id":"dismissal-event:a","created_at":"2026-01-02T03:00:00Z","previous_review_state":"APPROVED","review_id":"review:a"}`
	cases := []struct {
		name, events string
		valid        bool
	}{
		{"valid", valid, true},
		{"null", "null", false},
		{"empty object", "{}", false},
		{"invalid event id", strings.Replace(valid, "dismissal-event:a", "invalid", 1), false},
		{"invalid time", strings.Replace(valid, "2026-01-02T03:00:00Z", "bad", 1), false},
		{"time before pr", strings.Replace(valid, "2026-01-02T03:00:00Z", "2025-01-02T03:00:00Z", 1), false},
		{"invalid state", strings.Replace(valid, "APPROVED", "UNKNOWN", 1), false},
		{"invalid review id", strings.Replace(valid, "review:a", "bad", 1), false},
		{"missing review id", strings.Replace(valid, `,"review_id":"review:a"`, "", 1), false},
		{"duplicate id", valid + "," + valid, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			core := `{"id":"pr:PR_node","number":10,"created_at":"2026-01-01T00:00:00Z","review_dismissal_events":[` + tc.events + `],"review_dismissal_history_status":"collected"}`
			_, err := decodePullRequestCore(core, "pr:PR_node", 10)
			if tc.valid && err != nil {
				t.Fatalf("valid event rejected: %v", err)
			}
			if !tc.valid && Code(err) != "DATABASE_ERROR" {
				t.Fatalf("invalid event not rejected: %v", err)
			}
		})
	}
	item := pullrequests.PullRequest{ReviewDismissalEvents: make([]pullrequests.ReviewDismissalEvent, 10001)}
	if validStoredDismissalEvents(item) {
		t.Fatal("more than 10000 events accepted")
	}
}
