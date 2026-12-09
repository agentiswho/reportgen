package workspace

import (
	"context"
	"database/sql"
)

func catalogMigration() migration {
	return migration{version: 4, apply: func(ctx context.Context, tx *sql.Tx) error {
		for _, statement := range []string{
			`CREATE TABLE catalog_snapshots (id TEXT PRIMARY KEY, repository_id TEXT NOT NULL REFERENCES issue_repositories(id), kind TEXT NOT NULL, content_digest BLOB NOT NULL, content_json BLOB NOT NULL, created_at TEXT NOT NULL, UNIQUE(repository_id,kind,content_digest))`,
			`CREATE TABLE catalog_observations (sequence INTEGER PRIMARY KEY AUTOINCREMENT, snapshot_id TEXT NOT NULL REFERENCES catalog_snapshots(id), observed_at TEXT NOT NULL)`,
			`CREATE INDEX catalog_observations_snapshot ON catalog_observations(snapshot_id,sequence)`,
		} {
			if _, err := tx.ExecContext(ctx, statement); err != nil {
				return err
			}
		}
		return nil
	}}
}
