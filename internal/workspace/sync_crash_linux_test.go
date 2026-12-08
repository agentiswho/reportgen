//go:build linux

package workspace

import (
	"bufio"
	"context"
	"database/sql/driver"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"modernc.org/sqlite"
)

func TestIssueSyncRecoversActualCrashDuringCheckpoint(t *testing.T) {
	if dir := os.Getenv("REPORTGEN_TEST_SYNC_CRASH_DIR"); dir != "" {
		if err := sqlite.RegisterScalarFunction("reportgen_test_pause", 0, func(*sqlite.FunctionContext, []driver.Value) (driver.Value, error) {
			fmt.Println("checkpoint")
			_, _ = io.Copy(io.Discard, os.Stdin)
			return int64(0), nil
		}); err != nil {
			os.Exit(2)
		}
		ctx := context.Background()
		opts := Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}
		now := time.Date(2026, 1, 4, 0, 0, 0, 0, time.UTC)
		session, err := startIssueSyncSession(ctx, opts, "app", now, time.Minute, syncSourceClock{SourceDate: now, ReceivedAt: now})
		if err != nil {
			os.Exit(3)
		}
		fresh := issueSnapshot("label")
		fresh.Issues[0].Title = "Changed"
		fresh.Issues[0].UpdatedAt = "2026-01-03T00:00:00Z"
		if _, err = session.commit(ctx, syncIssueEvidence{Full: &fresh}, now.Add(time.Minute)); err != nil {
			os.Exit(4)
		}
		os.Exit(5) // the parent must terminate the child at the checkpoint
	}
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app"}}); err != nil {
		t.Fatal(err)
	}
	opts := Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}
	if _, err := SaveIssues(ctx, opts, issueSnapshot("label"), time.Date(2026, 1, 3, 0, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	store, err := openIssueStore(ctx, opts, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.db.db.ExecContext(ctx, `CREATE TRIGGER test_pause_checkpoint BEFORE INSERT ON issue_sync_checkpoints BEGIN SELECT reportgen_test_pause(); END`); err != nil {
		store.close()
		t.Fatal(err)
	}
	store.close()
	childCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(childCtx, os.Args[0], "-test.run=^TestIssueSyncRecoversActualCrashDuringCheckpoint$")
	cmd.Env = append(os.Environ(), "REPORTGEN_TEST_SYNC_CRASH_DIR="+dir)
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
	if line, readErr := bufio.NewReader(stdout).ReadString('\n'); readErr != nil || line != "checkpoint\n" {
		t.Fatal("child did not reach checkpoint transaction", readErr)
	}
	if err = cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
	then := time.Date(2026, 1, 4, 1, 0, 0, 0, time.UTC)
	journal := filepath.Join(dir, ".reportgen", "store", databaseName+"-journal")
	before, err := os.ReadFile(journal)
	if err != nil || len(before) == 0 {
		t.Fatal("crashed transaction did not retain its journal", err)
	}
	dbPath := filepath.Join(dir, ".reportgen", "store", databaseName)
	beforeDB, err := os.ReadFile(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	clock := syncSourceClock{SourceDate: then, ReceivedAt: then}
	wrong := opts
	wrong.Principal = &Principal{Host: "github.com", ID: "101"}
	if session, err := startIssueSyncSession(ctx, wrong, "app", then, time.Minute, clock); Code(err) != "WORKSPACE_PRINCIPAL_MISMATCH" {
		if session != nil {
			session.close()
		}
		t.Fatal("wrong principal could trigger recovery", err)
	}
	after, err := os.ReadFile(journal)
	if err != nil || string(before) != string(after) {
		t.Fatal("sync attempt changed recovery evidence", err)
	}
	afterDB, err := os.ReadFile(dbPath)
	if err != nil || string(beforeDB) != string(afterDB) {
		t.Fatal("sync attempt changed the database", err)
	}
	session, err := startIssueSyncSession(ctx, opts, "app", then, time.Minute, clock)
	if err != nil {
		t.Fatal("session could not recover a crashed transaction", err)
	}
	defer session.close()
	store, err = openIssueStore(ctx, opts, true)
	if err != nil {
		t.Fatal(err)
	}
	for query, want := range map[string]int{`SELECT count(*) FROM issue_observations`: 1, `SELECT count(*) FROM issue_sync_checkpoints`: 0, `SELECT count(*) FROM issue_sync_changes`: 0, `SELECT count(*) FROM issue_sync_runs WHERE status='failed' AND error_code='INTERRUPTED'`: 1} {
		var count int
		if err = store.db.db.QueryRowContext(ctx, query).Scan(&count); err != nil || count != want {
			store.close()
			t.Fatal("crash recovery changed durable evidence", err)
		}
	}
	if _, err = store.db.db.ExecContext(ctx, `DROP TRIGGER test_pause_checkpoint`); err != nil {
		store.close()
		t.Fatal(err)
	}
	store.close()
	fresh := issueSnapshot("label")
	fresh.Issues[0].Title = "Changed"
	fresh.Issues[0].UpdatedAt = "2026-01-03T00:00:00Z"
	result, err := session.commit(ctx, syncIssueEvidence{Full: &fresh}, then.Add(time.Minute))
	if err != nil {
		t.Fatal("recovered session failed to commit", err)
	}
	again, err := session.commit(ctx, syncIssueEvidence{Full: &fresh}, then.Add(2*time.Minute))
	if err != nil || again.Status != "already_completed" || again.SnapshotID != result.SnapshotID {
		t.Fatal("recovered retry was not idempotent", err)
	}
	store, err = openIssueStore(ctx, opts, false)
	if err != nil {
		t.Fatal(err)
	}
	defer store.close()
	for query, want := range map[string]int{`SELECT count(*) FROM issue_observations`: 2, `SELECT count(*) FROM issue_sync_checkpoints`: 1, `SELECT count(*) FROM issue_sync_changes`: 1, `SELECT count(*) FROM issue_sync_versions`: 2} {
		var count int
		if err = store.db.db.QueryRowContext(ctx, query).Scan(&count); err != nil || count != want {
			t.Fatal("recovered retry duplicated or lost evidence", err)
		}
	}
}

func TestSyncWriterRejectsReplacedDatabaseInode(t *testing.T) {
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
	s, err := openSyncIssueStore(ctx, opts)
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	conn, err := s.db.db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err = conn.ExecContext(ctx, "BEGIN"); err != nil {
		t.Fatal(err)
	}
	defer conn.ExecContext(context.Background(), "ROLLBACK")
	if _, err = sourcePrincipalTx(ctx, s, conn); err != nil {
		t.Fatal(err)
	}
	lease, err := acquireIssueSyncLease(ctx, opts, "app")
	if err != nil {
		t.Fatal(err)
	}
	defer lease.close()
	identity, err := s.db.identity()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, ".reportgen", "store", databaseName)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Rename(path, path+".old"); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	writer, err := openBoundDatabase(ctx, s.store, false, time.Second, identity)
	if err == nil {
		writer.Close()
		t.Fatal("writer opened a different database inode")
	}
	if _, err = recoverLockedIssueRuns(ctx, opts, lease, time.Now()); err == nil {
		t.Fatal("lease accepted a replaced database")
	}
	after, err := os.ReadFile(path)
	if err != nil || string(after) != string(data) {
		t.Fatal("rejected writer changed the replacement database", err)
	}
}

func TestIssueSyncResumesAfterProcessExitFollowingCommit(t *testing.T) {
	if dir := os.Getenv("REPORTGEN_TEST_COMMITTED_SYNC_DIR"); dir != "" {
		ctx := context.Background()
		opts := Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}
		now := time.Date(2026, 1, 4, 0, 0, 0, 0, time.UTC)
		session, err := startIssueSyncSession(ctx, opts, "app", now, time.Minute, syncSourceClock{SourceDate: now, ReceivedAt: now})
		if err != nil {
			os.Exit(2)
		}
		fresh := issueSnapshot("label")
		fresh.Issues[0].Title = "Changed"
		fresh.Issues[0].UpdatedAt = "2026-01-03T00:00:00Z"
		if _, err = session.commit(ctx, syncIssueEvidence{Full: &fresh}, now.Add(time.Minute)); err != nil {
			os.Exit(3)
		}
		fmt.Println("committed")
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
	if _, err := SaveIssues(ctx, opts, issueSnapshot("label"), time.Date(2026, 1, 3, 0, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	childCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(childCtx, os.Args[0], "-test.run=^TestIssueSyncResumesAfterProcessExitFollowingCommit$")
	cmd.Env = append(os.Environ(), "REPORTGEN_TEST_COMMITTED_SYNC_DIR="+dir)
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
	if line, readErr := bufio.NewReader(stdout).ReadString('\n'); readErr != nil || line != "committed\n" {
		t.Fatal("child did not commit", readErr)
	}
	if err = cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
	then := time.Date(2026, 1, 4, 1, 0, 0, 0, time.UTC)
	session, err := startIssueSyncSession(ctx, opts, "app", then, time.Minute, syncSourceClock{SourceDate: then, ReceivedAt: then})
	if err != nil {
		t.Fatal("could not resume committed run", err)
	}
	defer session.close()
	if session.plan.Mode != "incremental" || session.plan.Since != "2026-01-03T23:58:59Z" {
		t.Fatal("resume did not retain the committed checkpoint")
	}
	store, err := openIssueStore(ctx, opts, false)
	if err != nil {
		t.Fatal(err)
	}
	defer store.close()
	for query, want := range map[string]int{`SELECT count(*) FROM issue_observations`: 2, `SELECT count(*) FROM issue_sync_checkpoints`: 1, `SELECT count(*) FROM issue_sync_changes`: 1, `SELECT count(*) FROM issue_sync_versions`: 2, `SELECT count(*) FROM issue_sync_runs WHERE status='success'`: 1, `SELECT count(*) FROM issue_sync_runs WHERE status='failed'`: 0} {
		var count int
		if err = store.db.db.QueryRowContext(ctx, query).Scan(&count); err != nil || count != want {
			t.Fatal("completed evidence changed after process exit", err)
		}
	}
}
