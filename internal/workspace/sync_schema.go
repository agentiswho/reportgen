package workspace

import (
	"context"
	"database/sql"
)

func syncMigration() migration {
	return migration{version: 4, apply: func(ctx context.Context, tx *sql.Tx) error {
		for _, statement := range []string{
			`CREATE TABLE issue_sync_runs (id TEXT PRIMARY KEY, workspace_id TEXT NOT NULL REFERENCES workspace(id), repository_id TEXT NOT NULL REFERENCES issue_repositories(id), principal_id TEXT NOT NULL, config_digest BLOB NOT NULL, baseline_sequence INTEGER NOT NULL, baseline_snapshot_id TEXT NOT NULL REFERENCES issue_snapshots(id), previous_checkpoint_run_id TEXT, previous_watermark TEXT, previous_checkpoint_sequence INTEGER, previous_checkpoint_snapshot_id TEXT, mode TEXT NOT NULL CHECK(mode IN ('full','incremental')), started_at TEXT NOT NULL, source_date TEXT NOT NULL, clock_received_at TEXT NOT NULL, cutoff TEXT NOT NULL, overlap_ns INTEGER NOT NULL, since_at TEXT, status TEXT NOT NULL CHECK(status IN ('running','success','failed','cancelled')), completed_at TEXT, error_code TEXT, result_snapshot_id TEXT REFERENCES issue_snapshots(id), result_observation_sequence INTEGER, result_reused INTEGER CHECK(result_reused IN (0,1)))`,
			`CREATE TABLE issue_sync_checkpoints (workspace_id TEXT NOT NULL REFERENCES workspace(id), repository_id TEXT NOT NULL REFERENCES issue_repositories(id), watermark TEXT NOT NULL, run_id TEXT NOT NULL REFERENCES issue_sync_runs(id), observation_sequence INTEGER NOT NULL, snapshot_id TEXT NOT NULL REFERENCES issue_snapshots(id), PRIMARY KEY(workspace_id,repository_id))`,
			`CREATE INDEX issue_sync_runs_resource ON issue_sync_runs(workspace_id,repository_id,started_at)`,
			`CREATE UNIQUE INDEX issue_sync_runs_observation ON issue_sync_runs(result_observation_sequence) WHERE result_observation_sequence IS NOT NULL`,
		} {
			if _, err := tx.ExecContext(ctx, statement); err != nil {
				return err
			}
		}
		return nil
	}}
}
