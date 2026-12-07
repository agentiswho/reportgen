//go:build linux

package workspace

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"time"

	"github.com/agentiswho/reportgen/internal/issues"
)

// recordIssueSyncHistory records differences between retained observations,
// not the time or cause of a GitHub-side change. It runs in the same transaction
// as snapshot, run and checkpoint writes. Missing issues do not imply deletion.
func recordIssueSyncHistory(ctx context.Context, tx *sql.Tx, runID, beforeSnapshot, afterSnapshot string, before, after issues.Snapshot, observedAt time.Time) error {
	checked := historyVersionCache{snapshots: make(map[string]map[string][sha256.Size]byte)}
	prior := make(map[string][sha256.Size]byte, len(before.Issues))
	for _, item := range before.Issues {
		digest, err := issueVersionDigest(item)
		if err != nil {
			return err
		}
		prior[item.ID] = digest
	}
	for _, item := range after.Issues {
		current, err := issueVersionDigest(item)
		if err != nil {
			return err
		}
		previous, existed := prior[item.ID]
		if existed && previous == current {
			continue
		}
		var previousArg any
		if existed {
			if err = checked.ensure(ctx, tx, item.ID, previous, beforeSnapshot, before.Repository.ID); err != nil {
				return err
			}
			previousArg = previous[:]
		}
		if err = checked.ensure(ctx, tx, item.ID, current, afterSnapshot, after.Repository.ID); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO issue_sync_changes(run_id,issue_id,previous_digest,current_digest,observed_at) VALUES(?,?,?,?,?)`, runID, item.ID, previousArg, current[:], syncStamp(observedAt)); err != nil {
			return sqliteError(err)
		}
	}
	return nil
}

// Reusing a version requires verifying that its retained snapshot still has the
// keyed content. Work across older snapshots is bounded and fails closed.
type historyVersionCache struct {
	snapshots map[string]map[string][sha256.Size]byte
	used      int
}

func (c *historyVersionCache) ensure(ctx context.Context, tx *sql.Tx, issueID string, digest [sha256.Size]byte, snapshotID, repositoryID string) error {
	if _, err := tx.ExecContext(ctx, `INSERT INTO issue_sync_versions(issue_id,digest,snapshot_id) VALUES(?,?,?) ON CONFLICT(issue_id,digest) DO NOTHING`, issueID, digest[:], snapshotID); err != nil {
		return sqliteError(err)
	}
	var existing string
	if err := tx.QueryRowContext(ctx, `SELECT `+syncText("snapshot_id", 32)+` FROM issue_sync_versions WHERE issue_id=? AND digest=?`, issueID, digest[:]).Scan(&existing); err != nil || !syncID(existing) {
		return failure("DATABASE_ERROR")
	}
	if existing == snapshotID {
		return nil // caller already verified this snapshot
	}
	items, ok := c.snapshots[existing]
	if !ok {
		if len(c.snapshots) >= 1024 {
			return failure("SOURCE_LIMIT")
		}
		snapshot, err := readIssueSnapshotTx(ctx, tx, existing)
		if err != nil {
			return err
		}
		if snapshot.Repository.ID != repositoryID {
			return failure("DATABASE_ERROR")
		}
		encoded, err := json.Marshal(snapshot)
		if err != nil || len(encoded) > (64<<20)-c.used {
			return failure("SOURCE_LIMIT")
		}
		c.used += len(encoded)
		items = make(map[string][sha256.Size]byte, len(snapshot.Issues))
		for _, item := range snapshot.Issues {
			value, err := issueVersionDigest(item)
			if err != nil {
				return err
			}
			items[item.ID] = value
		}
		c.snapshots[existing] = items
	}
	if actual, found := items[issueID]; !found || actual != digest {
		return failure("DATABASE_ERROR")
	}
	return nil
}

func issueVersionDigest(item issues.Issue) ([sha256.Size]byte, error) {
	data, err := json.Marshal(issueComparableTimes(item))
	if err != nil {
		return [sha256.Size]byte{}, failure("SOURCE_INVALID")
	}
	return sha256.Sum256(data), nil
}
