//go:build linux

package workspace

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/agentiswho/reportgen/internal/events"
)

func timelineFixture() (events.Scope, events.Snapshot) {
	scope := events.Scope{Host: "github.com", Owner: "example", Repository: "app", RepositoryID: "101", IssueID: "1", IssueNumber: 10}
	data := events.Snapshot{RepositoryID: "101", IssueID: "1", IssueNumber: 10, Coverage: "selected_types_only", Events: []events.Event{
		{ID: "eventA", Type: "closed", OccurredAt: "2026-01-01T00:00:00Z", Origin: "github_timeline", Precision: "exact", SubjectStatus: "not_applicable"},
		{ID: "eventB", Type: "labeled", OccurredAt: "2026-01-02T00:00:00Z", Origin: "github_timeline", Precision: "exact", SubjectStatus: "available", Subject: &events.Subject{Type: "label", ID: "labelA", Name: "Old", Color: "ffffff"}},
	}}
	return scope, data
}
func TestTimelinePersistencePreservesVersionsAndObservationScope(t *testing.T) {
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
	scope, snapshot := timelineFixture()
	now := time.Date(2026, 1, 3, 0, 0, 0, 0, time.UTC)
	first, err := SaveTimeline(ctx, opts, scope, snapshot, now)
	if err != nil {
		t.Fatal(err)
	}
	second, err := SaveTimeline(ctx, opts, scope, snapshot, now.Add(time.Minute))
	if err != nil || first.RunID == second.RunID || second.Count != 2 || second.Coverage != "selected_types_only" {
		t.Fatal("observation not retained", err)
	}
	snapshot.Events[1].Subject.Name = "Renamed"
	since := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	scope.Since = &since
	v := since.Format(time.RFC3339Nano)
	snapshot.Since = &v
	if _, err = SaveTimeline(ctx, opts, scope, snapshot, now.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	store, err := openIssueStore(ctx, opts, false)
	if err != nil {
		t.Fatal(err)
	}
	defer store.close()
	var n int
	for query, want := range map[string]int{`SELECT count(*) FROM timeline_event_entities`: 2, `SELECT count(*) FROM timeline_event_versions`: 3, `SELECT count(*) FROM timeline_event_runs`: 3, `SELECT count(*) FROM timeline_event_run_items`: 6, `SELECT count(*) FROM timeline_event_runs WHERE since IS NOT NULL`: 1} {
		if err = store.db.db.QueryRowContext(ctx, query).Scan(&n); err != nil || n != want {
			t.Fatal("wrong retained records", err)
		}
	}
	var raw []byte
	if err = store.db.db.QueryRowContext(ctx, `SELECT v.content_json FROM timeline_event_run_items i JOIN timeline_event_versions v ON v.id=i.version_id WHERE i.run_id=? AND i.event_id='eventB'`, first.RunID).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var old events.Event
	if json.Unmarshal(raw, &old) != nil || old.Subject == nil || old.Subject.Name != "Old" {
		t.Fatal("historical event version changed")
	}
}
func TestTimelinePersistenceRejectsIdentityAndSourceConflictsAtomically(t *testing.T) {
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
	scope, data := timelineFixture()
	if _, err := SaveTimeline(ctx, opts, scope, data, time.Now()); err != nil {
		t.Fatal(err)
	}
	data.Events[1].Subject.ID = "otherLabel"
	if _, err := SaveTimeline(ctx, opts, scope, data, time.Now()); Code(err) != "SOURCE_INCONSISTENT" {
		t.Fatal("changed event subject accepted", err)
	}
	data.Events[1].Subject.ID = "labelA"
	data.Events[0].Type = "reopened"
	if _, err := SaveTimeline(ctx, opts, scope, data, time.Now()); Code(err) != "SOURCE_INCONSISTENT" {
		t.Fatal("changed event type accepted", err)
	}
	data.Events[0].Type = "closed"
	other := opts
	other.Principal = &Principal{Host: "github.com", ID: "101"}
	if _, err := SaveTimeline(ctx, other, scope, data, time.Now()); Code(err) != "WORKSPACE_PRINCIPAL_MISMATCH" {
		t.Fatal("different source principal accepted", err)
	}
	wrong := scope
	wrong.Repository = "other"
	if _, err := SaveTimeline(ctx, opts, wrong, data, time.Now()); Code(err) != "WORKSPACE_SCOPE_MISMATCH" {
		t.Fatal("wrong source repository accepted", err)
	}
	store, err := openIssueStore(ctx, opts, false)
	if err != nil {
		t.Fatal(err)
	}
	defer store.close()
	var count int
	if err = store.db.db.QueryRowContext(ctx, `SELECT count(*) FROM timeline_event_runs`).Scan(&count); err != nil || count != 1 {
		t.Fatal("failed save left a run", err)
	}
}
func TestTimelineMigrationPreservesVersionThreeAndRollsBackFailure(t *testing.T) {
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
		t.Fatal(err)
	}
	if _, err = db.db.ExecContext(ctx, `INSERT INTO issue_entities(id,repository_id,number) VALUES('1','101',10)`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	root.Close()
	plan := append([]migration(nil), full...)
	actual := plan[3].apply
	plan[3].apply = func(ctx context.Context, tx *sql.Tx) error {
		if err := actual(ctx, tx); err != nil {
			return err
		}
		return errors.New("synthetic failure")
	}
	if _, err = upgradeWith(ctx, Options{Path: dir}, plan); Code(err) != "MIGRATION_FAILED" {
		t.Fatal("failed migration accepted", err)
	}
	if shown, err := showVersion(ctx, Options{Path: dir}, 3); err != nil || shown.WorkspaceID != created.WorkspaceID {
		t.Fatal("rollback failed", err)
	}
	upgraded, err := Upgrade(ctx, Options{Path: dir})
	if err != nil || upgraded.DatabaseSchemaVersion != schemaVersion {
		t.Fatal("upgrade failed", err)
	}
	opts := Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}
	scope, data := timelineFixture()
	if _, err = SaveTimeline(ctx, opts, scope, data, time.Now()); err != nil {
		t.Fatal("retained issue was lost", err)
	}
	backups, err := os.ReadDir(filepath.Join(dir, ".reportgen", "backups"))
	if err != nil || len(backups) != 2 {
		t.Fatal("migration backups missing", err)
	}
}
