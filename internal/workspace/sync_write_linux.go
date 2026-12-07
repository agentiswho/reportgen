//go:build linux

package workspace

import (
	"context"
	"database/sql"
	"errors"
	"os"

	"github.com/agentiswho/reportgen/internal/issues"
)

// openVerifiedIssueSyncWrite binds principal, scope and optional leased
// repository on a read-only connection, then keeps its shared SQLite lock
// while obtaining the writer's reserved lock on the same pinned store. The
// binding is checked again inside the returned transaction. The caller owns
// both the transaction and the store and must roll back on every failure.
func openVerifiedIssueSyncWrite(ctx context.Context, opts Options) (_ *issueStore, _ *sql.Tx, err error) {
	s, err := openIssueStoreMode(ctx, opts, false, false)
	if err != nil {
		return nil, nil, err
	}
	defer func() {
		if err != nil {
			s.close()
		}
	}()
	readDB := s.db
	defer readDB.Close()
	conn, err := readDB.db.Conn(ctx)
	if err != nil {
		return nil, nil, sqliteError(err)
	}
	defer conn.Close()
	if _, err = conn.ExecContext(ctx, "BEGIN"); err != nil {
		return nil, nil, sqliteError(err)
	}
	defer conn.ExecContext(context.Background(), "ROLLBACK")
	if _, err = sourcePrincipalTx(ctx, s, conn); err != nil {
		return nil, nil, err
	}
	if err = verifyExpectedSyncRepository(ctx, s, conn, opts.expectedRepositoryID); err != nil {
		return nil, nil, err
	}
	s.db = nil
	if _, err = s.store.Lstat(databaseName + "-journal"); err == nil {
		return nil, nil, failure("DATABASE_RECOVERY_REQUIRED")
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, nil, failure("DATABASE_ERROR")
	}
	s.db, err = openDatabase(ctx, s.store, false, s.timeout)
	if err != nil {
		return nil, nil, err
	}
	tx, err := s.db.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, sqliteError(err)
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()
	if _, err = conn.ExecContext(ctx, "COMMIT"); err != nil {
		return nil, nil, sqliteError(err)
	}
	if err = conn.Close(); err != nil {
		return nil, nil, failure("DATABASE_ERROR")
	}
	if err = readDB.Close(); err != nil {
		return nil, nil, failure("DATABASE_ERROR")
	}
	if _, err = sourcePrincipalTx(ctx, s, tx); err != nil {
		return nil, nil, err
	}
	if err = verifyExpectedSyncRepository(ctx, s, tx, opts.expectedRepositoryID); err != nil {
		return nil, nil, err
	}
	return s, tx, nil
}

func verifyExpectedSyncRepository(ctx context.Context, s *issueStore, q syncQuery, repositoryID string) error {
	if repositoryID == "" {
		return nil
	}
	if !validIssueID(repositoryID) {
		return failure("SOURCE_INVALID")
	}
	var owner, name string
	if err := q.QueryRowContext(ctx, `SELECT `+syncText("owner", 39)+`,`+syncText("name", 100)+` FROM issue_repositories WHERE id=?`, repositoryID).Scan(&owner, &name); err != nil {
		return failure("DATABASE_ERROR")
	}
	if !s.allowed(issues.Repository{Owner: owner, Name: name}) {
		return failure("WORKSPACE_SCOPE_MISMATCH")
	}
	selected, err := selectedSyncRepository(ctx, q, owner, name)
	if err != nil || selected != repositoryID {
		return failure("SOURCE_INCONSISTENT")
	}
	return nil
}
