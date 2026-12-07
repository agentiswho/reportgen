//go:build linux

package workspace

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"modernc.org/sqlite/vfs"
)

func testStore(t *testing.T) (*os.Root, string) {
	t.Helper()
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Close() })
	f, err := os.OpenFile(filepath.Join(dir, databaseName), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return root, dir
}

func TestJournalDirectorySyncFailureIsNotHidden(t *testing.T) {
	root, _ := testStore(t)
	dir, err := root.Open(".")
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	calls := 0
	storage := &confinedVFS{dir: dir, syncDirectory: func() error {
		calls++
		if calls == 1 {
			return errors.New("synthetic sync failure")
		}
		return nil
	}}
	f, _, err := storage.Open(databaseName+"-journal", vfs.OpenReadWrite|vfs.OpenCreate|vfs.OpenMainJournal)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteAt([]byte("synthetic journal"), 0); err != nil {
		t.Fatal(err)
	}
	if err := f.Sync(vfs.SyncNormal); err == nil {
		t.Fatal("directory sync failure was ignored")
	}
	if err := f.Sync(vfs.SyncNormal); err != nil || calls != 2 {
		t.Fatalf("directory sync not retried: calls=%d err=%v", calls, err)
	}
}

func TestConfinedSQLiteConcurrentProcesses(t *testing.T) {
	root, dir := testStore(t)
	ctx := context.Background()
	writer, err := openDatabase(ctx, root, false, 50*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	if _, err := writer.db.ExecContext(ctx, "CREATE TABLE sample (id INTEGER PRIMARY KEY)"); err != nil {
		t.Fatal(err)
	}
	tx, err := writer.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "INSERT INTO sample (id) VALUES (1)"); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"reader", "writer"} {
		cmd := exec.Command(os.Args[0], "-test.run=^TestSQLiteHelperProcess$")
		cmd.Env = []string{"REPORTGEN_TEST_SQLITE_MODE=" + mode, "REPORTGEN_TEST_SQLITE_DIR=" + dir}
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s helper: %v: %s", mode, err, output)
		}
	}
}

func TestSQLiteHelperProcess(t *testing.T) {
	mode := os.Getenv("REPORTGEN_TEST_SQLITE_MODE")
	if mode == "" {
		return
	}
	root, err := os.OpenRoot(os.Getenv("REPORTGEN_TEST_SQLITE_DIR"))
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	db, err := openDatabase(context.Background(), root, mode == "reader", 50*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if mode == "reader" {
		var count int
		if err := db.db.QueryRow("SELECT COUNT(*) FROM sample").Scan(&count); err != nil || count != 0 {
			t.Fatalf("reader result: count=%d err=%v", count, err)
		}
		return
	}
	if mode == "hold" {
		if _, err := db.db.Exec("PRAGMA cache_size=4"); err != nil {
			t.Fatal(err)
		}
		tx, err := db.db.BeginTx(context.Background(), nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec("UPDATE sample SET payload=randomblob(4096)"); err != nil {
			t.Fatal(err)
		}
		fmt.Fprintln(os.Stdout, "ready")
		var b [1]byte
		_, _ = os.Stdin.Read(b[:])
		_ = tx.Rollback()
		return
	}
	_, err = db.db.Exec("INSERT INTO sample (id) VALUES (2)")
	if Code(sqliteError(err)) != "WORKSPACE_BUSY" {
		t.Fatalf("writer contention was not busy: %v", err)
	}
}

func TestConfinedSQLiteCrashRecovery(t *testing.T) {
	root, dir := testStore(t)
	db, err := openDatabase(context.Background(), root, false, 50*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.db.Exec("CREATE TABLE sample (id INTEGER PRIMARY KEY, payload BLOB)"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.db.Exec("WITH RECURSIVE n(x) AS (VALUES(1) UNION ALL SELECT x+1 FROM n WHERE x<200) INSERT INTO sample SELECT x,zeroblob(4096) FROM n"); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	original, err := os.ReadFile(filepath.Join(dir, databaseName))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestSQLiteHelperProcess$")
	cmd.Env = []string{"REPORTGEN_TEST_SQLITE_MODE=hold", "REPORTGEN_TEST_SQLITE_DIR=" + dir}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer stdin.Close()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil || line != "ready\n" {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		t.Fatal("writer did not reach transaction")
	}
	journal, err := os.ReadFile(filepath.Join(dir, databaseName+"-journal"))
	magic := []byte{0xd9, 0xd5, 0x05, 0xf9, 0x20, 0xa1, 0x63, 0xd7}
	if err != nil || len(journal) < len(magic) || !bytes.Equal(journal[:len(magic)], magic) {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		t.Fatal("writer did not create a hot journal")
	}
	dirty, err := os.ReadFile(filepath.Join(dir, databaseName))
	if err != nil || bytes.Equal(original, dirty) {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		t.Fatal("writer did not spill uncommitted pages")
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
	if err := recoverDatabase(context.Background(), root, time.Second); err != nil {
		t.Fatalf("recovery: %v", err)
	}
	db, err = openDatabase(context.Background(), root, true, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var count int
	if err := db.db.QueryRow("SELECT COUNT(*) FROM sample WHERE payload=zeroblob(4096)").Scan(&count); err != nil || count != 200 {
		t.Fatalf("crash recovery: count=%d err=%v", count, err)
	}
}

func TestConfinedSQLiteRejectsLinksAndWAL(t *testing.T) {
	for _, name := range []string{"database symlink", "database hardlink", "wal symlink", "shm symlink", "journal symlink"} {
		t.Run(name, func(t *testing.T) {
			root, dir := testStore(t)
			outside := filepath.Join(t.TempDir(), "outside")
			if err := os.WriteFile(outside, []byte("unchanged"), 0o600); err != nil {
				t.Fatal(err)
			}
			if name == "database symlink" || name == "database hardlink" {
				if err := os.Remove(filepath.Join(dir, databaseName)); err != nil {
					t.Fatal(err)
				}
			}
			switch name {
			case "database symlink":
				if err := os.Symlink(outside, filepath.Join(dir, databaseName)); err != nil {
					t.Fatal(err)
				}
			case "database hardlink":
				if err := os.Link(outside, filepath.Join(dir, databaseName)); err != nil {
					t.Fatal(err)
				}
			case "wal symlink":
				if err := os.Symlink(outside, filepath.Join(dir, databaseName+"-wal")); err != nil {
					t.Fatal(err)
				}
			case "shm symlink":
				if err := os.Symlink(outside, filepath.Join(dir, databaseName+"-shm")); err != nil {
					t.Fatal(err)
				}
			case "journal symlink":
				if err := os.Symlink(outside, filepath.Join(dir, databaseName+"-journal")); err != nil {
					t.Fatal(err)
				}
			}
			if db, err := openDatabase(context.Background(), root, false, time.Second); err == nil {
				db.Close()
				t.Fatal("unsafe path was accepted")
			}
			if data, err := os.ReadFile(outside); err != nil || string(data) != "unchanged" {
				t.Fatal("outside data changed")
			}
		})
	}
}

func TestConfinedSQLiteRejectsDatabaseReplacement(t *testing.T) {
	root, dir := testStore(t)
	db, err := openDatabase(context.Background(), root, false, 50*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.db.Exec("CREATE TABLE sample (id INTEGER PRIMARY KEY)"); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "outside")
	if err := os.WriteFile(outside, []byte("unchanged"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(dir, databaseName), filepath.Join(dir, "moved.db")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, databaseName)); err != nil {
		t.Fatal(err)
	}
	if _, err := db.db.Exec("INSERT INTO sample (id) VALUES (1)"); err == nil {
		t.Fatal("replaced database accepted")
	}
	if data, err := os.ReadFile(outside); err != nil || string(data) != "unchanged" {
		t.Fatal("outside data changed")
	}
}

func TestConfinedSQLiteMigrationAndReopen(t *testing.T) {
	root, _ := testStore(t)
	ctx := context.Background()
	db, err := openDatabase(ctx, root, false, 50*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	migrations := []migration{{version: 1, apply: func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "CREATE TABLE sample (id INTEGER PRIMARY KEY, value TEXT NOT NULL)")
		return err
	}}}
	if err := migrate(ctx, db.db, migrations); err != nil {
		t.Fatal(err)
	}
	if _, err := db.db.ExecContext(ctx, "INSERT INTO sample (id,value) VALUES (?,?)", 1, "saved"); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = openDatabase(ctx, root, false, 50*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var value string
	if err := db.db.QueryRowContext(ctx, "SELECT value FROM sample WHERE id=?", 1).Scan(&value); err != nil || value != "saved" {
		t.Fatalf("reopen failed: %v", err)
	}

	failing := append(migrations, migration{version: 2, apply: func(ctx context.Context, tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "UPDATE sample SET value=? WHERE id=?", "changed", 1); err != nil {
			return err
		}
		return errors.New("synthetic migration failure")
	}})
	if err := migrate(ctx, db.db, failing); Code(err) != "MIGRATION_FAILED" {
		t.Fatalf("migration failure: %v", err)
	}
	var version int
	if err := db.db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil || version != 1 {
		t.Fatalf("version after rollback: %d %v", version, err)
	}
	if err := db.db.QueryRowContext(ctx, "SELECT value FROM sample WHERE id=?", 1).Scan(&value); err != nil || value != "saved" {
		t.Fatalf("data after rollback: %q %v", value, err)
	}
	destructive := append(migrations, migration{version: 2, destructive: true, apply: func(context.Context, *sql.Tx) error {
		t.Fatal("destructive migration ran without authorization")
		return nil
	}})
	if err := migrate(ctx, db.db, destructive); Code(err) != "MIGRATION_APPROVAL_REQUIRED" {
		t.Fatalf("destructive migration: %v", err)
	}
	if _, err := db.db.ExecContext(ctx, "PRAGMA user_version="+strconv.Itoa(2)); err != nil {
		t.Fatal(err)
	}
	if err := migrate(ctx, db.db, migrations); Code(err) != "MIGRATION_UNSUPPORTED" {
		t.Fatalf("newer version accepted: %v", err)
	}
}

func TestReadOnlyVFSRejectsMutations(t *testing.T) {
	root, _ := testStore(t)
	ctx := context.Background()
	writable, err := openDatabase(ctx, root, false, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = writable.db.ExecContext(ctx, "CREATE TABLE sample (id INTEGER)"); err != nil {
		t.Fatal(err)
	}
	if err = writable.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := openDatabase(ctx, root, true, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, _, err = db.storage.Open(databaseName, vfs.OpenReadWrite); err == nil {
		t.Fatal("read-only VFS opened writable database")
	}
	if err = db.storage.Delete(databaseName+"-journal", false); err == nil {
		t.Fatal("read-only VFS allowed journal deletion")
	}
}
