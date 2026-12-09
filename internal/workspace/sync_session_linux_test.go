//go:build linux

package workspace

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestIssueSyncSessionOwnsLeaseAndRecoversAbandonedRun(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app"}, Projects: []int{7}}); err != nil {
		t.Fatal(err)
	}
	principal := &Principal{Host: "github.com", ID: "100"}
	opts := Options{Path: dir, Principal: principal, Repositories: []string{"app"}, Projects: []int{7}}
	base := issueSnapshot("label")
	if _, err := SaveIssues(ctx, opts, base, time.Now()); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 1, 4, 0, 0, 0, 0, time.UTC)
	clock := syncSourceClock{SourceDate: now, ReceivedAt: now}
	first, err := startIssueSyncSession(ctx, opts, "app", now, time.Minute, clock)
	if err != nil {
		t.Fatal(err)
	}
	if other, err := startIssueSyncSession(ctx, opts, "APP", now, time.Minute, clock); Code(err) != "WORKSPACE_BUSY" {
		if other != nil {
			other.close()
		}
		first.close()
		t.Fatal("concurrent session accepted", err)
	}
	// An interrupted owner leaves a running record but releases exclusivity.
	first.close()
	if _, err = first.commit(ctx, syncIssueEvidence{Full: &base}, now.Add(time.Minute)); Code(err) != "SYNC_SESSION_CLOSED" {
		t.Fatal("closed session committed", err)
	}
	then := now.Add(time.Hour)
	second, err := startIssueSyncSession(ctx, opts, "app", then, time.Minute, syncSourceClock{SourceDate: then, ReceivedAt: then})
	if err != nil {
		t.Fatal(err)
	}
	defer second.close()
	// The session retains its verified principal and scope flags, not caller aliases.
	changed := make(chan struct{})
	go func() {
		defer close(changed)
		for i := 0; i < 10000; i++ {
			principal.ID = "101"
			opts.Repositories[0] = "other"
			opts.Projects[0] = 9
		}
	}()
	result, err := second.commit(ctx, syncIssueEvidence{Full: &base}, then.Add(time.Minute))
	<-changed
	if err != nil || result.Status != "committed" {
		t.Fatal("session commit failed", err)
	}
	again, err := second.commit(ctx, syncIssueEvidence{Full: &base}, then.Add(2*time.Minute))
	if err != nil || again.Status != "already_completed" || again.SnapshotID != result.SnapshotID {
		t.Fatal("session retry not idempotent", err)
	}
	if err = second.finish(ctx, "failed", "SOURCE_FAILED", then.Add(time.Minute)); Code(err) != "SYNC_SESSION_CLOSED" {
		t.Fatal("completed session accepted failure", err)
	}
	principal.ID = "100"
	opts.Repositories[0], opts.Projects[0] = "app", 7
	store, err := openIssueStore(ctx, opts, false)
	if err != nil {
		t.Fatal(err)
	}
	defer store.close()
	var interrupted, success, checkpoints int
	if err = store.db.db.QueryRowContext(ctx, `SELECT count(*) FROM issue_sync_runs WHERE id=? AND status='failed' AND error_code='INTERRUPTED'`, first.plan.RunID).Scan(&interrupted); err != nil || interrupted != 1 {
		t.Fatal("abandoned run not recorded", err)
	}
	if err = store.db.db.QueryRowContext(ctx, `SELECT count(*) FROM issue_sync_runs WHERE id=? AND status='success'`, second.plan.RunID).Scan(&success); err != nil || success != 1 {
		t.Fatal("new run did not commit", err)
	}
	if err = store.db.db.QueryRowContext(ctx, `SELECT count(*) FROM issue_sync_checkpoints WHERE repository_id='101'`).Scan(&checkpoints); err != nil || checkpoints != 1 {
		t.Fatal("unexpected checkpoints", err)
	}
}

func TestIssueSyncSessionRejectsCopiedStore(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	firstDir := privateDir(t)
	if _, err := Initialize(ctx, Options{Path: firstDir, Owner: "example", OwnerType: "organization", Repositories: []string{"app"}}); err != nil {
		t.Fatal(err)
	}
	opts := Options{Path: firstDir, Principal: &Principal{Host: "github.com", ID: "100"}}
	base := issueSnapshot("label")
	if _, err := SaveIssues(ctx, opts, base, time.Now()); err != nil {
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
	now := time.Date(2026, 1, 4, 0, 0, 0, 0, time.UTC)
	session, err := startIssueSyncSession(ctx, opts, "app", now, time.Minute, syncSourceClock{SourceDate: now, ReceivedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	defer session.close()
	// Simulate a path resolving to a copied store with the same workspace ID.
	session.opts.Path = secondDir
	if _, err = session.commit(ctx, syncIssueEvidence{Full: &base}, now.Add(time.Minute)); Code(err) != "WORKSPACE_STORE_MISMATCH" {
		t.Fatal("copied store accepted", err)
	}
	session.opts.Path = firstDir
	if _, err = session.commit(ctx, syncIssueEvidence{Full: &base}, now.Add(time.Minute)); err != nil {
		t.Fatal("original store no longer usable", err)
	}
}

func TestIssueSyncSessionRejectsInvalidInputsBeforeLease(t *testing.T) {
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
	if session, err := startIssueSyncSession(ctx, opts, "app", now, 0, syncSourceClock{SourceDate: now, ReceivedAt: now}); Code(err) != "SOURCE_INVALID" {
		if session != nil {
			session.close()
		}
		t.Fatal("invalid overlap accepted", err)
	}
	lease, err := acquireIssueSyncLease(ctx, opts, "app")
	if err != nil {
		t.Fatal("invalid session acquired lease", err)
	}
	lease.close()
	store, err := openIssueStore(ctx, opts, false)
	if err != nil {
		t.Fatal(err)
	}
	defer store.close()
	var runs int
	if err = store.db.db.QueryRowContext(ctx, `SELECT count(*) FROM issue_sync_runs`).Scan(&runs); err != nil || runs != 0 {
		t.Fatal("invalid session wrote a run", err)
	}
}

func TestIssueSyncSessionSupportsFullAutoAndIncrementalModes(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app"}}); err != nil {
		t.Fatal(err)
	}
	opts := Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}
	base := issueSnapshot("label")
	if _, err := SaveIssues(ctx, opts, base, time.Now()); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 1, 4, 0, 0, 0, 0, time.UTC)
	clock := syncSourceClock{SourceDate: now, ReceivedAt: now}
	if session, err := startIssueSyncSessionMode(ctx, opts, "app", now, time.Minute, clock, "unknown"); Code(err) != "SOURCE_INVALID" {
		if session != nil {
			session.close()
		}
		t.Fatal("unknown mode accepted", err)
	}
	if session, err := startIssueSyncSessionMode(ctx, opts, "app", now, time.Minute, clock, issueSyncIncremental); Code(err) != "SYNC_FULL_REQUIRED" {
		if session != nil {
			session.close()
		}
		t.Fatal("incremental run accepted without checkpoint", err)
	}
	store, err := openIssueStore(ctx, opts, false)
	if err != nil {
		t.Fatal(err)
	}
	var runs int
	if err = store.db.db.QueryRowContext(ctx, `SELECT count(*) FROM issue_sync_runs`).Scan(&runs); err != nil || runs != 0 {
		store.close()
		t.Fatal("invalid mode created a run", err)
	}
	store.close()
	auto, err := startIssueSyncSessionMode(ctx, opts, "app", now, time.Minute, clock, issueSyncAuto)
	if err != nil || auto.plan.Mode != "full" {
		t.Fatal("auto did not select initial full", err)
	}
	if _, err = auto.commit(ctx, syncIssueEvidence{Full: &base}, now.Add(time.Minute)); err != nil {
		auto.close()
		t.Fatal(err)
	}
	then := now.Add(time.Hour)
	full, err := startIssueSyncSessionMode(ctx, opts, "app", then, time.Minute, syncSourceClock{SourceDate: then, ReceivedAt: then}, issueSyncFull)
	if err != nil || full.plan.Mode != "full" {
		t.Fatal("explicit full was not honored", err)
	}
	if _, err = full.commit(ctx, syncIssueEvidence{Full: &base}, then.Add(time.Minute)); err != nil {
		full.close()
		t.Fatal(err)
	}
	third := then.Add(time.Hour)
	incremental, err := startIssueSyncSessionMode(ctx, opts, "app", third, time.Minute, syncSourceClock{SourceDate: third, ReceivedAt: third}, issueSyncIncremental)
	if err != nil || incremental.plan.Mode != "incremental" || incremental.plan.Since == "" {
		t.Fatal("incremental mode was not honored", err)
	}
	if err = incremental.finish(ctx, "cancelled", "CANCELED", third.Add(time.Minute)); err != nil {
		incremental.close()
		t.Fatal(err)
	}
	config := filepath.Join(dir, "reportgen.yaml")
	f, err := os.OpenFile(config, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.WriteString("\ncollection:\n  include_issue_bodies: true\n"); err != nil {
		f.Close()
		t.Fatal(err)
	}
	if err = f.Close(); err != nil {
		t.Fatal(err)
	}
	fourth := third.Add(time.Hour)
	if session, err := startIssueSyncSessionMode(ctx, opts, "app", fourth, time.Minute, syncSourceClock{SourceDate: fourth, ReceivedAt: fourth}, issueSyncIncremental); Code(err) != "SYNC_FULL_REQUIRED" {
		if session != nil {
			session.close()
		}
		t.Fatal("incremental run accepted stale configuration", err)
	}
}

func TestIssueSyncBeginRejectsRepositoryRemappingAfterRecovery(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app", "other"}}); err != nil {
		t.Fatal(err)
	}
	opts := Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}
	first := issueSnapshot("label")
	second := issueSnapshot("label")
	second.Repository.ID, second.Repository.Name, second.Issues[0].ID = "102", "other", "2"
	if _, err := SaveIssues(ctx, opts, first, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := SaveIssues(ctx, opts, second, time.Now()); err != nil {
		t.Fatal(err)
	}
	lease, err := acquireIssueSyncLease(ctx, opts, "app")
	if err != nil {
		t.Fatal(err)
	}
	defer lease.close()
	opts.ExpectedWorkspaceID, opts.expectedStore, opts.expectedRepositoryID = lease.workspaceID, lease.storeIdentity, lease.repositoryID
	now := time.Date(2026, 1, 4, 0, 0, 0, 0, time.UTC)
	if _, err = recoverLockedIssueRuns(ctx, opts, lease, now); err != nil {
		t.Fatal(err)
	}
	store, err := openIssueStore(ctx, opts, true)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := store.db.db.BeginTx(ctx, nil)
	if err != nil {
		store.close()
		t.Fatal(err)
	}
	for _, query := range []string{`UPDATE issue_repositories SET name='swap' WHERE id='101'`, `UPDATE issue_repositories SET name='app' WHERE id='102'`, `UPDATE issue_repositories SET name='other' WHERE id='101'`} {
		if _, err = tx.ExecContext(ctx, query); err != nil {
			tx.Rollback()
			store.close()
			t.Fatal(err)
		}
	}
	if err = tx.Commit(); err != nil {
		store.close()
		t.Fatal(err)
	}
	store.close()
	if _, err = beginIssueSync(ctx, opts, "app", now, time.Minute, syncSourceClock{SourceDate: now, ReceivedAt: now}); Code(err) != "SOURCE_INCONSISTENT" {
		t.Fatal("run started under another repository lease", err)
	}
	store, err = openIssueStore(ctx, opts, false)
	if err != nil {
		t.Fatal(err)
	}
	defer store.close()
	var runs int
	if err = store.db.db.QueryRowContext(ctx, `SELECT count(*) FROM issue_sync_runs`).Scan(&runs); err != nil || runs != 0 {
		t.Fatal("remapped repository produced a run", err)
	}
}

func TestIssueSyncWritesDoNotRecoverJournalBeforePrincipalCheck(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app"}}); err != nil {
		t.Fatal(err)
	}
	opts := Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}
	base := issueSnapshot("label")
	if _, err := SaveIssues(ctx, opts, base, time.Now()); err != nil {
		t.Fatal(err)
	}
	lease, err := acquireIssueSyncLease(ctx, opts, "app")
	if err != nil {
		t.Fatal(err)
	}
	defer lease.close()
	opts.ExpectedWorkspaceID, opts.expectedStore, opts.expectedRepositoryID = lease.workspaceID, lease.storeIdentity, lease.repositoryID
	now := time.Date(2026, 1, 4, 0, 0, 0, 0, time.UTC)
	clock := syncSourceClock{SourceDate: now, ReceivedAt: now}
	plan, err := beginIssueSync(ctx, opts, "app", now, time.Minute, clock)
	if err != nil {
		t.Fatal(err)
	}
	store, err := openIssueStore(ctx, opts, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.db.db.ExecContext(ctx, `CREATE TABLE sample (id INTEGER PRIMARY KEY, payload BLOB)`); err != nil {
		store.close()
		t.Fatal(err)
	}
	if _, err = store.db.db.ExecContext(ctx, `WITH RECURSIVE n(x) AS (VALUES(1) UNION ALL SELECT x+1 FROM n WHERE x<200) INSERT INTO sample SELECT x,zeroblob(4096) FROM n`); err != nil {
		store.close()
		t.Fatal(err)
	}
	store.close()
	storeDir := filepath.Join(dir, ".reportgen", "store")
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
	database, journal := filepath.Join(storeDir, databaseName), filepath.Join(storeDir, databaseName+"-journal")
	beforeDB, err := os.ReadFile(database)
	if err != nil {
		t.Fatal(err)
	}
	beforeJournal, err := os.ReadFile(journal)
	magic := []byte{0xd9, 0xd5, 0x05, 0xf9, 0x20, 0xa1, 0x63, 0xd7}
	if err != nil || len(beforeJournal) < len(magic) || !bytes.Equal(beforeJournal[:len(magic)], magic) {
		t.Fatal("missing hot journal", err)
	}
	wrong := opts
	wrong.Principal = &Principal{Host: "github.com", ID: "101"}
	checks := []func() error{
		func() error { _, err := beginIssueSync(ctx, wrong, "app", now, time.Minute, clock); return err },
		func() error {
			_, err := commitIssueSync(ctx, wrong, plan, syncIssueEvidence{Full: &base}, now.Add(time.Minute))
			return err
		},
		func() error {
			return finishIssueSync(ctx, wrong, plan, "failed", "SOURCE_FAILED", now.Add(time.Minute))
		},
	}
	for _, check := range checks {
		if err = check(); Code(err) != "DATABASE_RECOVERY_REQUIRED" {
			t.Fatal("pending journal was not rejected", err)
		}
		afterDB, dbErr := os.ReadFile(database)
		afterJournal, journalErr := os.ReadFile(journal)
		if dbErr != nil || journalErr != nil || !bytes.Equal(beforeDB, afterDB) || !bytes.Equal(beforeJournal, afterJournal) {
			t.Fatal("sync attempt changed database or journal")
		}
	}
}
