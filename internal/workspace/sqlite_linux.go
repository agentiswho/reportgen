//go:build linux

package workspace

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"time"

	"modernc.org/sqlite"
	"modernc.org/sqlite/vfs"
)

type database struct {
	db      *sql.DB
	vfs     *vfs.FS
	dir     *os.File
	storage *confinedVFS
}

func openDatabase(ctx context.Context, store *os.Root, readOnly bool, timeout time.Duration) (*database, error) {
	return openBoundDatabase(ctx, store, readOnly, timeout, nil)
}

// identity binds a subsequent connection to the exact database inode that the
// current VFS already validated, before the next connection can open it.
func (d *database) identity() (*databaseIdentity, error) {
	d.storage.mu.Lock()
	defer d.storage.mu.Unlock()
	if !d.storage.bound {
		return nil, failure("DATABASE_ERROR")
	}
	return &databaseIdentity{dev: d.storage.dev, ino: d.storage.ino}, nil
}

func openBoundDatabase(ctx context.Context, store *os.Root, readOnly bool, timeout time.Duration, expected *databaseIdentity) (*database, error) {
	dir, err := store.Open(".")
	if err != nil {
		return nil, failure("DATABASE_ERROR")
	}
	for _, sidecar := range []string{databaseName + "-wal", databaseName + "-shm"} {
		if _, err := store.Lstat(sidecar); err == nil {
			dir.Close()
			return nil, failure("DATABASE_UNSUPPORTED_JOURNAL")
		} else if !errors.Is(err, os.ErrNotExist) {
			dir.Close()
			return nil, failure("DATABASE_ERROR")
		}
	}
	storage := &confinedVFS{dir: dir, readOnly: readOnly}
	if expected != nil {
		storage.bound, storage.dev, storage.ino = true, expected.dev, expected.ino
	}
	name, fsys, err := vfs.Register(storage)
	if err != nil {
		dir.Close()
		return nil, failure("DATABASE_ERROR")
	}
	mode := "rw"
	if readOnly {
		mode = "ro"
	}
	q := url.Values{"vfs": {name}, "mode": {mode}, "_txlock": {"immediate"}, "_pragma": {"foreign_keys(1)", fmt.Sprintf("busy_timeout(%d)", timeout.Milliseconds())}}
	db, err := sql.Open("sqlite", "file:"+databaseName+"?"+q.Encode())
	if err != nil {
		fsys.Close()
		dir.Close()
		return nil, failure("DATABASE_ERROR")
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	if err := db.PingContext(ctx); err != nil {
		db.Close()
		fsys.Close()
		dir.Close()
		return nil, sqliteError(err)
	}
	return &database{db: db, vfs: fsys, dir: dir, storage: storage}, nil
}

func (d *database) Close() error {
	err := d.db.Close()
	if next := d.vfs.Close(); err == nil {
		err = next
	}
	if next := d.dir.Close(); err == nil {
		err = next
	}
	return err
}

// recoverDatabase lets SQLite roll back a hot journal under its own locks.
// It never removes or interprets a journal itself.
func recoverDatabase(ctx context.Context, store *os.Root, timeout time.Duration) error {
	journal, err := openFileAt(store, databaseName+"-journal", os.O_RDONLY, 0, true)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return failure("PATH_NOT_ALLOWED")
	}
	if err := journal.Close(); err != nil {
		return failure("DATABASE_ERROR")
	}
	db, err := openDatabase(ctx, store, false, timeout)
	if err != nil {
		return err
	}
	defer db.Close()
	var version int
	if err := db.db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return sqliteError(err)
	}
	return nil
}

func sqliteError(err error) error {
	var sqliteErr *sqlite.Error
	if errors.As(err, &sqliteErr) {
		// SQLITE_READONLY_ROLLBACK means a hot journal needs recovery.
		if sqliteErr.Code() == 776 {
			return failure("DATABASE_RECOVERY_REQUIRED")
		}
		base := sqliteErr.Code() & 0xff
		if base == 5 || base == 6 {
			return failure("WORKSPACE_BUSY")
		}
	}
	if errors.Is(err, context.Canceled) {
		return failure("CANCELED")
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return failure("WORKSPACE_TIMEOUT")
	}
	return failure("DATABASE_ERROR")
}

type migration struct {
	version     int
	destructive bool
	apply       func(context.Context, *sql.Tx) error
}

func migrate(ctx context.Context, db *sql.DB, migrations []migration) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return sqliteError(err)
	}
	defer tx.Rollback()
	if err := migrateTx(ctx, tx, migrations); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return sqliteError(err)
	}
	return nil
}

func migrateTx(ctx context.Context, tx *sql.Tx, migrations []migration) error {
	var version int
	if err := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return sqliteError(err)
	}
	if version > len(migrations) {
		return failure("MIGRATION_UNSUPPORTED")
	}
	for i, m := range migrations {
		if m.version != i+1 {
			return failure("MIGRATION_INVALID")
		}
		if m.version <= version {
			continue
		}
		// No destructive migration is authorized in this implementation.
		if m.destructive {
			return failure("MIGRATION_APPROVAL_REQUIRED")
		}
		if err := m.apply(ctx, tx); err != nil {
			return failure("MIGRATION_FAILED")
		}
		if _, err := tx.ExecContext(ctx, "PRAGMA user_version = "+strconv.Itoa(m.version)); err != nil {
			return failure("MIGRATION_FAILED")
		}
	}
	return nil
}
