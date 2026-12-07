package workspace

import (
	"context"
	"database/sql"
)

func issueMigration() migration {
	return migration{version: 2, apply: func(ctx context.Context, tx *sql.Tx) error {
		statements := []string{
			`CREATE TABLE issue_repositories (id TEXT PRIMARY KEY, owner TEXT NOT NULL, name TEXT NOT NULL)`,
			`CREATE TABLE issue_entities (id TEXT PRIMARY KEY, repository_id TEXT NOT NULL REFERENCES issue_repositories(id), number INTEGER NOT NULL CHECK(number>0), UNIQUE(repository_id, number))`,
			`CREATE TABLE issue_labels (id TEXT PRIMARY KEY)`,
			`CREATE TABLE issue_assignees (id TEXT PRIMARY KEY)`,
			`CREATE TABLE issue_milestones (id TEXT PRIMARY KEY)`,
			`CREATE TABLE issue_types (id TEXT PRIMARY KEY)`,
			`CREATE TABLE issue_snapshots (id TEXT PRIMARY KEY, repository_id TEXT NOT NULL REFERENCES issue_repositories(id), owner TEXT NOT NULL, repository_name TEXT NOT NULL, type_capability TEXT NOT NULL, content_digest BLOB NOT NULL, created_at TEXT NOT NULL, UNIQUE(repository_id, content_digest))`,
			`CREATE TABLE issue_observations (sequence INTEGER PRIMARY KEY AUTOINCREMENT, snapshot_id TEXT NOT NULL REFERENCES issue_snapshots(id), observed_at TEXT NOT NULL)`,
			`CREATE TABLE issue_snapshot_items (snapshot_id TEXT NOT NULL REFERENCES issue_snapshots(id), issue_id TEXT NOT NULL REFERENCES issue_entities(id), number INTEGER NOT NULL, title TEXT NOT NULL, state TEXT NOT NULL, state_reason TEXT, type_id TEXT REFERENCES issue_types(id), type_name TEXT, type_status TEXT NOT NULL, mapped_type TEXT, created_at TEXT NOT NULL, updated_at TEXT NOT NULL, closed_at TEXT, milestone_id TEXT REFERENCES issue_milestones(id), milestone_number INTEGER, milestone_title TEXT, milestone_open INTEGER, milestone_closed INTEGER, body TEXT, PRIMARY KEY(snapshot_id, issue_id))`,
			`CREATE TABLE issue_snapshot_labels (snapshot_id TEXT NOT NULL, issue_id TEXT NOT NULL, label_id TEXT NOT NULL REFERENCES issue_labels(id), name TEXT NOT NULL, color TEXT NOT NULL, PRIMARY KEY(snapshot_id, issue_id, label_id), FOREIGN KEY(snapshot_id, issue_id) REFERENCES issue_snapshot_items(snapshot_id, issue_id))`,
			`CREATE TABLE issue_snapshot_assignees (snapshot_id TEXT NOT NULL, issue_id TEXT NOT NULL, assignee_id TEXT NOT NULL REFERENCES issue_assignees(id), login TEXT NOT NULL, PRIMARY KEY(snapshot_id, issue_id, assignee_id), FOREIGN KEY(snapshot_id, issue_id) REFERENCES issue_snapshot_items(snapshot_id, issue_id))`,
			`CREATE INDEX issue_snapshot_items_number ON issue_snapshot_items(snapshot_id, number)`,
			`CREATE INDEX issue_observations_snapshot ON issue_observations(snapshot_id, sequence)`,
		}
		for _, statement := range statements {
			if _, err := tx.ExecContext(ctx, statement); err != nil {
				return err
			}
		}
		return nil
	}}
}
