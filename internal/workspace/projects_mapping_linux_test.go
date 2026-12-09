//go:build linux

package workspace

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/agentiswho/reportgen/internal/projects"
)

func TestProjectObservationsRetainTheirOwnMapping(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "user", Projects: []int{7}}); err != nil {
		t.Fatal(err)
	}
	opts := Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}
	configPath := filepath.Join(dir, "reportgen.yaml")
	original, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	setMapping := func(id string) {
		t.Helper()
		data := append(append([]byte(nil), original...), []byte("\nmapping:\n  default_project_fields:\n    status: {id: "+id+"}\n")...)
		if err := os.WriteFile(configPath, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	setMapping("fieldA")
	settings, err := ProjectCollectionSettings(ctx, opts, "example", "user", 7)
	if err != nil {
		t.Fatal(err)
	}
	_, snapshot := projectFixture()
	first, err := SaveProjectSchemaWithMappings(ctx, opts, settings, snapshot, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	setMapping("fieldB")
	if _, err = SaveProjectSchemaWithMappings(ctx, opts, settings, snapshot, time.Now()); Code(err) != "WORKSPACE_CONFIG_CONFLICT" {
		t.Fatalf("changed mapping accepted: %v", err)
	}
	settings, err = ProjectCollectionSettings(ctx, opts, "example", "user", 7)
	if err != nil {
		t.Fatal(err)
	}
	second, err := SaveProjectSchemaWithMappings(ctx, opts, settings, snapshot, time.Now())
	if err != nil || second.SnapshotID != first.SnapshotID {
		t.Fatalf("identical source schema should be reused: %v", err)
	}
	store, err := openIssueStore(ctx, opts, false)
	if err != nil {
		t.Fatal(err)
	}
	defer store.close()
	rows, err := store.db.db.QueryContext(ctx, `SELECT mappings_json FROM project_observation_mappings ORDER BY observation_sequence`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var raw []byte
		var mappings map[string]projects.Mapping
		if err := rows.Scan(&raw); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(raw, &mappings); err != nil {
			t.Fatal(err)
		}
		if mappings["status"].FieldID == nil {
			t.Fatal("missing mapped field")
		}
		got = append(got, *mappings["status"].FieldID)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0] != "fieldA" || got[1] != "fieldB" {
		t.Fatalf("mapping history: %v", got)
	}
}

func TestProjectMappingMigrationLeavesLegacyProvenanceUnknown(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	full := migrations
	migrations = append([]migration(nil), full[:4]...)
	created, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "user", Projects: []int{7}})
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
	_, err = db.db.ExecContext(ctx, `INSERT INTO project_entities(id,workspace_id,owner,owner_type,number) VALUES('projectA',?,'example','user',7)`, created.WorkspaceID)
	if err == nil {
		_, err = db.db.ExecContext(ctx, `INSERT INTO project_snapshots(id,project_id,content_digest,content_json,created_at) VALUES('old','projectA',X'00','{}','2026-01-01T00:00:00Z')`)
	}
	if err == nil {
		_, err = db.db.ExecContext(ctx, `INSERT INTO project_observations(snapshot_id,observed_at) VALUES('old','2026-01-01T00:00:00Z')`)
	}
	db.Close()
	root.Close()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = Upgrade(ctx, Options{Path: dir}); err != nil {
		t.Fatal(err)
	}
	root, err = os.OpenRoot(filepath.Join(dir, ".reportgen", "store"))
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	db, err = openDatabase(ctx, root, true, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var observations, mappings int
	if err = db.db.QueryRowContext(ctx, `SELECT count(*) FROM project_observations WHERE snapshot_id='old'`).Scan(&observations); err != nil {
		t.Fatal(err)
	}
	if err = db.db.QueryRowContext(ctx, `SELECT count(*) FROM project_observation_mappings`).Scan(&mappings); err != nil {
		t.Fatal(err)
	}
	if observations != 1 || mappings != 0 {
		t.Fatal("legacy mapping provenance was fabricated or observation lost")
	}
}

func TestProjectMappingFailureRollsBackObservation(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "user", Projects: []int{7}}); err != nil {
		t.Fatal(err)
	}
	opts := Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}
	settings, err := ProjectCollectionSettings(ctx, opts, "example", "user", 7)
	if err != nil {
		t.Fatal(err)
	}
	store, err := openIssueStore(ctx, opts, true)
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.db.db.ExecContext(ctx, `CREATE TRIGGER reject_mapping BEFORE INSERT ON project_observation_mappings BEGIN SELECT RAISE(ABORT, 'synthetic failure'); END`)
	store.close()
	if err != nil {
		t.Fatal(err)
	}
	_, snapshot := projectFixture()
	if _, err = SaveProjectSchemaWithMappings(ctx, opts, settings, snapshot, time.Now()); err == nil {
		t.Fatal("mapping insertion failure was ignored")
	}
	store, err = openIssueStore(ctx, opts, false)
	if err != nil {
		t.Fatal(err)
	}
	defer store.close()
	for _, query := range []string{`SELECT count(*) FROM project_entities`, `SELECT count(*) FROM project_snapshots`, `SELECT count(*) FROM project_observations`, `SELECT count(*) FROM project_observation_mappings`, `SELECT count(*) FROM source_scope WHERE principal_id IS NOT NULL`} {
		var count int
		if err = store.db.db.QueryRowContext(ctx, query).Scan(&count); err != nil || count != 0 {
			t.Fatalf("failed collection left retained state: count=%d, error=%v", count, err)
		}
	}
}
