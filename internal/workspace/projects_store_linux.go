//go:build linux

package workspace

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/agentiswho/reportgen/internal/projects"
)

// SaveProjectSchema stores a normalized, immutable schema observation for an
// explicitly configured project. The caller must collect it through the trusted
// GitHub adapter with the same verified source principal.
func SaveProjectSchema(ctx context.Context, opts Options, selected projects.Scope, source projects.Snapshot, observedAt time.Time) (CollectionInfo, error) {
	if observedAt.IsZero() {
		return CollectionInfo{}, failure("SOURCE_INVALID")
	}
	s, err := openIssueStore(ctx, opts, true)
	if err != nil {
		return CollectionInfo{}, err
	}
	defer s.close()
	allowed := strings.EqualFold(selected.Host, s.scope.Host)
	found := false
	for _, p := range s.scope.Projects {
		if strings.EqualFold(selected.Owner, p.Owner) && selected.OwnerType == p.OwnerType && strconv.Itoa(selected.Number) == p.Number {
			found = true
			break
		}
	}
	if !allowed || !found {
		return CollectionInfo{}, failure("WORKSPACE_SCOPE_MISMATCH")
	}
	canonical, err := projects.Normalize(source, selected)
	if err != nil {
		return CollectionInfo{}, failure("SOURCE_INVALID")
	}
	encoded, err := json.Marshal(canonical)
	if err != nil {
		return CollectionInfo{}, failure("SOURCE_INVALID")
	}
	tx, err := s.db.db.BeginTx(ctx, nil)
	if err != nil {
		return CollectionInfo{}, sqliteError(err)
	}
	defer tx.Rollback()
	if err = s.checkScope(ctx, tx); err != nil {
		return CollectionInfo{}, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE source_scope SET principal_id=? WHERE workspace_id=? AND principal_id IS NULL`, *s.observed, s.id); err != nil {
		return CollectionInfo{}, sqliteError(err)
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO project_entities(id,workspace_id,owner,owner_type,number) VALUES(?,?,?,?,?) ON CONFLICT DO NOTHING`, canonical.ID, s.id, canonical.Owner, canonical.OwnerType, canonical.Number); err != nil {
		return CollectionInfo{}, sqliteError(err)
	}
	var id, workspaceID, owner, ownerType string
	var number int
	if err = tx.QueryRowContext(ctx, `SELECT id,workspace_id,owner,owner_type,number FROM project_entities WHERE id=?`, canonical.ID).Scan(&id, &workspaceID, &owner, &ownerType, &number); errors.Is(err, sql.ErrNoRows) {
		return CollectionInfo{}, failure("SOURCE_INCONSISTENT")
	} else if err != nil {
		return CollectionInfo{}, sqliteError(err)
	}
	if workspaceID != s.id || owner != canonical.Owner || ownerType != canonical.OwnerType || number != canonical.Number {
		return CollectionInfo{}, failure("SOURCE_INCONSISTENT")
	}
	digest := sha256.Sum256(encoded)
	var snapshot string
	err = tx.QueryRowContext(ctx, `SELECT id FROM project_snapshots WHERE project_id=? AND content_digest=?`, canonical.ID, digest[:]).Scan(&snapshot)
	reused := err == nil
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return CollectionInfo{}, sqliteError(err)
	}
	stamp := observedAt.UTC().Format(time.RFC3339Nano)
	if !reused {
		snapshot, err = randomID()
		if err != nil {
			return CollectionInfo{}, err
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO project_snapshots(id,project_id,content_digest,content_json,created_at) VALUES(?,?,?,?,?)`, snapshot, canonical.ID, digest[:], encoded, stamp); err != nil {
			return CollectionInfo{}, sqliteError(err)
		}
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO project_observations(snapshot_id,observed_at) VALUES(?,?)`, snapshot, stamp); err != nil {
		return CollectionInfo{}, sqliteError(err)
	}
	if err = tx.Commit(); err != nil {
		return CollectionInfo{}, sqliteError(err)
	}
	return CollectionInfo{SnapshotID: snapshot, Reused: reused}, nil
}
