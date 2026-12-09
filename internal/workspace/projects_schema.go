package workspace

import (
	"context"
	"database/sql"
)

// projectMigration retains each normalized schema and its observation history.
func projectMigration() migration {
	return migration{version: 4, apply: func(ctx context.Context, tx *sql.Tx) error {
		for _, statement := range []string{
			`CREATE TABLE project_entities (id TEXT PRIMARY KEY, workspace_id TEXT NOT NULL REFERENCES workspace(id), owner TEXT NOT NULL, owner_type TEXT NOT NULL, number INTEGER NOT NULL CHECK(number > 0), UNIQUE(workspace_id,owner,owner_type,number))`,
			`CREATE TABLE project_snapshots (id TEXT PRIMARY KEY, project_id TEXT NOT NULL REFERENCES project_entities(id), content_digest BLOB NOT NULL, content_json BLOB NOT NULL, created_at TEXT NOT NULL, UNIQUE(project_id,content_digest))`,
			`CREATE TABLE project_observations (sequence INTEGER PRIMARY KEY AUTOINCREMENT, snapshot_id TEXT NOT NULL REFERENCES project_snapshots(id), observed_at TEXT NOT NULL)`,
			`CREATE INDEX project_observations_snapshot ON project_observations(snapshot_id,sequence)`,
		} {
			if _, err := tx.ExecContext(ctx, statement); err != nil {
				return err
			}
		}
		return nil
	}}
}

// Legacy observations have no row and retain unknown mapping provenance.
func projectMappingMigration() migration {
	return migration{version: 5, apply: func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `CREATE TABLE project_observation_mappings (observation_sequence INTEGER PRIMARY KEY REFERENCES project_observations(sequence), selectors_json BLOB NOT NULL, mappings_json BLOB NOT NULL)`)
		return err
	}}
}
