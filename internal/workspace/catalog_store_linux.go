//go:build linux

package workspace

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/agentiswho/reportgen/internal/catalogs"
	"github.com/agentiswho/reportgen/internal/github"
	"github.com/agentiswho/reportgen/internal/issues"
)

// SaveCatalog stores a non-atomic source observation without deleting prior
// identities or snapshots. It accepts caller-supplied evidence and cannot
// prove its origin; only a trusted in-process adapter may call it after binding
// the verified source principal and scope. Policy must be integrated before an
// external or MCP adapter can expose it.
func SaveCatalog(ctx context.Context, opts Options, scope catalogs.Scope, source catalogs.Snapshot, observedAt time.Time) (CatalogCollectionInfo, error) {
	canonical, err := catalogs.Normalize(source, scope)
	if err != nil {
		return CatalogCollectionInfo{}, failure("SOURCE_INVALID")
	}
	observed := observedAt.UTC()
	if observedAt.IsZero() || observed.Year() < 1 || observed.Year() > 9999 {
		return CatalogCollectionInfo{}, failure("SOURCE_INVALID")
	}
	s, err := openIssueStore(ctx, opts, true)
	if err != nil {
		return CatalogCollectionInfo{}, err
	}
	defer s.close()
	if !strings.EqualFold(scope.Host, s.scope.Host) || !strings.EqualFold(scope.Owner, s.scope.Owner) || !s.allowed(issues.Repository{Owner: scope.Owner, Name: scope.Repository}) {
		return CatalogCollectionInfo{}, failure("WORKSPACE_SCOPE_MISMATCH")
	}
	tx, err := s.db.db.BeginTx(ctx, nil)
	if err != nil {
		return CatalogCollectionInfo{}, sqliteError(err)
	}
	defer tx.Rollback()
	if err = s.checkScope(ctx, tx); err != nil {
		return CatalogCollectionInfo{}, err
	}
	var principal sql.NullString
	if err = tx.QueryRowContext(ctx, `SELECT principal_id FROM source_scope WHERE workspace_id=?`, s.id).Scan(&principal); err != nil {
		return CatalogCollectionInfo{}, sqliteError(err)
	}
	if !principal.Valid {
		return CatalogCollectionInfo{}, failure("WORKSPACE_PRINCIPAL_UNBOUND")
	}
	if principal.String != *s.observed {
		return CatalogCollectionInfo{}, failure("WORKSPACE_PRINCIPAL_MISMATCH")
	}
	rows, err := tx.QueryContext(ctx, `SELECT id FROM issue_repositories WHERE owner=? COLLATE NOCASE AND name=? COLLATE NOCASE LIMIT 2`, scope.Owner, scope.Repository)
	if err != nil {
		return CatalogCollectionInfo{}, sqliteError(err)
	}
	if !rows.Next() {
		e := rows.Err()
		rows.Close()
		if e != nil {
			return CatalogCollectionInfo{}, sqliteError(e)
		}
		return CatalogCollectionInfo{}, failure("SOURCE_NOT_RETAINED")
	}
	var repoID string
	if err = rows.Scan(&repoID); err != nil {
		rows.Close()
		return CatalogCollectionInfo{}, sqliteError(err)
	}
	if rows.Next() {
		rows.Close()
		return CatalogCollectionInfo{}, failure("SOURCE_INCONSISTENT")
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return CatalogCollectionInfo{}, sqliteError(err)
	}
	if repoID != scope.RepositoryID {
		return CatalogCollectionInfo{}, failure("WORKSPACE_SCOPE_MISMATCH")
	}
	var count int
	switch canonical.Kind {
	case github.CatalogLabels:
		count = len(canonical.Labels)
		for _, v := range canonical.Labels {
			if _, err = tx.ExecContext(ctx, `INSERT INTO issue_labels(id) VALUES(?) ON CONFLICT DO NOTHING`, v.ID); err != nil {
				return CatalogCollectionInfo{}, sqliteError(err)
			}
		}
	case github.CatalogIssueTypes:
		count = len(canonical.IssueTypes)
		for _, v := range canonical.IssueTypes {
			if _, err = tx.ExecContext(ctx, `INSERT INTO issue_types(id) VALUES(?) ON CONFLICT DO NOTHING`, v.ID); err != nil {
				return CatalogCollectionInfo{}, sqliteError(err)
			}
		}
	case github.CatalogMilestones:
		count = len(canonical.Milestones)
		for _, v := range canonical.Milestones {
			if _, err = tx.ExecContext(ctx, `INSERT INTO issue_milestones(id) VALUES(?) ON CONFLICT DO NOTHING`, v.ID); err != nil {
				return CatalogCollectionInfo{}, sqliteError(err)
			}
		}
	default:
		return CatalogCollectionInfo{}, failure("SOURCE_INVALID")
	}
	encoded, err := json.Marshal(canonical)
	if err != nil {
		return CatalogCollectionInfo{}, failure("SOURCE_INVALID")
	}
	digest := sha256.Sum256(encoded)
	var snapshot string
	err = tx.QueryRowContext(ctx, `SELECT id FROM catalog_snapshots WHERE repository_id=? AND kind=? AND content_digest=?`, repoID, canonical.Kind, digest[:]).Scan(&snapshot)
	reused := err == nil
	if errors.Is(err, sql.ErrNoRows) {
		snapshot, err = randomID()
		if err != nil {
			return CatalogCollectionInfo{}, err
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO catalog_snapshots(id,repository_id,kind,content_digest,content_json,created_at) VALUES(?,?,?,?,?,?)`, snapshot, repoID, canonical.Kind, digest[:], encoded, observed.Format(time.RFC3339Nano)); err != nil {
			return CatalogCollectionInfo{}, sqliteError(err)
		}
	} else if err != nil {
		return CatalogCollectionInfo{}, sqliteError(err)
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO catalog_observations(snapshot_id,observed_at) VALUES(?,?)`, snapshot, observed.Format(time.RFC3339Nano)); err != nil {
		return CatalogCollectionInfo{}, sqliteError(err)
	}
	if err = tx.Commit(); err != nil {
		return CatalogCollectionInfo{}, sqliteError(err)
	}
	return CatalogCollectionInfo{SnapshotID: snapshot, Reused: reused, Count: count, Status: canonical.Status, Consistency: canonical.Consistency}, nil
}
