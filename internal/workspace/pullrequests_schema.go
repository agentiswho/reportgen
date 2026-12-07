package workspace

import (
	"context"
	"database/sql"
)

func pullRequestMigration() migration {
	return migration{version: 4, apply: func(ctx context.Context, tx *sql.Tx) error {
		for _, statement := range []string{
			`CREATE TABLE pr_entities (id TEXT PRIMARY KEY, repository_id TEXT NOT NULL REFERENCES issue_repositories(id), number INTEGER NOT NULL CHECK(number>0), UNIQUE(repository_id,number))`,
			`CREATE TABLE pr_reviews (id TEXT PRIMARY KEY, pr_id TEXT NOT NULL REFERENCES pr_entities(id))`,
			`CREATE TABLE pr_requests (id TEXT PRIMARY KEY, pr_id TEXT NOT NULL REFERENCES pr_entities(id))`,
			`CREATE TABLE pr_snapshots (id TEXT PRIMARY KEY, repository_id TEXT NOT NULL REFERENCES issue_repositories(id), owner TEXT NOT NULL, repository_name TEXT NOT NULL, content_digest BLOB NOT NULL, created_at TEXT NOT NULL, UNIQUE(repository_id,content_digest))`,
			`CREATE TABLE pr_observations (sequence INTEGER PRIMARY KEY AUTOINCREMENT, snapshot_id TEXT NOT NULL REFERENCES pr_snapshots(id), observed_at TEXT NOT NULL)`,
			`CREATE TABLE pr_snapshot_items (snapshot_id TEXT NOT NULL REFERENCES pr_snapshots(id), pr_id TEXT NOT NULL REFERENCES pr_entities(id), number INTEGER NOT NULL, data TEXT NOT NULL, PRIMARY KEY(snapshot_id,pr_id))`,
			`CREATE TABLE pr_snapshot_labels (snapshot_id TEXT NOT NULL, pr_id TEXT NOT NULL, label_id TEXT NOT NULL REFERENCES issue_labels(id), name TEXT NOT NULL, color TEXT NOT NULL, PRIMARY KEY(snapshot_id,pr_id,label_id), FOREIGN KEY(snapshot_id,pr_id) REFERENCES pr_snapshot_items(snapshot_id,pr_id))`,
			`CREATE TABLE pr_snapshot_assignees (snapshot_id TEXT NOT NULL, pr_id TEXT NOT NULL, assignee_id TEXT NOT NULL REFERENCES issue_assignees(id), login TEXT NOT NULL, PRIMARY KEY(snapshot_id,pr_id,assignee_id), FOREIGN KEY(snapshot_id,pr_id) REFERENCES pr_snapshot_items(snapshot_id,pr_id))`,
			`CREATE TABLE pr_snapshot_reviews (snapshot_id TEXT NOT NULL, pr_id TEXT NOT NULL, review_id TEXT NOT NULL REFERENCES pr_reviews(id), state TEXT NOT NULL, created_at TEXT NOT NULL, submitted_at TEXT, author_type TEXT, author_login TEXT, PRIMARY KEY(snapshot_id,pr_id,review_id), FOREIGN KEY(snapshot_id,pr_id) REFERENCES pr_snapshot_items(snapshot_id,pr_id))`,
			`CREATE TABLE pr_snapshot_requests (snapshot_id TEXT NOT NULL, pr_id TEXT NOT NULL, request_id TEXT NOT NULL REFERENCES pr_requests(id), reviewer_id TEXT, reviewer_type TEXT, reviewer_name TEXT, requested_at TEXT, time_status TEXT NOT NULL, PRIMARY KEY(snapshot_id,pr_id,request_id), FOREIGN KEY(snapshot_id,pr_id) REFERENCES pr_snapshot_items(snapshot_id,pr_id))`,
			`CREATE INDEX pr_snapshot_items_number ON pr_snapshot_items(snapshot_id,number)`,
			`CREATE INDEX pr_observations_snapshot ON pr_observations(snapshot_id,sequence)`,
		} {
			if _, err := tx.ExecContext(ctx, statement); err != nil {
				return err
			}
		}
		return nil
	}}
}

func reviewRequestEventMigration() migration {
	return migration{version: 5, apply: func(ctx context.Context, tx *sql.Tx) error {
		for _, statement := range []string{
			`CREATE TABLE pr_request_events (id TEXT PRIMARY KEY, pr_id TEXT NOT NULL REFERENCES pr_entities(id))`,
			`CREATE TABLE pr_snapshot_request_events (snapshot_id TEXT NOT NULL, pr_id TEXT NOT NULL, event_id TEXT NOT NULL REFERENCES pr_request_events(id), action TEXT NOT NULL, created_at TEXT NOT NULL, reviewer_id TEXT, reviewer_type TEXT, reviewer_name TEXT, PRIMARY KEY(snapshot_id,pr_id,event_id), FOREIGN KEY(snapshot_id,pr_id) REFERENCES pr_snapshot_items(snapshot_id,pr_id))`,
		} {
			if _, err := tx.ExecContext(ctx, statement); err != nil {
				return err
			}
		}
		return nil
	}}
}
