//go:build linux

package workspace

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"time"

	"github.com/agentiswho/reportgen/internal/issues"
)

// recoverLockedIssueRuns is a private primitive. It must not be used by a
// production entry point until every writer of issue sync runs holds the same
// resource lease for its whole lifetime. It marks abandoned run records only;
// it never deletes data or changes checkpoints.
func recoverLockedIssueRuns(ctx context.Context, opts Options, lease *issueSyncLease, finishedAt time.Time) (int, error) {
	finished, ok := syncTime(finishedAt)
	if !ok || lease == nil {
		return 0, failure("SOURCE_INVALID")
	}
	lease.mu.Lock()
	defer lease.mu.Unlock()
	if lease.closed || lease.file == nil {
		return 0, failure("SYNC_LEASE_REQUIRED")
	}
	if opts.ExpectedWorkspaceID != "" && opts.ExpectedWorkspaceID != lease.workspaceID {
		return 0, failure("WORKSPACE_ID_MISMATCH")
	}
	observed, err := principalID(lease.host, opts.Principal)
	if err != nil {
		return 0, err
	}
	if observed == nil {
		return 0, failure("WORKSPACE_PRINCIPAL_UNBOUND")
	}
	if *observed != lease.principalID {
		return 0, failure("WORKSPACE_PRINCIPAL_MISMATCH")
	}
	// Verify the actual store and current source binding using the read-only
	// VFS before opening any writable connection. Keep its directory descriptor
	// pinned when switching to the writer so a path change cannot redirect it.
	s, err := openIssueStoreMode(ctx, opts, false, false)
	if err != nil {
		return 0, err
	}
	defer s.close()
	if s.id != lease.workspaceID {
		return 0, failure("WORKSPACE_ID_MISMATCH")
	}
	identity, err := s.store.Stat(".")
	if err != nil || lease.storeIdentity == nil || !os.SameFile(identity, lease.storeIdentity) {
		return 0, failure("WORKSPACE_STORE_MISMATCH")
	}
	readDB := s.db
	readConn, err := beginRecoveryBinding(ctx, s, lease)
	if err != nil {
		return 0, err
	}
	defer readDB.Close()
	defer readConn.Close()
	defer readConn.ExecContext(context.Background(), "ROLLBACK")
	// Retain the read transaction while obtaining the writer's reserved lock.
	// This blocks hot-journal replay and concurrent binding changes until the
	// writer owns the lock; preflight and the writer share the pinned store.
	s.db = nil
	if _, err = s.store.Lstat(databaseName + "-journal"); err == nil {
		return 0, failure("DATABASE_RECOVERY_REQUIRED")
	} else if !errors.Is(err, os.ErrNotExist) {
		return 0, failure("DATABASE_ERROR")
	}
	s.db, err = openDatabase(ctx, s.store, false, s.timeout)
	if err != nil {
		return 0, err
	}
	tx, err := s.db.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, sqliteError(err)
	}
	defer tx.Rollback()
	if _, err = readConn.ExecContext(ctx, "COMMIT"); err != nil {
		return 0, sqliteError(err)
	}
	if err = readConn.Close(); err != nil {
		return 0, failure("DATABASE_ERROR")
	}
	if err = readDB.Close(); err != nil {
		return 0, failure("DATABASE_ERROR")
	}
	principal, err := sourcePrincipalTx(ctx, s, tx)
	if err != nil {
		return 0, err
	}
	if principal != lease.principalID {
		return 0, failure("WORKSPACE_PRINCIPAL_MISMATCH")
	}
	var owner, name string
	if err = tx.QueryRowContext(ctx, `SELECT `+syncText("owner", 39)+`,`+syncText("name", 100)+` FROM issue_repositories WHERE id=?`, lease.repositoryID).Scan(&owner, &name); err != nil {
		return 0, failure("DATABASE_ERROR")
	}
	if !s.allowed(issues.Repository{Owner: owner, Name: name}) {
		return 0, failure("WORKSPACE_SCOPE_MISMATCH")
	}
	selected, err := selectedSyncRepository(ctx, tx, owner, name)
	if err != nil || selected != lease.repositoryID {
		return 0, failure("SOURCE_INCONSISTENT")
	}
	rows, err := tx.QueryContext(ctx, `SELECT `+syncText("id", 32)+`,`+syncText("principal_id", 19)+`,`+syncText("started_at", 64)+`,CASE WHEN completed_at IS NULL AND error_code IS NULL AND result_snapshot_id IS NULL AND result_observation_sequence IS NULL AND result_reused IS NULL THEN 0 ELSE 1 END FROM issue_sync_runs WHERE workspace_id=? AND repository_id=? AND status='running' ORDER BY id LIMIT 1001`, s.id, lease.repositoryID)
	if err != nil {
		return 0, sqliteError(err)
	}
	ids := make([]string, 0)
	for rows.Next() {
		var id, runPrincipal, started string
		var inconsistent int
		if err = rows.Scan(&id, &runPrincipal, &started, &inconsistent); err != nil {
			rows.Close()
			return 0, failure("DATABASE_ERROR")
		}
		start, valid := parseSyncStamp(started)
		if !syncID(id) || runPrincipal != principal || !valid || finished.Before(start) || inconsistent != 0 {
			rows.Close()
			return 0, failure("DATABASE_ERROR")
		}
		ids = append(ids, id)
		if len(ids) > 1000 {
			rows.Close()
			return 0, failure("SOURCE_LIMIT")
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return 0, sqliteError(err)
	}
	for _, id := range ids {
		result, err := tx.ExecContext(ctx, `UPDATE issue_sync_runs SET status='failed',error_code='INTERRUPTED',completed_at=? WHERE id=? AND workspace_id=? AND repository_id=? AND principal_id=? AND status='running' AND completed_at IS NULL AND error_code IS NULL AND result_snapshot_id IS NULL AND result_observation_sequence IS NULL AND result_reused IS NULL`, syncStamp(finished), id, s.id, lease.repositoryID, principal)
		if err != nil {
			return 0, sqliteError(err)
		}
		if count, countErr := result.RowsAffected(); countErr != nil || count != 1 {
			return 0, failure("SYNC_CONFLICT")
		}
	}
	if err = tx.Commit(); err != nil {
		return 0, sqliteError(err)
	}
	return len(ids), nil
}

func beginRecoveryBinding(ctx context.Context, s *issueStore, lease *issueSyncLease) (_ *sql.Conn, err error) {
	conn, err := s.db.db.Conn(ctx)
	if err != nil {
		return nil, sqliteError(err)
	}
	defer func() {
		if err != nil {
			_, _ = conn.ExecContext(context.Background(), "ROLLBACK")
			conn.Close()
		}
	}()
	if _, err = conn.ExecContext(ctx, "BEGIN"); err != nil {
		return nil, sqliteError(err)
	}
	principal, err := sourcePrincipalTx(ctx, s, conn)
	if err != nil {
		return nil, err
	}
	if principal != lease.principalID {
		return nil, failure("WORKSPACE_PRINCIPAL_MISMATCH")
	}
	var owner, name string
	if err = conn.QueryRowContext(ctx, `SELECT `+syncText("owner", 39)+`,`+syncText("name", 100)+` FROM issue_repositories WHERE id=?`, lease.repositoryID).Scan(&owner, &name); err != nil {
		return nil, failure("DATABASE_ERROR")
	}
	if !s.allowed(issues.Repository{Owner: owner, Name: name}) {
		return nil, failure("WORKSPACE_SCOPE_MISMATCH")
	}
	selected, err := selectedSyncRepository(ctx, conn, owner, name)
	if err != nil || selected != lease.repositoryID {
		return nil, failure("SOURCE_INCONSISTENT")
	}
	return conn, nil
}
