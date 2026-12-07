package workspace

import (
	"context"
	"database/sql"
)

func repositoryMigration() migration {
	return migration{version: 3, apply: func(ctx context.Context, tx *sql.Tx) error {
		for _, statement := range []string{
			`CREATE TABLE repository_owners (workspace_id TEXT PRIMARY KEY REFERENCES workspace(id), owner_id TEXT NOT NULL)`,
			`CREATE TABLE repository_runs (id TEXT PRIMARY KEY, workspace_id TEXT NOT NULL REFERENCES workspace(id), host TEXT NOT NULL, owner TEXT NOT NULL, owner_type TEXT NOT NULL, owner_id TEXT NOT NULL, observed_at TEXT NOT NULL)`,
			`CREATE TABLE repository_run_items (run_id TEXT NOT NULL REFERENCES repository_runs(id), repository_id TEXT NOT NULL REFERENCES issue_repositories(id), owner TEXT NOT NULL, name TEXT NOT NULL, url TEXT NOT NULL, visibility TEXT NOT NULL, archived INTEGER NOT NULL CHECK(archived IN (0,1)), PRIMARY KEY(run_id,repository_id))`,
			`CREATE TABLE repository_current (repository_id TEXT PRIMARY KEY REFERENCES issue_repositories(id), owner TEXT NOT NULL, name TEXT NOT NULL, url TEXT NOT NULL, visibility TEXT NOT NULL, archived INTEGER NOT NULL CHECK(archived IN (0,1)), present INTEGER NOT NULL CHECK(present IN (0,1)), run_id TEXT NOT NULL REFERENCES repository_runs(id))`,
			`CREATE INDEX repository_current_present_name ON repository_current(present,name)`,
		} {
			if _, err := tx.ExecContext(ctx, statement); err != nil {
				return err
			}
		}
		return nil
	}}
}
