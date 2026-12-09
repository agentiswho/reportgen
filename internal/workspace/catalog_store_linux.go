//go:build linux

package workspace

import (
	"bytes"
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
func SaveCatalog(ctx context.Context, opts Options, scope catalogs.Scope, source catalogs.Snapshot, observedAt time.Time) (result CatalogCollectionInfo, err error) {
	commitStarted := false
	// SQL and workspace helpers may map context errors to local codes. Preserve
	// the caller's context error on failure, but never turn a committed success
	// into a cancellation after the transaction has completed.
	defer func() {
		if err != nil && !commitStarted {
			if contextErr := ctx.Err(); contextErr != nil {
				result, err = CatalogCollectionInfo{}, contextErr
			}
		}
	}()
	canonical, err := catalogs.NormalizeContext(ctx, source, scope)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return CatalogCollectionInfo{}, err
		}
		return CatalogCollectionInfo{}, failure("SOURCE_INVALID")
	}
	if err := ctx.Err(); err != nil {
		return CatalogCollectionInfo{}, err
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
	// Hold the connection and control transaction cleanup explicitly. A
	// database/sql Tx created with ctx can roll back asynchronously on cancel;
	// closing the workspace VFS before that rollback ends races its file use.
	tx, err := s.db.db.Conn(ctx)
	if err != nil {
		return CatalogCollectionInfo{}, sqliteError(err)
	}
	defer tx.Close()
	if _, err = tx.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		return CatalogCollectionInfo{}, sqliteError(err)
	}
	defer tx.ExecContext(context.Background(), "ROLLBACK")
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
	repoID, err := uniqueCatalogRepository(ctx, tx, scope.Owner, scope.Repository)
	if err != nil {
		return CatalogCollectionInfo{}, err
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
	var retained []byte
	// Verify the retained bytes before reuse. The length/type guard runs in
	// SQLite, so corrupted or oversized values never enter a Go allocation.
	err = tx.QueryRowContext(ctx, `SELECT CASE WHEN typeof(id)='text' AND length(CAST(id AS BLOB))=32 THEN id END,CASE WHEN typeof(content_json)='blob' AND length(content_json)=? THEN content_json END FROM catalog_snapshots WHERE repository_id=? AND kind=? AND content_digest=?`, len(encoded), repoID, canonical.Kind, digest[:]).Scan(&snapshot, &retained)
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
	} else if !bytes.Equal(retained, encoded) {
		return CatalogCollectionInfo{}, failure("DATABASE_ERROR")
	}
	if reused {
		for _, c := range snapshot {
			if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
				return CatalogCollectionInfo{}, failure("DATABASE_ERROR")
			}
		}
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO catalog_observations(snapshot_id,observed_at) VALUES(?,?)`, snapshot, observed.Format(time.RFC3339Nano)); err != nil {
		return CatalogCollectionInfo{}, sqliteError(err)
	}
	commitStarted, err = commitCatalog(ctx, tx)
	if err != nil {
		if !commitStarted {
			return CatalogCollectionInfo{}, err
		}
		return CatalogCollectionInfo{}, sqliteError(err)
	}
	return CatalogCollectionInfo{SnapshotID: snapshot, Reused: reused, Count: count, Status: canonical.Status, Consistency: canonical.Consistency}, nil
}

// commitCatalog is the cancellation decision boundary. Before it, cancellation
// rolls back; after it, SQLite's configured busy_timeout bounds lock waiting
// and the actual commit result is returned even if the caller cancels.
func commitCatalog(ctx context.Context, tx interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	_, err := tx.ExecContext(context.Background(), "COMMIT")
	return true, err
}

// CatalogCollectionSettings resolves a unique retained repository before any
// network request. Call again after verifying the source principal.
func CatalogCollectionSettings(ctx context.Context, opts Options, repo string) (CatalogSettings, error) {
	s, err := openIssueStoreMode(ctx, opts, false, false)
	if err != nil {
		return CatalogSettings{}, err
	}
	defer s.close()
	if !s.allowed(issues.Repository{Owner: s.scope.Owner, Name: repo}) {
		return CatalogSettings{}, failure("WORKSPACE_SCOPE_MISMATCH")
	}
	tx, err := s.db.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return CatalogSettings{}, sqliteError(err)
	}
	defer tx.Rollback()
	if err = s.checkScope(ctx, tx); err != nil {
		return CatalogSettings{}, err
	}
	var principal sql.NullString
	if err = tx.QueryRowContext(ctx, `SELECT principal_id FROM source_scope WHERE workspace_id=?`, s.id).Scan(&principal); err != nil {
		return CatalogSettings{}, sqliteError(err)
	}
	if !principal.Valid || !validIssueID(principal.String) {
		return CatalogSettings{}, failure("WORKSPACE_PRINCIPAL_UNBOUND")
	}
	repoID, err := uniqueCatalogRepository(ctx, tx, s.scope.Owner, repo)
	if err != nil {
		return CatalogSettings{}, err
	}
	if err = tx.Commit(); err != nil {
		return CatalogSettings{}, sqliteError(err)
	}
	return CatalogSettings{WorkspaceID: s.id, Scope: catalogs.Scope{Host: s.scope.Host, Owner: s.scope.Owner, Repository: strings.ToLower(repo), RepositoryID: repoID}}, nil
}

func uniqueCatalogRepository(ctx context.Context, tx interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}, owner, repo string) (string, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id FROM issue_repositories WHERE owner=? COLLATE NOCASE AND name=? COLLATE NOCASE LIMIT 2`, owner, repo)
	if err != nil {
		return "", sqliteError(err)
	}
	defer rows.Close()
	if !rows.Next() {
		if err = rows.Err(); err != nil {
			return "", sqliteError(err)
		}
		return "", failure("SOURCE_NOT_RETAINED")
	}
	var id string
	if err = rows.Scan(&id); err != nil {
		return "", sqliteError(err)
	}
	if rows.Next() {
		return "", failure("SOURCE_INCONSISTENT")
	}
	if err = rows.Err(); err != nil {
		return "", sqliteError(err)
	}
	if !validIssueID(id) {
		return "", failure("DATABASE_ERROR")
	}
	return id, nil
}
