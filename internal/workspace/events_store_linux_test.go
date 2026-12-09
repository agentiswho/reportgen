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

func TestSaveTimelineHonorsCanceledContextBeforeWorkspaceAccess(t *testing.T) {
	scope, snapshot := timelineFixture()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	result, err := SaveTimeline(ctx, Options{Path: t.TempDir()}, scope, snapshot, time.Now())
	if !errors.Is(err, context.Canceled) || result.RunID != "" {
		t.Fatal("canceled save did not stop before workspace access", err)
	}
	deadline, release := context.WithDeadline(context.Background(), time.Unix(1, 0))
	defer release()
	result, err = SaveTimeline(deadline, Options{Path: t.TempDir()}, scope, snapshot, time.Now())
	if !errors.Is(err, context.DeadlineExceeded) || result.RunID != "" {
		t.Fatal("expired save did not stop before workspace access", err)
	}
}

func TestObservedTimelineMigrationPreservesEvidence(t *testing.T) {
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
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO issue_repositories(id,owner,name) VALUES('101','example','app')`,
		`INSERT INTO issue_entities(id,repository_id,number) VALUES('1','101',10)`,
		`INSERT INTO timeline_event_entities(id,repository_id,issue_id,event_type,occurred_at) VALUES('legacy','101','1','closed','2026-01-01T00:00:00Z')`,
		`INSERT INTO timeline_event_versions(id,event_id,content_digest,content_json) VALUES('v','legacy',x'01',x'7b7d')`,
		`INSERT INTO timeline_event_runs(id,repository_id,issue_id,observed_at,coverage) VALUES('r','101','1','2026-01-02T00:00:00Z','selected_types_only')`,
		`INSERT INTO timeline_event_run_items(run_id,event_id,version_id) VALUES('r','legacy','v')`,
	} {
		if _, err = db.db.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()
	root.Close()
	plan := append([]migration(nil), full...)
	actual := plan[4].apply
	plan[4].apply = func(ctx context.Context, tx *sql.Tx) error {
		if err := actual(ctx, tx); err != nil {
			return err
		}
		return errors.New("synthetic migration failure")
	}
	if _, err = upgradeWith(ctx, Options{Path: dir}, plan); Code(err) != "MIGRATION_FAILED" {
		t.Fatal("failed migration accepted", err)
	}
	if _, err = showVersion(ctx, Options{Path: dir}, 4); err != nil {
		t.Fatal("version four rollback failed", err)
	}
	if _, err = Upgrade(ctx, Options{Path: dir}); err != nil {
		t.Fatal("upgrade failed", err)
	}
	scope, data := timelineFixture()
	data.Events = []events.Event{{ID: "observed", Type: "closed", Origin: "snapshot_diff", Precision: "observed_only", ObservedAt: "2026-01-03T00:00:00Z", SubjectStatus: "not_applicable"}}
	opts := Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}
	if _, err = SaveTimeline(ctx, opts, scope, data, time.Date(2026, 1, 3, 0, 1, 0, 0, time.UTC)); err != nil {
		t.Fatal("observed event rejected", err)
	}
	store, err := openIssueStore(ctx, opts, false)
	if err != nil {
		t.Fatal(err)
	}
	defer store.close()
	rows, err := store.db.db.QueryContext(ctx, `PRAGMA foreign_key_check`)
	if err != nil {
		t.Fatal(err)
	}
	if rows.Next() {
		rows.Close()
		t.Fatal("foreign key integrity lost")
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		t.Fatal(err)
	}
	rows.Close()
	var occurred sql.NullString
	var raw []byte
	if err = store.db.db.QueryRowContext(ctx, `SELECT e.occurred_at,v.content_json FROM timeline_event_entities e JOIN timeline_event_versions v ON v.event_id=e.id WHERE e.id='observed'`).Scan(&occurred, &raw); err != nil || occurred.Valid {
		t.Fatal("occurrence was fabricated", err)
	}
	var object map[string]any
	if json.Unmarshal(raw, &object) != nil || object["occurred_at"] != nil || object["observed_at"] != "2026-01-03T00:00:00Z" {
		t.Fatal("observed evidence malformed")
	}
	var n int
	if err = store.db.db.QueryRowContext(ctx, `SELECT count(*) FROM timeline_event_run_items WHERE run_id='r' AND event_id='legacy' AND version_id='v'`).Scan(&n); err != nil || n != 1 {
		t.Fatal("legacy evidence lost", err)
	}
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

func TestTimelineSettingsRequireRetainedInScopeIssueAndBoundPrincipal(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app"}}); err != nil {
		t.Fatal(err)
	}
	opts := Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}
	if _, err := TimelineCollectionSettings(ctx, Options{Path: dir}, "app", 10); Code(err) != "WORKSPACE_PRINCIPAL_UNBOUND" {
		t.Fatal("unbound principal accepted", err)
	}
	if _, err := SaveIssues(ctx, opts, issueSnapshot("label"), time.Now()); err != nil {
		t.Fatal(err)
	}
	got, err := TimelineCollectionSettings(ctx, opts, "app", 10)
	if err != nil || got.Scope.RepositoryID != "101" || got.Scope.IssueID != "1" || got.Scope.IssueNumber != 10 || got.WorkspaceID == "" {
		t.Fatal("wrong retained issue", err)
	}
	if _, err = TimelineCollectionSettings(ctx, opts, "other", 10); Code(err) != "WORKSPACE_SCOPE_MISMATCH" {
		t.Fatal("out-of-scope repo accepted", err)
	}
	if _, err = TimelineCollectionSettings(ctx, opts, "app", 11); Code(err) != "SOURCE_NOT_RETAINED" {
		t.Fatal("missing issue accepted", err)
	}
	wrong := opts
	wrong.Principal = &Principal{Host: "github.com", ID: "101"}
	if _, err = TimelineCollectionSettings(ctx, wrong, "app", 10); Code(err) != "WORKSPACE_PRINCIPAL_MISMATCH" {
		t.Fatal("different source principal accepted", err)
	}
}

func TestTimelineSettingsHandleGitHubCasingAndRejectAmbiguousIdentity(t *testing.T) {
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
	discovery := repositorySnapshot("App")
	discovery.Repositories[0].Owner = "Example"
	discovery.Repositories[0].URL = "https://github.com/Example/App"
	if _, err := SaveRepositories(ctx, opts, discovery, time.Now()); err != nil {
		t.Fatal(err)
	}
	settings, err := TimelineCollectionSettings(ctx, opts, "app", 10)
	if err != nil || settings.Scope.RepositoryID != "101" || settings.Scope.IssueID != "1" {
		t.Fatal("case-insensitive lookup failed", err)
	}
	scope, data := timelineFixture()
	if _, err = SaveTimeline(ctx, opts, scope, data, time.Now()); err != nil {
		t.Fatal("mixed-case source was rejected", err)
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
	if _, err = db.db.ExecContext(ctx, `INSERT INTO issue_repositories(id,owner,name) VALUES('102','example','APP')`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	root.Close()
	if _, err = TimelineCollectionSettings(ctx, opts, "app", 10); Code(err) != "SOURCE_INCONSISTENT" {
		t.Fatal("ambiguous repository without matching issue selected", err)
	}
	if _, err = SaveTimeline(ctx, opts, scope, data, time.Now()); Code(err) != "SOURCE_INCONSISTENT" {
		t.Fatal("new ambiguity during collection was ignored", err)
	}
	store, err := openIssueStore(ctx, opts, false)
	if err != nil {
		t.Fatal(err)
	}
	var count int
	if err = store.db.db.QueryRowContext(ctx, `SELECT count(*) FROM timeline_event_runs`).Scan(&count); err != nil || count != 1 {
		t.Fatal("ambiguous source wrote a run", err)
	}
	store.close()
	root, err = os.OpenRoot(filepath.Join(dir, ".reportgen", "store"))
	if err != nil {
		t.Fatal(err)
	}
	db, err = openDatabase(ctx, root, false, time.Second)
	if err != nil {
		root.Close()
		t.Fatal(err)
	}
	if _, err = db.db.ExecContext(ctx, `INSERT INTO issue_entities(id,repository_id,number) VALUES('2','102',10)`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	root.Close()
	if _, err = TimelineCollectionSettings(ctx, opts, "app", 10); Code(err) != "SOURCE_INCONSISTENT" {
		t.Fatal("ambiguous repository with matching issue selected", err)
	}
}
