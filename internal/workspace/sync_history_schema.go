package workspace

import (
	"context"
	"database/sql"
)

func issueSyncHistoryMigration() migration {
	return migration{version: 5, apply: func(ctx context.Context, tx *sql.Tx) error {
		for _, statement := range []string{
			`CREATE TABLE issue_sync_versions (issue_id TEXT NOT NULL, digest BLOB NOT NULL CHECK(length(digest)=32), snapshot_id TEXT NOT NULL, PRIMARY KEY(issue_id,digest), FOREIGN KEY(snapshot_id,issue_id) REFERENCES issue_snapshot_items(snapshot_id,issue_id))`,
			`CREATE TABLE issue_sync_changes (run_id TEXT NOT NULL REFERENCES issue_sync_runs(id), issue_id TEXT NOT NULL REFERENCES issue_entities(id), previous_digest BLOB, current_digest BLOB NOT NULL CHECK(length(current_digest)=32), observed_at TEXT NOT NULL, PRIMARY KEY(run_id,issue_id), FOREIGN KEY(issue_id,previous_digest) REFERENCES issue_sync_versions(issue_id,digest), FOREIGN KEY(issue_id,current_digest) REFERENCES issue_sync_versions(issue_id,digest), CHECK(previous_digest IS NULL OR (length(previous_digest)=32 AND previous_digest<>current_digest)))`,
			`CREATE TABLE issue_sync_history_coverage (run_id TEXT PRIMARY KEY REFERENCES issue_sync_runs(id), baseline_sequence INTEGER NOT NULL, previous_checkpoint_sequence INTEGER, status TEXT NOT NULL CHECK(status IN ('baseline_comparison','intervening_observations')))`,
			`CREATE INDEX issue_sync_changes_issue ON issue_sync_changes(issue_id,observed_at)`,
		} {
			if _, err := tx.ExecContext(ctx, statement); err != nil {
				return err
			}
		}
		return nil
	}}
}
