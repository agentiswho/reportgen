//go:build linux

package workspace

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestIssueSyncLeaseExcludesSameResourceAndReleases(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app", "other"}}); err != nil {
		t.Fatal(err)
	}
	opts := Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}
	first := issueSnapshot("label")
	if _, err := SaveIssues(ctx, opts, first, time.Now()); err != nil {
		t.Fatal(err)
	}
	other := issueSnapshot("label")
	other.Repository.ID, other.Repository.Name = "102", "other"
	other.Issues[0].ID = "2"
	if _, err := SaveIssues(ctx, opts, other, time.Now()); err != nil {
		t.Fatal(err)
	}
	lease, err := acquireIssueSyncLease(ctx, opts, "app")
	if err != nil {
		t.Fatal(err)
	}
	defer lease.close()
	if lease.repositoryID != "101" || lease.principalID != "100" || lease.workspaceID == "" {
		t.Fatal("lease did not bind workspace, resource and principal")
	}
	if competing, err := acquireIssueSyncLease(ctx, opts, "APP"); Code(err) != "WORKSPACE_BUSY" {
		if competing != nil {
			competing.close()
		}
		t.Fatal("concurrent same-resource lease accepted", err)
	}
	independent, err := acquireIssueSyncLease(ctx, opts, "other")
	if err != nil {
		t.Fatal("different resource was blocked", err)
	}
	independent.close()
	wrong := opts
	wrong.Principal = &Principal{Host: "github.com", ID: "101"}
	if denied, err := acquireIssueSyncLease(ctx, wrong, "app"); Code(err) != "WORKSPACE_PRINCIPAL_MISMATCH" {
		if denied != nil {
			denied.close()
		}
		t.Fatal("different source principal acquired lease", err)
	}
	var closing sync.WaitGroup
	for i := 0; i < 16; i++ {
		closing.Add(1)
		go func() { defer closing.Done(); lease.close() }()
	}
	closing.Wait()
	recovered, err := acquireIssueSyncLease(ctx, opts, "app")
	if err != nil {
		t.Fatal("released lease remained locked", err)
	}
	recovered.close()
}

func TestIssueSyncLeaseDoesNotRecoverBeforePrincipalVerification(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app"}}); err != nil {
		t.Fatal(err)
	}
	opts := Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}
	if _, err := SaveIssues(ctx, opts, issueSnapshot("label"), time.Now()); err != nil {
		t.Fatal(err)
	}
	storeDir := filepath.Join(dir, ".reportgen", "store")
	database := filepath.Join(storeDir, databaseName)
	journal := filepath.Join(storeDir, databaseName+"-journal")
	before, err := os.ReadFile(database)
	if err != nil {
		t.Fatal(err)
	}
	journalBytes := []byte("synthetic pending journal")
	if err = os.WriteFile(journal, journalBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	wrong := opts
	wrong.Principal = &Principal{Host: "github.com", ID: "101"}
	if lease, err := acquireIssueSyncLease(ctx, wrong, "app"); Code(err) != "DATABASE_RECOVERY_REQUIRED" {
		if lease != nil {
			lease.close()
		}
		t.Fatal("pending journal was not rejected", err)
	}
	after, err := os.ReadFile(database)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("database changed before principal verification", err)
	}
	got, err := os.ReadFile(journal)
	if err != nil || !bytes.Equal(journalBytes, got) {
		t.Fatal("journal changed before principal verification", err)
	}
}

func TestReadOnlyLeaseDatabaseDoesNotRecoverHotJournal(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app"}}); err != nil {
		t.Fatal(err)
	}
	storeDir := filepath.Join(dir, ".reportgen", "store")
	root, err := os.OpenRoot(storeDir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	db, err := openDatabase(ctx, root, false, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.db.Exec(`CREATE TABLE sample (id INTEGER PRIMARY KEY, payload BLOB)`); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if _, err = db.db.Exec(`WITH RECURSIVE n(x) AS (VALUES(1) UNION ALL SELECT x+1 FROM n WHERE x<200) INSERT INTO sample SELECT x,zeroblob(4096) FROM n`); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	childCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(childCtx, os.Args[0], "-test.run=^TestSQLiteHelperProcess$")
	cmd.Env = []string{"REPORTGEN_TEST_SQLITE_MODE=hold", "REPORTGEN_TEST_SQLITE_DIR=" + storeDir}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = stdin.Close(); _ = cmd.Process.Kill(); _ = cmd.Wait() })
	if line, readErr := bufio.NewReader(stdout).ReadString('\n'); readErr != nil || line != "ready\n" {
		t.Fatal("writer did not create journal", readErr)
	}
	if err = cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
	database := filepath.Join(storeDir, databaseName)
	journal := filepath.Join(storeDir, databaseName+"-journal")
	beforeDB, err := os.ReadFile(database)
	if err != nil {
		t.Fatal(err)
	}
	beforeJournal, err := os.ReadFile(journal)
	magic := []byte{0xd9, 0xd5, 0x05, 0xf9, 0x20, 0xa1, 0x63, 0xd7}
	if err != nil || len(beforeJournal) < len(magic) || !bytes.Equal(beforeJournal[:len(magic)], magic) {
		t.Fatal("missing hot journal", err)
	}
	// This directly exercises the read-only VFS after the pre-open journal
	// check, as if a writer crashed in the interval before opening the DB.
	readOnly, openErr := openDatabase(ctx, root, true, time.Second)
	if openErr == nil {
		var count int
		openErr = readOnly.db.QueryRowContext(ctx, `SELECT count(*) FROM sample`).Scan(&count)
		_ = readOnly.Close()
	}
	if openErr == nil {
		t.Fatal("read-only VFS exposed a hot database")
	}
	for _, principal := range []string{"100", "101"} {
		opts := Options{Path: dir, Principal: &Principal{Host: "github.com", ID: principal}}
		if lease, err := acquireIssueSyncLease(ctx, opts, "app"); Code(err) != "DATABASE_RECOVERY_REQUIRED" {
			if lease != nil {
				lease.close()
			}
			t.Fatal("hot journal did not block sync", err)
		}
	}
	afterDB, err := os.ReadFile(database)
	if err != nil || !bytes.Equal(beforeDB, afterDB) {
		t.Fatal("read-only open modified database", err)
	}
	afterJournal, err := os.ReadFile(journal)
	if err != nil || !bytes.Equal(beforeJournal, afterJournal) {
		t.Fatal("read-only open modified journal", err)
	}
}

func TestIssueSyncLeaseRejectsUnsafeLockFiles(t *testing.T) {
	for _, kind := range []string{"symlink", "hardlink", "public-mode"} {
		t.Run(kind, func(t *testing.T) {
			cleanConfigEnvironment(t)
			ctx := context.Background()
			dir := privateDir(t)
			if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app"}}); err != nil {
				t.Fatal(err)
			}
			opts := Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}
			if _, err := SaveIssues(ctx, opts, issueSnapshot("label"), time.Now()); err != nil {
				t.Fatal(err)
			}
			storeDir := filepath.Join(dir, ".reportgen", "store")
			target := filepath.Join(storeDir, "synthetic-target")
			lock := filepath.Join(storeDir, ".sync-issues-101.lock")
			if err := os.WriteFile(target, []byte("safe"), 0o600); err != nil {
				t.Fatal(err)
			}
			var err error
			switch kind {
			case "symlink":
				err = os.Symlink(target, lock)
			case "hardlink":
				err = os.Link(target, lock)
			case "public-mode":
				err = os.WriteFile(lock, []byte("safe"), 0o644)
				if err == nil {
					err = os.Chmod(lock, 0o644)
				}
			}
			if err != nil {
				t.Fatal(err)
			}
			if lease, err := acquireIssueSyncLease(ctx, opts, "app"); Code(err) != "PATH_NOT_ALLOWED" {
				if lease != nil {
					lease.close()
				}
				t.Fatal("unsafe lock file accepted", err)
			}
			got, err := os.ReadFile(target)
			if err != nil || string(got) != "safe" {
				t.Fatal("target changed", err)
			}
		})
	}
}

func TestIssueSyncLeaseReleasedWhenProcessExits(t *testing.T) {
	if dir := os.Getenv("REPORTGEN_TEST_LEASE_DIR"); dir != "" {
		opts := Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}
		lease, err := acquireIssueSyncLease(context.Background(), opts, "app")
		if err != nil {
			os.Exit(2)
		}
		defer lease.close()
		fmt.Println("ready")
		_, _ = io.Copy(io.Discard, os.Stdin)
		return
	}
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app"}}); err != nil {
		t.Fatal(err)
	}
	opts := Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}
	if _, err := SaveIssues(ctx, opts, issueSnapshot("label"), time.Now()); err != nil {
		t.Fatal(err)
	}
	childCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(childCtx, os.Args[0], "-test.run=^TestIssueSyncLeaseReleasedWhenProcessExits$")
	cmd.Env = append(os.Environ(), "REPORTGEN_TEST_LEASE_DIR="+dir)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = stdin.Close(); _ = cmd.Process.Kill(); _ = cmd.Wait() })
	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil || line != "ready\n" {
		t.Fatal("child did not acquire lease", err)
	}
	if busy, err := acquireIssueSyncLease(ctx, opts, "app"); Code(err) != "WORKSPACE_BUSY" {
		if busy != nil {
			busy.close()
		}
		t.Fatal("live child did not exclude competing lease", err)
	}
	if err = cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
	lease, err := acquireIssueSyncLease(ctx, opts, "app")
	if err != nil {
		t.Fatal("process exit did not release lease", err)
	}
	lease.close()
}
