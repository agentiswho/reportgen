//go:build linux

package workspace

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"
)

// recordObservationDiff compares only issues present in both observations.
// Snapshot pagination is not atomic; these changes are observations, not a
// complete history or proof of the time at which a source change occurred.
func recordObservationDiff(ctx context.Context, tx *sql.Tx, repository, snapshot string, sequence int64, observed string) error {
	var previousSequence int64
	var previousSnapshot, previousObserved string
	err := tx.QueryRowContext(ctx, `SELECT o.sequence,CASE WHEN typeof(o.snapshot_id)='text' AND length(CAST(o.snapshot_id AS BLOB))=32 THEN o.snapshot_id END,CASE WHEN typeof(o.observed_at)='text' AND length(CAST(o.observed_at AS BLOB))<=64 THEN o.observed_at END FROM issue_observations o JOIN issue_snapshots s ON s.id=o.snapshot_id WHERE s.repository_id=? AND o.sequence<? ORDER BY o.sequence DESC LIMIT 1`, repository, sequence).Scan(&previousSequence, &previousSnapshot, &previousObserved)
	if errors.Is(err, sql.ErrNoRows) {
		_, err = tx.ExecContext(ctx, `INSERT INTO observation_diff_coverage(observation_sequence,coverage) VALUES(?,'baseline')`, sequence)
		return sqliteErrorIfNeeded(err)
	}
	if err != nil {
		return sqliteError(err)
	}
	if previousSequence <= 0 || previousSequence >= sequence {
		return failure("DATABASE_ERROR")
	}
	for _, ch := range previousSnapshot {
		if !(ch >= '0' && ch <= '9' || ch >= 'a' && ch <= 'f') {
			return failure("DATABASE_ERROR")
		}
	}
	oldTime, oldErr := time.Parse(time.RFC3339Nano, previousObserved)
	newTime, newErr := time.Parse(time.RFC3339Nano, observed)
	if oldErr != nil || newErr != nil {
		return failure("DATABASE_ERROR")
	}
	if newTime.Before(oldTime) {
		_, err = tx.ExecContext(ctx, `INSERT INTO observation_diff_coverage(observation_sequence,previous_sequence,coverage) VALUES(?,?,'clock_regressed')`, sequence, previousSequence)
		return sqliteErrorIfNeeded(err)
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO observation_diff_coverage(observation_sequence,previous_sequence,coverage) VALUES(?,?,'observed_only')`, sequence, previousSequence); err != nil {
		return sqliteError(err)
	}
	if snapshot == previousSnapshot {
		return nil
	}
	query := `WITH paired AS (
	 SELECT p.issue_id,p.state oldstate,n.state newstate,p.milestone_id oldmilestone,n.milestone_id newmilestone
	 FROM issue_snapshot_items p JOIN issue_snapshot_items n ON n.issue_id=p.issue_id WHERE p.snapshot_id=? AND n.snapshot_id=?
	), changes(issue_id,field,subject,before_value,after_value) AS (
	 SELECT issue_id,'state','',oldstate,newstate FROM paired WHERE oldstate<>newstate
	 UNION ALL SELECT issue_id,'milestone','',oldmilestone,newmilestone FROM paired WHERE oldmilestone IS NOT newmilestone
	 UNION ALL SELECT p.issue_id,'label',l.label_id,l.label_id,NULL FROM paired p JOIN issue_snapshot_labels l ON l.issue_id=p.issue_id AND l.snapshot_id=? WHERE NOT EXISTS (SELECT 1 FROM issue_snapshot_labels n WHERE n.snapshot_id=? AND n.issue_id=l.issue_id AND n.label_id=l.label_id)
	 UNION ALL SELECT p.issue_id,'label',l.label_id,NULL,l.label_id FROM paired p JOIN issue_snapshot_labels l ON l.issue_id=p.issue_id AND l.snapshot_id=? WHERE NOT EXISTS (SELECT 1 FROM issue_snapshot_labels n WHERE n.snapshot_id=? AND n.issue_id=l.issue_id AND n.label_id=l.label_id)
	 UNION ALL SELECT p.issue_id,'assignee',a.assignee_id,a.assignee_id,NULL FROM paired p JOIN issue_snapshot_assignees a ON a.issue_id=p.issue_id AND a.snapshot_id=? WHERE NOT EXISTS (SELECT 1 FROM issue_snapshot_assignees n WHERE n.snapshot_id=? AND n.issue_id=a.issue_id AND n.assignee_id=a.assignee_id)
	 UNION ALL SELECT p.issue_id,'assignee',a.assignee_id,NULL,a.assignee_id FROM paired p JOIN issue_snapshot_assignees a ON a.issue_id=p.issue_id AND a.snapshot_id=? WHERE NOT EXISTS (SELECT 1 FROM issue_snapshot_assignees n WHERE n.snapshot_id=? AND n.issue_id=a.issue_id AND n.assignee_id=a.assignee_id)
	) SELECT CASE WHEN typeof(issue_id)='text' AND length(CAST(issue_id AS BLOB))<=19 THEN issue_id END,field,
	 CASE WHEN typeof(subject)='text' AND length(CAST(subject AS BLOB))<=261 THEN subject END,
	 CASE WHEN before_value IS NULL OR (typeof(before_value)='text' AND length(CAST(before_value AS BLOB))<=261) THEN before_value ELSE char(0) END,
	 CASE WHEN after_value IS NULL OR (typeof(after_value)='text' AND length(CAST(after_value AS BLOB))<=261) THEN after_value ELSE char(0) END FROM changes LIMIT 100001`
	rows, err := tx.QueryContext(ctx, query, previousSnapshot, snapshot, previousSnapshot, snapshot, snapshot, previousSnapshot, previousSnapshot, snapshot, snapshot, previousSnapshot)
	if err != nil {
		return sqliteError(err)
	}
	type change struct {
		issue, field, subject string
		before, after         sql.NullString
	}
	changes := []change{}
	for rows.Next() {
		var c change
		if err = rows.Scan(&c.issue, &c.field, &c.subject, &c.before, &c.after); err != nil {
			rows.Close()
			return sqliteError(err)
		}
		if len(changes) >= 100000 {
			// No diff events have been inserted yet. Preserve the source
			// observation and report the unavailable diff as a whole.
			rows.Close()
			result, err := tx.ExecContext(ctx, `UPDATE observation_diff_coverage SET coverage='event_limit' WHERE observation_sequence=? AND coverage='observed_only'`, sequence)
			if err != nil {
				return sqliteError(err)
			}
			count, err := result.RowsAffected()
			if err != nil || count != 1 {
				return failure("DATABASE_ERROR")
			}
			return nil
		}
		if !validIssueID(c.issue) || c.before.Valid && c.before.String == "\x00" || c.after.Valid && c.after.String == "\x00" {
			rows.Close()
			return failure("SOURCE_LIMIT")
		}
		switch c.field {
		case "state":
			if c.subject != "" || !c.before.Valid || !c.after.Valid || c.before.String != "open" && c.before.String != "closed" || c.after.String != "open" && c.after.String != "closed" {
				rows.Close()
				return failure("DATABASE_ERROR")
			}
		case "milestone":
			if c.subject != "" || c.before.Valid && !validRelationID(c.before.String) || c.after.Valid && !validRelationID(c.after.String) {
				rows.Close()
				return failure("DATABASE_ERROR")
			}
		case "label", "assignee":
			if !validRelationID(c.subject) || c.before.Valid == c.after.Valid || c.before.Valid && c.before.String != c.subject || c.after.Valid && c.after.String != c.subject {
				rows.Close()
				return failure("DATABASE_ERROR")
			}
		default:
			rows.Close()
			return failure("DATABASE_ERROR")
		}
		changes = append(changes, c)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return sqliteError(err)
	}
	for _, c := range changes {
		key, err := json.Marshal([]any{"snapshot_diff_v1", repository, previousSequence, sequence, c.issue, c.field, c.subject})
		if err != nil {
			return failure("DATABASE_ERROR")
		}
		digest := sha256.Sum256(key)
		var before, after any
		if c.before.Valid {
			before = c.before.String
		}
		if c.after.Valid {
			after = c.after.String
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO observation_diff_events(id,previous_sequence,observation_sequence,repository_id,issue_id,field,subject_id,previous_value,new_value,occurred_at,observed_at,origin,precision,coverage) VALUES(?,?,?,?,?,?,?,?,?,NULL,?,'snapshot_diff','observed_only','observed_only')`, hex.EncodeToString(digest[:]), previousSequence, sequence, repository, c.issue, c.field, c.subject, before, after, observed); err != nil {
			return sqliteError(err)
		}
	}
	return nil
}

func sqliteErrorIfNeeded(err error) error {
	if err == nil {
		return nil
	}
	return sqliteError(err)
}
