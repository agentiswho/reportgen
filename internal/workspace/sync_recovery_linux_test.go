//go:build linux

package workspace

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestRecoverLockedIssueRunsAfterProcessExit(t *testing.T) {
	if dir := os.Getenv("REPORTGEN_TEST_RECOVERY_DIR"); dir != "" {
		ctx := context.Background()
		opts := Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}
		lease, err := acquireIssueSyncLease(ctx, opts, "app")
		if err != nil {
			os.Exit(2)
		}
		defer lease.close()
		now := time.Date(2026, 1, 4, 0, 0, 0, 0, time.UTC)
		if _, err = beginIssueSync(ctx, opts, "app", now, time.Minute, syncSourceClock{SourceDate: now, ReceivedAt: now}); err != nil {
			os.Exit(3)
		}
		fmt.Println("ready")
		_, _ = io.Copy(io.Discard, os.Stdin)
		return
	}
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app", "other"}}); err != nil {
		t.Fatal(err)
	}
	opts := Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}
	base := issueSnapshot("label")
	other := issueSnapshot("label")
	other.Repository.ID, other.Repository.Name, other.Issues[0].ID = "102", "other", "2"
	if _, err := SaveIssues(ctx, opts, base, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := SaveIssues(ctx, opts, other, time.Now()); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 1, 4, 0, 0, 0, 0, time.UTC)
	otherPlan, err := beginIssueSync(ctx, opts, "other", now, time.Minute, syncSourceClock{SourceDate: now, ReceivedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	childCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(childCtx, os.Args[0], "-test.run=^TestRecoverLockedIssueRunsAfterProcessExit$")
	cmd.Env = append(os.Environ(), "REPORTGEN_TEST_RECOVERY_DIR="+dir)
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
		t.Fatal("child run did not start", readErr)
	}
	if lease, err := acquireIssueSyncLease(ctx, opts, "app"); Code(err) != "WORKSPACE_BUSY" {
		if lease != nil {
			lease.close()
		}
		t.Fatal("live run did not hold lease", err)
	}
	if err = cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
	lease, err := acquireIssueSyncLease(ctx, opts, "app")
	if err != nil {
		t.Fatal(err)
	}
	defer lease.close()
	wrong := opts
	wrong.Principal = &Principal{Host: "github.com", ID: "101"}
	if _, err = recoverLockedIssueRuns(ctx, wrong, lease, now.Add(time.Hour)); Code(err) != "WORKSPACE_PRINCIPAL_MISMATCH" {
		t.Fatal("wrong principal recovered run", err)
	}
	if count, err := recoverLockedIssueRuns(ctx, opts, lease, now.Add(time.Hour)); err != nil || count != 1 {
		t.Fatal("abandoned run not recorded", err)
	}
	if count, err := recoverLockedIssueRuns(ctx, opts, lease, now.Add(time.Hour)); err != nil || count != 0 {
		t.Fatal("recovery was not idempotent", err)
	}
	store, err := openIssueStore(ctx, opts, false)
	if err != nil {
		t.Fatal(err)
	}
	var abandoned, running, checkpoints int
	if err = store.db.db.QueryRowContext(ctx, `SELECT count(*) FROM issue_sync_runs WHERE repository_id='101' AND status='failed' AND error_code='INTERRUPTED'`).Scan(&abandoned); err != nil || abandoned != 1 {
		store.close()
		t.Fatal("interrupted run missing", err)
	}
	if err = store.db.db.QueryRowContext(ctx, `SELECT count(*) FROM issue_sync_runs WHERE id=? AND status='running'`, otherPlan.RunID).Scan(&running); err != nil || running != 1 {
		store.close()
		t.Fatal("different resource was changed", err)
	}
	if err = store.db.db.QueryRowContext(ctx, `SELECT count(*) FROM issue_sync_checkpoints`).Scan(&checkpoints); err != nil || checkpoints != 0 {
		store.close()
		t.Fatal("recovery changed checkpoint", err)
	}
	store.close()
	lease.close()
	if _, err = recoverLockedIssueRuns(ctx, opts, lease, now.Add(time.Hour)); Code(err) != "SYNC_LEASE_REQUIRED" {
		t.Fatal("closed lease allowed recovery", err)
	}
}

func TestRecoverLockedIssueRunsRejectsCopiedWorkspaceLease(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	firstDir := privateDir(t)
	if _, err := Initialize(ctx, Options{Path: firstDir, Owner: "example", OwnerType: "organization", Repositories: []string{"app"}}); err != nil {
		t.Fatal(err)
	}
	firstOpts := Options{Path: firstDir, Principal: &Principal{Host: "github.com", ID: "100"}}
	if _, err := SaveIssues(ctx, firstOpts, issueSnapshot("label"), time.Now()); err != nil {
		t.Fatal(err)
	}
	secondDir := privateDir(t)
	if err := filepath.WalkDir(firstDir, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		relative, err := filepath.Rel(firstDir, path)
		if err != nil {
			return err
		}
		if relative == "." {
			return nil
		}
		dest := filepath.Join(secondDir, relative)
		if entry.IsDir() {
			return os.Mkdir(dest, 0o700)
		}
		if !entry.Type().IsRegular() {
			return fmt.Errorf("unexpected fixture file")
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(dest, data, 0o600)
	}); err != nil {
		t.Fatal(err)
	}
	secondOpts := firstOpts
	secondOpts.Path = secondDir
	firstLease, err := acquireIssueSyncLease(ctx, firstOpts, "app")
	if err != nil {
		t.Fatal(err)
	}
	defer firstLease.close()
	secondLease, err := acquireIssueSyncLease(ctx, secondOpts, "app")
	if err != nil {
		t.Fatal(err)
	}
	defer secondLease.close()
	now := time.Date(2026, 1, 4, 0, 0, 0, 0, time.UTC)
	plan, err := beginIssueSync(ctx, secondOpts, "app", now, time.Minute, syncSourceClock{SourceDate: now, ReceivedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = recoverLockedIssueRuns(ctx, secondOpts, firstLease, now.Add(time.Hour)); Code(err) != "WORKSPACE_STORE_MISMATCH" {
		t.Fatal("lease from copied workspace accepted", err)
	}
	store, err := openIssueStore(ctx, secondOpts, false)
	if err != nil {
		t.Fatal(err)
	}
	var running int
	if err = store.db.db.QueryRowContext(ctx, `SELECT count(*) FROM issue_sync_runs WHERE id=? AND status='running'`, plan.RunID).Scan(&running); err != nil || running != 1 {
		store.close()
		t.Fatal("copied workspace run changed", err)
	}
	store.close()
	if count, err := recoverLockedIssueRuns(ctx, secondOpts, secondLease, now.Add(time.Hour)); err != nil || count != 1 {
		t.Fatal("matching lease failed recovery", err)
	}
}

func TestRecoverLockedIssueRunsRollsBackOnFailure(t *testing.T) {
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
	now := time.Date(2026, 1, 4, 0, 0, 0, 0, time.UTC)
	clock := syncSourceClock{SourceDate: now, ReceivedAt: now}
	first, err := beginIssueSync(ctx, opts, "app", now, time.Minute, clock)
	if err != nil {
		t.Fatal(err)
	}
	second, err := beginIssueSync(ctx, opts, "app", now, time.Minute, clock)
	if err != nil {
		t.Fatal(err)
	}
	lease, err := acquireIssueSyncLease(ctx, opts, "app")
	if err != nil {
		t.Fatal(err)
	}
	defer lease.close()
	store, err := openIssueStore(ctx, opts, true)
	if err != nil {
		t.Fatal(err)
	}
	failID := first.RunID
	if second.RunID > failID {
		failID = second.RunID
	}
	if !syncID(failID) {
		store.close()
		t.Fatal("invalid fixture run ID")
	}
	trigger := fmt.Sprintf(`CREATE TRIGGER fail_sync_recovery BEFORE UPDATE ON issue_sync_runs WHEN OLD.id='%s' BEGIN SELECT RAISE(ABORT,'synthetic failure'); END`, failID)
	if _, err = store.db.db.ExecContext(ctx, trigger); err != nil {
		store.close()
		t.Fatal(err)
	}
	store.close()
	if _, err = recoverLockedIssueRuns(ctx, opts, lease, now.Add(time.Hour)); err == nil {
		t.Fatal("failed recovery was accepted")
	}
	store, err = openIssueStore(ctx, opts, true)
	if err != nil {
		t.Fatal(err)
	}
	var running int
	if err = store.db.db.QueryRowContext(ctx, `SELECT count(*) FROM issue_sync_runs WHERE id IN (?,?) AND status='running'`, first.RunID, second.RunID).Scan(&running); err != nil || running != 2 {
		store.close()
		t.Fatal("recovery partially committed", err)
	}
	if _, err = store.db.db.ExecContext(ctx, `DROP TRIGGER fail_sync_recovery`); err != nil {
		store.close()
		t.Fatal(err)
	}
	store.close()
	if count, err := recoverLockedIssueRuns(ctx, opts, lease, now.Add(time.Hour)); err != nil || count != 2 {
		t.Fatal("recovery retry failed", err)
	}
}

func TestRecoverLockedIssueRunsHoldsLeaseUntilTransactionEnds(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	dir := privateDir(t)
	if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app"}}); err != nil {
		t.Fatal(err)
	}
	opts := Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}
	if _, err := SaveIssues(ctx, opts, issueSnapshot("label"), time.Now()); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 1, 4, 0, 0, 0, 0, time.UTC)
	if _, err := beginIssueSync(ctx, opts, "app", now, time.Minute, syncSourceClock{SourceDate: now, ReceivedAt: now}); err != nil {
		t.Fatal(err)
	}
	lease, err := acquireIssueSyncLease(ctx, opts, "app")
	if err != nil {
		t.Fatal(err)
	}
	store, err := openIssueStore(ctx, opts, true)
	if err != nil {
		lease.close()
		t.Fatal(err)
	}
	tx, err := store.db.db.BeginTx(ctx, nil)
	if err != nil {
		store.close()
		lease.close()
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback(); store.close(); cancel(); lease.close() })
	done := make(chan error, 1)
	go func() { _, err := recoverLockedIssueRuns(ctx, opts, lease, now.Add(time.Hour)); done <- err }()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if !lease.mu.TryLock() {
			break
		}
		lease.mu.Unlock()
		time.Sleep(time.Millisecond)
	}
	if lease.mu.TryLock() {
		lease.mu.Unlock()
		t.Fatal("recovery did not acquire lease mutex")
	}
	closed := make(chan struct{})
	go func() { lease.close(); close(closed) }()
	select {
	case <-closed:
		t.Fatal("lease closed before recovery ended")
	case <-time.After(50 * time.Millisecond):
	}
	if contender, err := acquireIssueSyncLease(ctx, opts, "app"); Code(err) != "WORKSPACE_BUSY" {
		if contender != nil {
			contender.close()
		}
		t.Fatal("competing lease acquired during recovery", err)
	}
	if err = tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if err = <-done; err != nil {
		t.Fatal("recovery failed", err)
	}
	select {
	case <-closed:
	case <-ctx.Done():
		t.Fatal("lease did not close after recovery")
	}
}

func TestRecoveryPreflightPinsSourceBindingUntilWriterLock(t *testing.T) {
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
	lease, err := acquireIssueSyncLease(ctx, opts, "app")
	if err != nil {
		t.Fatal(err)
	}
	defer lease.close()
	store, err := openIssueStoreMode(ctx, opts, false, false)
	if err != nil {
		t.Fatal(err)
	}
	defer store.close()
	reader, err := beginRecoveryBinding(ctx, store, lease)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	defer reader.ExecContext(context.Background(), "ROLLBACK")
	writer, err := openDatabase(ctx, store.store, false, 50*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	tx, err := writer.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `UPDATE source_scope SET principal_id='101'`); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); Code(sqliteError(err)) != "WORKSPACE_BUSY" {
		t.Fatal("writer changed binding while preflight held read lock", err)
	}
	var principal string
	if err = reader.QueryRowContext(ctx, `SELECT principal_id FROM source_scope`).Scan(&principal); err != nil || principal != "100" {
		t.Fatal("preflight binding changed", err)
	}
}
