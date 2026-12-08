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

func reviewDismissalEventMigration() migration {
	return migration{version: 6, apply: func(ctx context.Context, tx *sql.Tx) error {
		for _, statement := range []string{
			`ALTER TABLE pr_snapshot_items ADD COLUMN dismissal_storage TEXT NOT NULL DEFAULT 'inline' CHECK(dismissal_storage IN ('inline','relations'))`,
			`CREATE TABLE pr_dismissal_events (id TEXT PRIMARY KEY, pr_id TEXT NOT NULL REFERENCES pr_entities(id))`,
			`CREATE TABLE pr_snapshot_dismissal_events (snapshot_id TEXT NOT NULL, pr_id TEXT NOT NULL, event_id TEXT NOT NULL REFERENCES pr_dismissal_events(id), created_at TEXT NOT NULL, previous_review_state TEXT NOT NULL, review_id TEXT, PRIMARY KEY(snapshot_id,pr_id,event_id), FOREIGN KEY(snapshot_id,pr_id) REFERENCES pr_snapshot_items(snapshot_id,pr_id))`,
		} {
			if _, err := tx.ExecContext(ctx, statement); err != nil {
				return err
			}
		}
		// Index IDs in older inline histories before new snapshots can claim
		// them. The migration and all inserts share the same transaction.
		rows, err := tx.QueryContext(ctx, `SELECT CASE WHEN typeof(pr_id)='text' AND length(CAST(pr_id AS BLOB))<=259 THEN pr_id END, number, CASE WHEN typeof(data)='text' AND length(CAST(data AS BLOB))<=1048576 THEN data END FROM pr_snapshot_items`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id, data sql.NullString
			var number int
			if err := rows.Scan(&id, &number, &data); err != nil {
				return err
			}
			if !id.Valid || !data.Valid {
				return failure("DATABASE_ERROR")
			}
			item, err := decodePullRequestCore(data.String, id.String, number)
			if err != nil {
				return err
			}
			for _, event := range item.ReviewDismissalEvents {
				if _, err = tx.ExecContext(ctx, "INSERT INTO pr_dismissal_events(id,pr_id) VALUES(?,?) ON CONFLICT(id) DO NOTHING", event.ID, item.ID); err != nil {
					return err
				}
				var owner string
				if err = tx.QueryRowContext(ctx, "SELECT pr_id FROM pr_dismissal_events WHERE id=?", event.ID).Scan(&owner); err != nil {
					return err
				}
				if owner != item.ID {
					return failure("DATABASE_ERROR")
				}
			}
		}
		if err := rows.Err(); err != nil {
			return err
		}
		return nil
	}}
}
