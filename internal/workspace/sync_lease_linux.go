//go:build linux

package workspace

import (
	"context"
	"os"
	"sync"

	"github.com/agentiswho/reportgen/internal/issues"
	"golang.org/x/sys/unix"
)

// issueSyncLease is held for an entire resource run, including network work.
// Recovery may only be added once every production sync entry point uses this
// lease; the existing private run primitives do not yet acquire it.
// Its lock file must never be removed or replaced by workspace maintenance.
// Like the workspace itself, the lock assumes the owning OS user is trusted.
type issueSyncLease struct {
	file                      *os.File
	storeDir                  *os.File
	storeIdentity             os.FileInfo
	databaseIdentity          *databaseIdentity
	workspaceID, repositoryID string
	principalID, host         string
	mu                        sync.Mutex
	closed                    bool
}

func (l *issueSyncLease) close() {
	if l != nil {
		l.mu.Lock()
		defer l.mu.Unlock()
		if !l.closed && l.file != nil {
			l.closed = true
			unlockFile(l.file)
			l.file.Close()
			if l.storeDir != nil {
				l.storeDir.Close()
			}
		}
	}
}

func acquireIssueSyncLease(ctx context.Context, opts Options, repository string) (_ *issueSyncLease, err error) {
	// The read-only VFS cannot recover a hot journal before principal checks.
	s, err := openSyncIssueStore(ctx, opts)
	if err != nil {
		return nil, err
	}
	defer s.close()
	if !s.allowed(issues.Repository{Owner: s.scope.Owner, Name: repository}) {
		return nil, failure("WORKSPACE_SCOPE_MISMATCH")
	}
	conn, err := s.db.db.Conn(ctx)
	if err != nil {
		return nil, sqliteError(err)
	}
	defer conn.Close()
	if _, err = conn.ExecContext(ctx, "BEGIN"); err != nil {
		return nil, sqliteError(err)
	}
	defer conn.ExecContext(context.Background(), "ROLLBACK")
	principal, err := sourcePrincipalTx(ctx, s, conn)
	if err != nil {
		return nil, err
	}
	repositoryID, err := selectedSyncRepository(ctx, conn, s.scope.Owner, repository)
	if err != nil {
		return nil, err
	}
	// repositoryID is validated as a positive decimal ID before forming a path.
	if !validIssueID(repositoryID) {
		return nil, failure("DATABASE_ERROR")
	}
	databaseID, err := s.db.identity()
	if err != nil {
		return nil, err
	}
	f, err := openFileAt(s.store, ".sync-issues-"+repositoryID+".lock", unix.O_CREAT|unix.O_RDWR, 0o600, true)
	if err != nil {
		return nil, failure("PATH_NOT_ALLOWED")
	}
	if err = lockFile(f); err != nil {
		f.Close()
		return nil, err
	}
	dir, err := s.store.Open(".")
	if err != nil {
		unlockFile(f)
		f.Close()
		return nil, failure("WORKSPACE_ERROR")
	}
	identity, err := dir.Stat()
	if err != nil {
		dir.Close()
		unlockFile(f)
		f.Close()
		return nil, failure("WORKSPACE_ERROR")
	}
	lease := &issueSyncLease{file: f, storeDir: dir, storeIdentity: identity, databaseIdentity: databaseID, workspaceID: s.id, repositoryID: repositoryID, principalID: principal, host: s.scope.Host}
	defer func() {
		if err != nil {
			lease.close()
		}
	}()
	if _, err = conn.ExecContext(ctx, "COMMIT"); err != nil {
		return nil, sqliteError(err)
	}
	return lease, nil
}
