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

	"github.com/agentiswho/reportgen/internal/projects"
)

func projectFixture() (projects.Scope, projects.Snapshot) {
	stamp := "2026-01-01T00:00:00Z"
	scope := projects.Scope{Host: "github.com", Owner: "example", OwnerType: "user", Number: 7}
	snapshot := projects.Snapshot{ID: "projectA", Number: 7, Owner: "example", OwnerType: "user", Title: "Roadmap", URL: "https://github.com/users/example/projects/7", CreatedAt: stamp, UpdatedAt: stamp, Status: "complete", UnsupportedFieldTypes: []string{}, Fields: []projects.Field{
		{ID: "fieldA", Name: "Stage", Type: "ProjectV2SingleSelectField", DataType: "SINGLE_SELECT", CreatedAt: stamp, UpdatedAt: stamp, Options: []projects.Option{{ID: "optionA", Name: "Ready", Color: "BLUE"}}},
		{ID: "fieldB", Name: "Cycle", Type: "ProjectV2IterationField", DataType: "ITERATION", CreatedAt: stamp, UpdatedAt: stamp, Options: []projects.Option{}, Configuration: &projects.IterationConfig{Duration: 14, StartDay: 1, Iterations: []projects.Iteration{{ID: "iterA", Title: "Current", Start: "2026-01-01", EndExclusive: "2026-01-15", Duration: 14}}}},
	}}
	return scope, snapshot
}

func TestProjectSchemaPersistsImmutableObservations(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "user", Projects: []int{7}}); err != nil {
		t.Fatal(err)
	}
	opts := Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}
	scope, original := projectFixture()
	now := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	first, err := SaveProjectSchema(ctx, opts, scope, original, now)
	if err != nil {
		t.Fatal(err)
	}
	duplicate, err := SaveProjectSchema(ctx, opts, scope, original, now.Add(time.Minute))
	if err != nil || !duplicate.Reused || first.SnapshotID != duplicate.SnapshotID {
		t.Fatal("identical schema was not reused", err)
	}
	original.Fields[0].Options[0].Name = "Completed"
	changed, err := SaveProjectSchema(ctx, opts, scope, original, now.Add(2*time.Minute))
	if err != nil || changed.SnapshotID == first.SnapshotID {
		t.Fatal("changed schema was not retained", err)
	}
	store, err := openIssueStore(ctx, opts, false)
	if err != nil {
		t.Fatal(err)
	}
	defer store.close()
	var raw []byte
	var count int
	if err = store.db.db.QueryRowContext(ctx, "SELECT content_json FROM project_snapshots WHERE id=?", first.SnapshotID).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var retained projects.Snapshot
	if err = json.Unmarshal(raw, &retained); err != nil {
		t.Fatal(err)
	}
	if retained.Fields[0].Options[0].Name != "Ready" || retained.Fields[1].Configuration.Iterations[0].EndExclusive != "2026-01-15" {
		t.Fatal("historical option or iteration changed")
	}
	if err = store.db.db.QueryRowContext(ctx, "SELECT count(*) FROM project_observations").Scan(&count); err != nil || count != 3 {
		t.Fatal("observation history missing", err)
	}
}

func TestProjectSchemaRetainsObservationConsistency(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "user", Projects: []int{7}}); err != nil {
		t.Fatal(err)
	}
	opts := Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}
	scope, snapshot := projectFixture()
	legacy, err := SaveProjectSchema(ctx, opts, scope, snapshot, time.Now())
	if err != nil || legacy.ObservationConsistency != "unknown" {
		t.Fatal("legacy consistency was not unknown", err)
	}
	snapshot.ObservationConsistency = projects.ObservationNonAtomic
	current, err := SaveProjectSchema(ctx, opts, scope, snapshot, time.Now())
	if err != nil || current.ObservationConsistency != projects.ObservationNonAtomic || current.SnapshotID == legacy.SnapshotID {
		t.Fatal("new evidence was not retained separately", err)
	}
	repeat, err := SaveProjectSchema(ctx, opts, scope, snapshot, time.Now())
	if err != nil || !repeat.Reused || repeat.SnapshotID != current.SnapshotID {
		t.Fatal("identical evidence not reused", err)
	}
	store, err := openIssueStore(ctx, opts, false)
	if err != nil {
		t.Fatal(err)
	}
	defer store.close()
	for _, item := range []struct{ id, consistency string }{{legacy.SnapshotID, ""}, {current.SnapshotID, projects.ObservationNonAtomic}} {
		var raw []byte
		if err = store.db.db.QueryRowContext(ctx, "SELECT content_json FROM project_snapshots WHERE id=?", item.id).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		var retained projects.Snapshot
		if err = json.Unmarshal(raw, &retained); err != nil || retained.ObservationConsistency != item.consistency {
			t.Fatal("stored observation consistency changed", err)
		}
	}
}

func TestProjectSchemaRetainsUnknownScalarField(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "user", Projects: []int{7}}); err != nil {
		t.Fatal(err)
	}
	opts := Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}
	scope, snapshot := projectFixture()
	snapshot.Status = "partial"
	snapshot.UnsupportedFieldTypes = []string{"ProjectV2Field"}
	snapshot.UnsupportedFields = []projects.Field{{ID: "fieldFuture", Name: "New kind", Type: "ProjectV2Field", DataType: "FUTURE_KIND", CreatedAt: "2026-01-01T00:00:00Z", UpdatedAt: "2026-01-01T00:00:00Z"}}
	first, err := SaveProjectSchema(ctx, opts, scope, snapshot, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	again, err := SaveProjectSchema(ctx, opts, scope, snapshot, time.Now())
	if err != nil || !again.Reused || first.SnapshotID != again.SnapshotID {
		t.Fatal("identical partial evidence not reused", err)
	}
	store, err := openIssueStore(ctx, opts, false)
	if err != nil {
		t.Fatal(err)
	}
	defer store.close()
	var raw []byte
	if err = store.db.db.QueryRowContext(ctx, "SELECT content_json FROM project_snapshots WHERE id=?", first.SnapshotID).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var retained projects.Snapshot
	if json.Unmarshal(raw, &retained) != nil || retained.Status != "partial" || len(retained.UnsupportedFields) != 1 || retained.UnsupportedFields[0].ID != "fieldFuture" || retained.UnsupportedFields[0].DataType != "FUTURE_KIND" {
		t.Fatal("unsupported data type lost in storage")
	}
	if _, err = projects.Normalize(retained, scope); err != nil {
		t.Fatal("retained evidence cannot be normalized", err)
	}
}

func TestProjectSchemaRejectsScopeIdentityAndMalformedInput(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "user", Projects: []int{7}}); err != nil {
		t.Fatal(err)
	}
	opts := Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}
	scope, snapshot := projectFixture()
	badScope := scope
	badScope.Number = 8
	if _, err := SaveProjectSchema(ctx, opts, badScope, snapshot, time.Now()); Code(err) != "WORKSPACE_SCOPE_MISMATCH" {
		t.Fatal("unconfigured project accepted", err)
	}
	broken := snapshot
	broken.URL = "https://github.com/users/other/projects/7"
	if _, err := SaveProjectSchema(ctx, opts, scope, broken, time.Now()); Code(err) != "SOURCE_INVALID" {
		t.Fatal("wrong URL accepted", err)
	}
	if _, err := SaveProjectSchema(ctx, opts, scope, snapshot, time.Now()); err != nil {
		t.Fatal(err)
	}
	snapshot.ID = "projectB"
	if _, err := SaveProjectSchema(ctx, opts, scope, snapshot, time.Now()); Code(err) != "SOURCE_INCONSISTENT" {
		t.Fatal("changed project identity accepted", err)
	}
	opts.Principal.ID = "101"
	snapshot.ID = "projectA"
	if _, err := SaveProjectSchema(ctx, opts, scope, snapshot, time.Now()); Code(err) != "WORKSPACE_PRINCIPAL_MISMATCH" {
		t.Fatal("different principal accepted", err)
	}
}

func TestProjectMigrationPreservesVersionThreeAndRollsBackFailure(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	full := migrations
	migrations = append([]migration(nil), full[:3]...)
	created, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "user", Projects: []int{7}, Principal: &Principal{Host: "github.com", ID: "100"}})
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
	_, err = db.db.ExecContext(ctx, `INSERT INTO issue_repositories(id,owner,name) VALUES('101','example','app')`)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.db.ExecContext(ctx, `INSERT INTO issue_snapshots(id,repository_id,owner,repository_name,type_capability,content_digest,created_at) VALUES('old','101','example','app','unknown',X'00','2026-01-01T00:00:00Z')`)
	if err != nil {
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
		t.Fatal("migration did not fail", err)
	}
	if got, err := showVersion(ctx, Options{Path: dir}, 3); err != nil || got.WorkspaceID != created.WorkspaceID {
		t.Fatal("version three did not survive rollback", err)
	}
	root, err = os.OpenRoot(filepath.Join(dir, ".reportgen", "store"))
	if err != nil {
		t.Fatal(err)
	}
	db, err = openDatabase(ctx, root, true, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	var count int
	if err = db.db.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master WHERE type='table' AND name='project_snapshots'`).Scan(&count); err != nil || count != 0 {
		t.Fatal("failed migration left tables", err)
	}
	if err = db.db.QueryRowContext(ctx, `SELECT count(*) FROM issue_snapshots WHERE id='old'`).Scan(&count); err != nil || count != 1 {
		t.Fatal("rollback lost previous data", err)
	}
	db.Close()
	root.Close()
	upgraded, err := Upgrade(ctx, Options{Path: dir})
	if err != nil || upgraded.WorkspaceID != created.WorkspaceID || upgraded.DatabaseSchemaVersion != schemaVersion {
		t.Fatal("upgrade failed", err)
	}
	backups, err := os.ReadDir(filepath.Join(dir, ".reportgen", "backups"))
	if err != nil || len(backups) != 2 {
		t.Fatal("upgrade backups missing", err)
	}
	opts := Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}
	scope, snapshot := projectFixture()
	if _, err = SaveProjectSchema(ctx, opts, scope, snapshot, time.Now()); err != nil {
		t.Fatal("new schema unavailable after upgrade", err)
	}
	store, err := openIssueStore(ctx, opts, false)
	if err != nil {
		t.Fatal(err)
	}
	defer store.close()
	if err = store.db.db.QueryRowContext(ctx, `SELECT count(*) FROM issue_snapshots WHERE id='old'`).Scan(&count); err != nil || count != 1 {
		t.Fatal("upgrade lost previous data", err)
	}
}
