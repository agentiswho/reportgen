package workspace

import (
	"context"
	"database/sql"
)

func eventMigration() migration {
	return migration{version: 4, apply: func(ctx context.Context, tx *sql.Tx) error {
		for _, statement := range []string{
			`CREATE TABLE timeline_event_entities (id TEXT PRIMARY KEY, repository_id TEXT NOT NULL REFERENCES issue_repositories(id), issue_id TEXT NOT NULL REFERENCES issue_entities(id), event_type TEXT NOT NULL, occurred_at TEXT NOT NULL, subject_key TEXT)`,
			`CREATE TABLE timeline_event_versions (id TEXT PRIMARY KEY, event_id TEXT NOT NULL REFERENCES timeline_event_entities(id), content_digest BLOB NOT NULL, content_json BLOB NOT NULL, UNIQUE(event_id,content_digest), UNIQUE(id,event_id))`,
			`CREATE TABLE timeline_event_runs (id TEXT PRIMARY KEY, repository_id TEXT NOT NULL REFERENCES issue_repositories(id), issue_id TEXT NOT NULL REFERENCES issue_entities(id), observed_at TEXT NOT NULL, coverage TEXT NOT NULL, since TEXT)`,
			`CREATE TABLE timeline_event_run_items (run_id TEXT NOT NULL REFERENCES timeline_event_runs(id), event_id TEXT NOT NULL REFERENCES timeline_event_entities(id), version_id TEXT NOT NULL, PRIMARY KEY(run_id,event_id), FOREIGN KEY(version_id,event_id) REFERENCES timeline_event_versions(id,event_id))`,
			`CREATE INDEX timeline_event_runs_issue ON timeline_event_runs(issue_id,observed_at)`,
		} {
			if _, err := tx.ExecContext(ctx, statement); err != nil {
				return err
			}
		}
		return nil
	}}
}

func observedEventMigration() migration {
	return migration{version: 5, apply: func(ctx context.Context, tx *sql.Tx) error {
		for _, statement := range []string{
			`CREATE TABLE timeline_event_entities_new (id TEXT PRIMARY KEY, repository_id TEXT NOT NULL REFERENCES issue_repositories(id), issue_id TEXT NOT NULL REFERENCES issue_entities(id), event_type TEXT NOT NULL, occurred_at TEXT, subject_key TEXT)`,
			`INSERT INTO timeline_event_entities_new SELECT * FROM timeline_event_entities`,
			`CREATE TABLE timeline_event_versions_new (id TEXT PRIMARY KEY, event_id TEXT NOT NULL REFERENCES timeline_event_entities_new(id), content_digest BLOB NOT NULL, content_json BLOB NOT NULL, UNIQUE(event_id,content_digest), UNIQUE(id,event_id))`,
			`INSERT INTO timeline_event_versions_new SELECT * FROM timeline_event_versions`,
			`CREATE TABLE timeline_event_run_items_new (run_id TEXT NOT NULL REFERENCES timeline_event_runs(id), event_id TEXT NOT NULL REFERENCES timeline_event_entities_new(id), version_id TEXT NOT NULL, PRIMARY KEY(run_id,event_id), FOREIGN KEY(version_id,event_id) REFERENCES timeline_event_versions_new(id,event_id))`,
			`INSERT INTO timeline_event_run_items_new SELECT * FROM timeline_event_run_items`,
			`DROP TABLE timeline_event_run_items`, `DROP TABLE timeline_event_versions`, `DROP TABLE timeline_event_entities`,
			`ALTER TABLE timeline_event_entities_new RENAME TO timeline_event_entities`,
			`ALTER TABLE timeline_event_versions_new RENAME TO timeline_event_versions`,
			`ALTER TABLE timeline_event_run_items_new RENAME TO timeline_event_run_items`,
		} {
			if _, err := tx.ExecContext(ctx, statement); err != nil {
				return err
			}
		}
		return nil
	}}
}

func observationDiffMigration() migration {
	return migration{version: 6, apply: func(ctx context.Context, tx *sql.Tx) error {
		for _, statement := range []string{
			`CREATE TABLE observation_diff_coverage (observation_sequence INTEGER PRIMARY KEY REFERENCES issue_observations(sequence), previous_sequence INTEGER REFERENCES issue_observations(sequence), coverage TEXT NOT NULL CHECK(coverage IN ('baseline','observed_only','clock_regressed','event_limit')))`,
			`CREATE TABLE observation_diff_events (id TEXT PRIMARY KEY, previous_sequence INTEGER NOT NULL REFERENCES issue_observations(sequence), observation_sequence INTEGER NOT NULL REFERENCES issue_observations(sequence), repository_id TEXT NOT NULL REFERENCES issue_repositories(id), issue_id TEXT NOT NULL REFERENCES issue_entities(id), field TEXT NOT NULL CHECK(field IN ('state','milestone','label','assignee')), subject_id TEXT NOT NULL, previous_value TEXT, new_value TEXT, occurred_at TEXT, observed_at TEXT NOT NULL, origin TEXT NOT NULL CHECK(origin='snapshot_diff'), precision TEXT NOT NULL CHECK(precision='observed_only'), coverage TEXT NOT NULL CHECK(coverage='observed_only'), CHECK(occurred_at IS NULL), UNIQUE(previous_sequence,observation_sequence,issue_id,field,subject_id))`,
			`CREATE INDEX observation_diff_events_issue ON observation_diff_events(issue_id,observation_sequence)`,
		} {
			if _, err := tx.ExecContext(ctx, statement); err != nil {
				return err
			}
		}
		return nil
	}}
}
