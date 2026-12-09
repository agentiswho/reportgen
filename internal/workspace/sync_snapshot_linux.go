//go:build linux

package workspace

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/agentiswho/reportgen/internal/issues"
)

// Every value is individually bounded before reaching this budget. Counting
// its JSON encoding prevents escape-heavy text from expanding after the limit.
type syncSnapshotBudget struct{ used, limit int }

func (b *syncSnapshotBudget) add(value any, comma bool) error {
	encoded, err := json.Marshal(value)
	separator := 0
	if comma {
		separator = 1
	}
	if err != nil || b.used > b.limit-separator || len(encoded) > b.limit-b.used-separator {
		return failure("SOURCE_LIMIT")
	}
	b.used += len(encoded) + separator
	return nil
}

// readIssueSnapshotTx reconstructs retained raw input for trusted internal sync.
// The caller must bind principal, repository and policy in the same transaction;
// this helper does not authorize disclosure or establish source provenance.
func readIssueSnapshotTx(ctx context.Context, tx *sql.Tx, id string) (issues.Snapshot, error) {
	if len(id) != 32 {
		return issues.Snapshot{}, failure("SOURCE_INVALID")
	}
	for _, c := range id {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return issues.Snapshot{}, failure("SOURCE_INVALID")
		}
	}
	var snapshot issues.Snapshot
	var digest []byte
	err := tx.QueryRowContext(ctx, `SELECT CASE WHEN length(CAST(repository_id AS BLOB))<=19 THEN repository_id END,
 CASE WHEN length(CAST(owner AS BLOB))<=39 THEN owner END, CASE WHEN length(CAST(repository_name AS BLOB))<=100 THEN repository_name END,
 CASE WHEN length(CAST(type_capability AS BLOB))<=32 THEN type_capability END, CASE WHEN length(content_digest)=32 THEN content_digest END
 FROM issue_snapshots WHERE id=?`, id).Scan(&snapshot.Repository.ID, &snapshot.Repository.Owner, &snapshot.Repository.Name, &snapshot.TypeCapability, &digest)
	if errors.Is(err, sql.ErrNoRows) {
		return issues.Snapshot{}, failure("SNAPSHOT_NOT_FOUND")
	}
	if err != nil || len(digest) != sha256.Size || snapshot.TypeCapability == "" {
		return issues.Snapshot{}, failure("DATABASE_ERROR")
	}
	snapshot.Issues = []issues.Issue{}
	envelope, err := json.Marshal(snapshot)
	if err != nil || len(envelope) > 64<<20 {
		return issues.Snapshot{}, failure("SOURCE_LIMIT")
	}
	rows, err := tx.QueryContext(ctx, `SELECT CASE WHEN length(CAST(issue_id AS BLOB))<=19 THEN issue_id END,CASE WHEN typeof(number)='integer' THEN number END,
 CASE WHEN length(CAST(title AS BLOB))<=4096 THEN title END,CASE WHEN length(CAST(state AS BLOB))<=6 THEN state END,
 CASE WHEN length(CAST(state_reason AS BLOB))<=100 THEN state_reason END,CASE WHEN length(CAST(type_id AS BLOB))<=261 THEN type_id END,
 CASE WHEN length(CAST(type_name AS BLOB))<=256 THEN type_name END,CASE WHEN length(CAST(type_status AS BLOB))<=32 THEN type_status END,
 CASE WHEN length(CAST(mapped_type AS BLOB))<=256 THEN mapped_type END,CASE WHEN length(CAST(created_at AS BLOB))<=64 THEN created_at END,
 CASE WHEN length(CAST(updated_at AS BLOB))<=64 THEN updated_at END,CASE WHEN length(CAST(closed_at AS BLOB))<=64 THEN closed_at END,
 CASE WHEN length(CAST(milestone_id AS BLOB))<=261 THEN milestone_id END,CASE WHEN typeof(milestone_number)='integer' THEN milestone_number END,
 CASE WHEN length(CAST(milestone_title AS BLOB))<=1024 THEN milestone_title END,CASE WHEN typeof(milestone_open)='integer' THEN milestone_open END,
 CASE WHEN typeof(milestone_closed)='integer' THEN milestone_closed END,CASE WHEN length(CAST(body AS BLOB))<=1048576 THEN body END,
 CASE WHEN (state_reason IS NOT NULL AND (typeof(state_reason)!='text' OR length(CAST(state_reason AS BLOB))>100))
 OR (type_id IS NOT NULL AND (typeof(type_id)!='text' OR length(CAST(type_id AS BLOB))>261))
 OR (type_name IS NOT NULL AND (typeof(type_name)!='text' OR length(CAST(type_name AS BLOB))>256))
 OR (mapped_type IS NOT NULL AND (typeof(mapped_type)!='text' OR length(CAST(mapped_type AS BLOB))>256))
 OR (closed_at IS NOT NULL AND (typeof(closed_at)!='text' OR length(CAST(closed_at AS BLOB))>64))
 OR (milestone_id IS NOT NULL AND (typeof(milestone_id)!='text' OR length(CAST(milestone_id AS BLOB))>261))
 OR (milestone_title IS NOT NULL AND (typeof(milestone_title)!='text' OR length(CAST(milestone_title AS BLOB))>1024))
 OR (milestone_number IS NOT NULL AND typeof(milestone_number)!='integer')
 OR (milestone_open IS NOT NULL AND typeof(milestone_open)!='integer')
 OR (milestone_closed IS NOT NULL AND typeof(milestone_closed)!='integer')
 OR (body IS NOT NULL AND (typeof(body)!='text' OR length(CAST(body AS BLOB))>1048576)) THEN 1 ELSE 0 END
 FROM issue_snapshot_items WHERE snapshot_id=? ORDER BY number LIMIT 100001`, id)
	if err != nil {
		return issues.Snapshot{}, sqliteError(err)
	}
	positions := map[string]int{}
	budget := syncSnapshotBudget{used: len(envelope), limit: 64 << 20}
	for rows.Next() {
		var i issues.Issue
		var num, mnum, mopen, mclosed sql.NullInt64
		var reason, tid, tname, mapped, closed, mid, mtitle, body sql.NullString
		var invalidOptional int
		if err = rows.Scan(&i.ID, &num, &i.Title, &i.State, &reason, &tid, &tname, &i.TypeStatus, &mapped, &i.CreatedAt, &i.UpdatedAt, &closed, &mid, &mnum, &mtitle, &mopen, &mclosed, &body, &invalidOptional); err != nil {
			rows.Close()
			return issues.Snapshot{}, failure("DATABASE_ERROR")
		}
		if invalidOptional != 0 || !num.Valid || num.Int64 <= 0 || int64(int(num.Int64)) != num.Int64 || tid.Valid != tname.Valid || mid.Valid != mnum.Valid || mid.Valid != mtitle.Valid || !mid.Valid && (mopen.Valid || mclosed.Valid) || mnum.Valid && (mnum.Int64 <= 0 || int64(int(mnum.Int64)) != mnum.Int64) || mopen.Valid && (mopen.Int64 < 0 || int64(int(mopen.Int64)) != mopen.Int64) || mclosed.Valid && (mclosed.Int64 < 0 || int64(int(mclosed.Int64)) != mclosed.Int64) {
			rows.Close()
			return issues.Snapshot{}, failure("DATABASE_ERROR")
		}
		i.Number = int(num.Int64)
		if reason.Valid {
			i.StateReason = &reason.String
		}
		if mapped.Valid {
			i.MappedType = &mapped.String
		}
		if closed.Valid {
			i.ClosedAt = &closed.String
		}
		if body.Valid {
			i.Body = &body.String
		}
		if tid.Valid {
			i.Type = &issues.IssueType{ID: tid.String, Name: tname.String}
		}
		if mid.Valid {
			i.Milestone = &issues.Milestone{ID: mid.String, Number: int(mnum.Int64), Title: mtitle.String}
			if mopen.Valid {
				v := int(mopen.Int64)
				i.Milestone.OpenIssues = &v
			}
			if mclosed.Valid {
				v := int(mclosed.Int64)
				i.Milestone.ClosedIssues = &v
			}
		}
		i.Labels = []issues.Label{}
		i.Assignees = []issues.Assignee{}
		if err = budget.add(i, len(snapshot.Issues) > 0); err != nil || len(snapshot.Issues) >= 100000 {
			rows.Close()
			return issues.Snapshot{}, failure("SOURCE_LIMIT")
		}
		positions[i.ID] = len(snapshot.Issues)
		snapshot.Issues = append(snapshot.Issues, i)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return issues.Snapshot{}, sqliteError(err)
	}
	labels, err := tx.QueryContext(ctx, `SELECT CASE WHEN length(CAST(issue_id AS BLOB))<=19 THEN issue_id END,CASE WHEN length(CAST(label_id AS BLOB))<=261 THEN label_id END,CASE WHEN length(CAST(name AS BLOB))<=512 THEN name END,CASE WHEN length(CAST(color AS BLOB))<=32 THEN color END FROM issue_snapshot_labels WHERE snapshot_id=? ORDER BY issue_id,label_id`, id)
	if err != nil {
		return issues.Snapshot{}, sqliteError(err)
	}
	for labels.Next() {
		var issueID string
		var label issues.Label
		if err = labels.Scan(&issueID, &label.ID, &label.Name, &label.Color); err != nil {
			labels.Close()
			return issues.Snapshot{}, failure("DATABASE_ERROR")
		}
		index, ok := positions[issueID]
		if !ok || len(snapshot.Issues[index].Labels) >= 1000 {
			labels.Close()
			return issues.Snapshot{}, failure("DATABASE_ERROR")
		}
		if err = budget.add(label, len(snapshot.Issues[index].Labels) > 0); err != nil {
			labels.Close()
			return issues.Snapshot{}, failure("SOURCE_LIMIT")
		}
		snapshot.Issues[index].Labels = append(snapshot.Issues[index].Labels, label)
	}
	err = labels.Err()
	labels.Close()
	if err != nil {
		return issues.Snapshot{}, sqliteError(err)
	}
	people, err := tx.QueryContext(ctx, `SELECT CASE WHEN length(CAST(issue_id AS BLOB))<=19 THEN issue_id END,CASE WHEN length(CAST(assignee_id AS BLOB))<=19 THEN assignee_id END,CASE WHEN length(CAST(login AS BLOB))<=256 THEN login END FROM issue_snapshot_assignees WHERE snapshot_id=? ORDER BY issue_id,assignee_id`, id)
	if err != nil {
		return issues.Snapshot{}, sqliteError(err)
	}
	for people.Next() {
		var issueID string
		var person issues.Assignee
		if err = people.Scan(&issueID, &person.ID, &person.Login); err != nil {
			people.Close()
			return issues.Snapshot{}, failure("DATABASE_ERROR")
		}
		index, ok := positions[issueID]
		if !ok || len(snapshot.Issues[index].Assignees) >= 1000 {
			people.Close()
			return issues.Snapshot{}, failure("DATABASE_ERROR")
		}
		if err = budget.add(person, len(snapshot.Issues[index].Assignees) > 0); err != nil {
			people.Close()
			return issues.Snapshot{}, failure("SOURCE_LIMIT")
		}
		snapshot.Issues[index].Assignees = append(snapshot.Issues[index].Assignees, person)
	}
	err = people.Err()
	people.Close()
	if err != nil {
		return issues.Snapshot{}, sqliteError(err)
	}
	canonical, encoded, err := canonicalIssues(snapshot)
	if err != nil {
		return issues.Snapshot{}, failure("DATABASE_ERROR")
	}
	actual := sha256.Sum256(encoded)
	if !bytes.Equal(actual[:], digest) {
		return issues.Snapshot{}, failure("DATABASE_ERROR")
	}
	// Snapshot content hashes do not include the separate identity table. Bind
	// every retained item to its repository and number before trusting it.
	var invalid int
	err = tx.QueryRowContext(ctx, `SELECT 1 FROM issue_snapshot_items i LEFT JOIN issue_entities e ON e.id=i.issue_id WHERE i.snapshot_id=? AND (e.id IS NULL OR typeof(e.id)!='text' OR typeof(e.repository_id)!='text' OR e.repository_id!=? OR typeof(e.number)!='integer' OR e.number!=i.number) LIMIT 1`, id, canonical.Repository.ID).Scan(&invalid)
	if err == nil {
		return issues.Snapshot{}, failure("DATABASE_ERROR")
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return issues.Snapshot{}, sqliteError(err)
	}
	return canonical, nil
}
