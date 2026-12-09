//go:build linux

package workspace

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func cleanConfigEnvironment(t *testing.T) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	for _, key := range []string{"REPORTGEN_CONFIG", "REPORTGEN_WORKSPACE_NAME", "REPORTGEN_SOURCE_HOST", "REPORTGEN_ALLOW_EXTERNAL_PATHS", "REPORTGEN_ALLOW_REMOTE_ASSETS", "REPORTGEN_INCLUDE_PRIVATE_COMMENTS"} {
		value, present := os.LookupEnv(key)
		if err := os.Unsetenv(key); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if present {
				_ = os.Setenv(key, value)
			} else {
				_ = os.Unsetenv(key)
			}
		})
	}
}

func TestInspectDoesNotRecoverOrChangeJournal(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	created, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization"})
	if err != nil {
		t.Fatal(err)
	}
	got, err := Inspect(ctx, Options{Path: dir})
	if err != nil || got.WorkspaceID != created.WorkspaceID {
		t.Fatalf("inspection: %+v %v", got, err)
	}
	journal := filepath.Join(dir, ".reportgen", "store", databaseName+"-journal")
	contents := []byte("synthetic journal")
	if err := os.WriteFile(journal, contents, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Inspect(ctx, Options{Path: dir}); Code(err) != "DATABASE_RECOVERY_REQUIRED" {
		t.Fatalf("expected recovery warning: %v", err)
	}
	after, err := os.ReadFile(journal)
	if err != nil || !bytes.Equal(contents, after) {
		t.Fatal("inspection modified the journal")
	}
}

func TestInspectReportsExclusiveWriterAsBusy(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization"}); err != nil {
		t.Fatal(err)
	}
	store, err := os.OpenRoot(filepath.Join(dir, ".reportgen", "store"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	db, err := openDatabase(ctx, store, false, 20*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.db.ExecContext(ctx, "BEGIN EXCLUSIVE"); err != nil {
		t.Fatal(err)
	}
	defer db.db.ExecContext(ctx, "ROLLBACK")
	if _, err := Inspect(ctx, Options{Path: dir}); Code(err) != "WORKSPACE_BUSY" {
		t.Fatalf("exclusive writer not reported: %v", err)
	}
}

func TestInspectActiveWriterWithJournalIsBusy(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization"}); err != nil {
		t.Fatal(err)
	}
	store, err := os.OpenRoot(filepath.Join(dir, ".reportgen", "store"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	db, err := openDatabase(ctx, store, false, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	tx, err := db.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "UPDATE workspace SET created_at=created_at || 'x'"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".reportgen", "store", databaseName+"-journal")); err != nil {
		t.Fatal(err)
	}
	if _, err := Inspect(ctx, Options{Path: dir}); Code(err) != "WORKSPACE_BUSY" {
		t.Fatalf("active writer not reported: %v", err)
	}
}

func TestWorkspaceUpgradeRollbackAndReopen(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	opts := Options{Path: dir}
	created, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization"})
	if err != nil {
		t.Fatal(err)
	}
	plan := append([]migration(nil), migrations...)
	plan = append(plan, migration{version: schemaVersion + 1, apply: func(ctx context.Context, tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "CREATE TABLE upgrade_test (id INTEGER)"); err != nil {
			return err
		}
		return errors.New("synthetic failure")
	}})
	if _, err := upgradeWith(ctx, opts, plan); Code(err) != "MIGRATION_FAILED" {
		t.Fatalf("failed upgrade: %v", err)
	}
	shown, err := Show(ctx, opts)
	if err != nil || shown.WorkspaceID != created.WorkspaceID || shown.DatabaseSchemaVersion != schemaVersion {
		t.Fatalf("rollback: %+v %v", shown, err)
	}
	backups, err := os.ReadDir(filepath.Join(dir, ".reportgen", "backups"))
	if err != nil || len(backups) != 1 {
		t.Fatalf("backup missing: %v", err)
	}
	plan[len(plan)-1].apply = func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "CREATE TABLE upgrade_test (id INTEGER)")
		return err
	}
	upgraded, err := upgradeWith(ctx, opts, plan)
	if err != nil || upgraded.WorkspaceID != created.WorkspaceID || upgraded.DatabaseSchemaVersion != schemaVersion+1 {
		t.Fatalf("upgrade: %+v %v", upgraded, err)
	}
	if _, err := Show(ctx, opts); Code(err) != "MIGRATION_UNSUPPORTED" {
		t.Fatalf("older binary accepted newer schema: %v", err)
	}
	if shown, err := showVersion(ctx, opts, schemaVersion+1); err != nil || shown.WorkspaceID != created.WorkspaceID {
		t.Fatalf("reopen upgraded: %+v %v", shown, err)
	}
}

func TestWorkspaceUpgradeExcludesConcurrentWriter(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization"}); err != nil {
		t.Fatal(err)
	}
	store, err := os.OpenRoot(filepath.Join(dir, ".reportgen", "store"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	writer, err := openDatabase(ctx, store, false, 20*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	plan := append([]migration(nil), migrations...)
	plan = append(plan, migration{version: schemaVersion + 1, apply: func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "CREATE TABLE upgrade_test (id INTEGER)")
		return err
	}})
	_, err = upgradeWithHook(ctx, Options{Path: dir}, plan, func() {
		_, writeErr := writer.db.ExecContext(ctx, "UPDATE source_scope SET principal_id = 'synthetic'")
		if Code(sqliteError(writeErr)) != "WORKSPACE_BUSY" {
			t.Fatalf("writer crossed backup boundary: %v", writeErr)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestWorkspaceUpgradeUsesPinnedDirectory(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	parent := privateDir(t)
	original := filepath.Join(parent, "original")
	replacement := filepath.Join(parent, "replacement")
	moved := filepath.Join(parent, "moved")
	first, err := Initialize(ctx, Options{Path: original, Owner: "example", OwnerType: "organization"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := Initialize(ctx, Options{Path: replacement, Owner: "example", OwnerType: "organization"})
	if err != nil {
		t.Fatal(err)
	}
	plan := append([]migration(nil), migrations...)
	plan = append(plan, migration{version: schemaVersion + 1, apply: func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "CREATE TABLE upgrade_test (id INTEGER)")
		return err
	}})
	got, err := upgradeWithHook(ctx, Options{Path: original}, plan, func() {
		if err := os.Rename(original, moved); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(replacement, original); err != nil {
			t.Fatal(err)
		}
	})
	if err != nil || got.WorkspaceID != first.WorkspaceID {
		t.Fatalf("upgrade identity: %+v %v", got, err)
	}
	if got, err := showVersion(ctx, Options{Path: moved}, schemaVersion+1); err != nil || got.WorkspaceID != first.WorkspaceID {
		t.Fatalf("moved workspace: %+v %v", got, err)
	}
	if got, err := Show(ctx, Options{Path: original}); err != nil || got.WorkspaceID != second.WorkspaceID {
		t.Fatalf("replacement workspace: %+v %v", got, err)
	}
}

func TestWorkspaceShowRecoversHotJournal(t *testing.T) {
	cleanConfigEnvironment(t)
	dir := privateDir(t)
	created, err := Initialize(context.Background(), Options{Path: dir, Owner: "example", OwnerType: "organization"})
	if err != nil {
		t.Fatal(err)
	}
	storePath := filepath.Join(dir, ".reportgen", "store")
	store, err := os.OpenRoot(storePath)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	db, err := openDatabase(context.Background(), store, false, time.Second)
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
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestSQLiteHelperProcess$")
	cmd.Env = []string{"REPORTGEN_TEST_SQLITE_MODE=hold", "REPORTGEN_TEST_SQLITE_DIR=" + storePath}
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
	if line, err := bufio.NewReader(stdout).ReadString('\n'); err != nil || line != "ready\n" {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		t.Fatal("writer did not reach transaction")
	}
	journal, err := os.ReadFile(filepath.Join(storePath, databaseName+"-journal"))
	magic := []byte{0xd9, 0xd5, 0x05, 0xf9, 0x20, 0xa1, 0x63, 0xd7}
	if err != nil || len(journal) < len(magic) || !bytes.Equal(journal[:len(magic)], magic) {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		t.Fatal("writer did not create a hot journal")
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
	beforeDB, err := os.ReadFile(filepath.Join(storePath, databaseName))
	if err != nil {
		t.Fatal(err)
	}
	beforeJournal, err := os.ReadFile(filepath.Join(storePath, databaseName+"-journal"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Inspect(context.Background(), Options{Path: dir}); Code(err) != "DATABASE_RECOVERY_REQUIRED" {
		t.Fatalf("hot journal inspection: %v", err)
	}
	afterDB, err := os.ReadFile(filepath.Join(storePath, databaseName))
	if err != nil || !bytes.Equal(beforeDB, afterDB) {
		t.Fatal("inspection changed database before recovery")
	}
	afterJournal, err := os.ReadFile(filepath.Join(storePath, databaseName+"-journal"))
	if err != nil || !bytes.Equal(beforeJournal, afterJournal) {
		t.Fatal("inspection changed hot journal")
	}
	shown, err := Show(context.Background(), Options{Path: dir})
	if err != nil || shown.WorkspaceID != created.WorkspaceID {
		t.Fatalf("workspace recovery: %v", err)
	}
	db, err = openDatabase(context.Background(), store, true, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var count int
	if err := db.db.QueryRow("SELECT COUNT(*) FROM sample WHERE payload=zeroblob(4096)").Scan(&count); err != nil || count != 200 {
		t.Fatalf("recovered rows: %d %v", count, err)
	}
}

func TestFailedInitializationPreservesExistingConfig(t *testing.T) {
	cleanConfigEnvironment(t)
	dir := privateDir(t)
	configPath := filepath.Join(dir, "reportgen.yaml")
	original := []byte("schema_version: 1\nsource: {owner: {type: organization, login: example}}\n")
	if err := os.WriteFile(configPath, original, 0o600); err != nil {
		t.Fatal(err)
	}
	opts := Options{Path: dir, afterStage: func() error { return errors.New("synthetic failure") }}
	if _, err := Initialize(context.Background(), opts); Code(err) != "WORKSPACE_ERROR" {
		t.Fatalf("failure not reported: %v", err)
	}
	if got, err := os.ReadFile(configPath); err != nil || !bytes.Equal(got, original) {
		t.Fatal("existing config changed")
	}
	if _, err := os.Lstat(filepath.Join(dir, ".reportgen")); !os.IsNotExist(err) {
		t.Fatal("partial workspace became visible")
	}
	if _, err := Initialize(context.Background(), Options{Path: dir}); err != nil {
		t.Fatalf("retry after failure: %v", err)
	}
}

func TestCompetingInitializersDoNotOverwrite(t *testing.T) {
	cleanConfigEnvironment(t)
	dir := privateDir(t)
	var processes []*exec.Cmd
	var outputs []*bytes.Buffer
	var inputs []io.WriteCloser
	for i := 0; i < 2; i++ {
		cmd := exec.Command(os.Args[0], "-test.run=^TestWorkspaceInitHelper$")
		cmd.Env = []string{"REPORTGEN_WORKSPACE_HELPER=1", "REPORTGEN_WORKSPACE_DIR=" + dir, "XDG_CONFIG_HOME=" + t.TempDir()}
		var output bytes.Buffer
		cmd.Stdout, cmd.Stderr = &output, &output
		input, err := cmd.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		processes, outputs, inputs = append(processes, cmd), append(outputs, &output), append(inputs, input)
	}
	for _, input := range inputs {
		_, _ = input.Write([]byte("x"))
		_ = input.Close()
	}
	results := []string{}
	for i, cmd := range processes {
		if err := cmd.Wait(); err != nil {
			t.Fatalf("initializer failed: %v", err)
		}
		results = append(results, outputs[i].String())
	}
	success, blocked := 0, 0
	for _, result := range results {
		if strings.Contains(result, "RESULT:SUCCESS") {
			success++
		}
		if strings.Contains(result, "RESULT:WORKSPACE_BUSY") || strings.Contains(result, "RESULT:WORKSPACE_EXISTS") {
			blocked++
		}
	}
	if success != 1 || blocked != 1 {
		t.Fatalf("unexpected competing init results: %v", results)
	}
	if _, err := Show(context.Background(), Options{Path: dir}); err != nil {
		t.Fatalf("workspace unreadable: %v", err)
	}
}

func TestWorkspaceInitHelper(t *testing.T) {
	if os.Getenv("REPORTGEN_WORKSPACE_HELPER") == "" {
		return
	}
	var b [1]byte
	_, _ = os.Stdin.Read(b[:])
	_, err := Initialize(context.Background(), Options{Path: os.Getenv("REPORTGEN_WORKSPACE_DIR"), Owner: "example", OwnerType: "organization"})
	result := "SUCCESS"
	if err != nil {
		result = Code(err)
	}
	fmt.Fprintln(os.Stdout, "RESULT:"+result)
}

func TestWorkspaceBackupIsConsistentAndPrivate(t *testing.T) {
	cleanConfigEnvironment(t)
	dir := privateDir(t)
	created, err := Initialize(context.Background(), Options{Path: dir, Owner: "example", OwnerType: "organization"})
	if err != nil {
		t.Fatal(err)
	}
	name, err := Backup(context.Background(), Options{Path: dir})
	if err != nil {
		t.Fatal(err)
	}
	backupPath := filepath.Join(dir, ".reportgen", "backups", name)
	stat, err := os.Stat(backupPath)
	if err != nil || stat.Mode().Perm()&0o077 != 0 {
		t.Fatal("backup is missing or not private")
	}
	uri := (&url.URL{Scheme: "file", Path: backupPath, RawQuery: "mode=ro"}).String()
	copyDB, err := sql.Open("sqlite", uri)
	if err != nil {
		t.Fatal(err)
	}
	defer copyDB.Close()
	var id, integrity string
	if err := copyDB.QueryRow("PRAGMA integrity_check").Scan(&integrity); err != nil || integrity != "ok" {
		t.Fatalf("backup integrity: %v", err)
	}
	if err := copyDB.QueryRow("SELECT id FROM workspace").Scan(&id); err != nil || id != created.WorkspaceID {
		t.Fatalf("backup identity: %v", err)
	}
}

func TestWorkspaceBackupFailsWhileWriterActive(t *testing.T) {
	cleanConfigEnvironment(t)
	dir := privateDir(t)
	if _, err := Initialize(context.Background(), Options{Path: dir, Owner: "example", OwnerType: "organization"}); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(dir, "reportgen.yaml")
	f, err := os.OpenFile(configPath, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("storage:\n  busy_timeout: 25ms\n"); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	store, err := os.OpenRoot(filepath.Join(dir, ".reportgen", "store"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	db, err := openDatabase(context.Background(), store, false, 25*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	tx, err := db.db.BeginTx(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec("UPDATE workspace SET created_at=created_at"); err != nil {
		t.Fatal(err)
	}
	if _, err := Backup(context.Background(), Options{Path: dir}); Code(err) != "WORKSPACE_BUSY" {
		t.Fatalf("backup should be busy: %v", err)
	}
}

func TestRootDescriptorDoesNotFollowReplacement(t *testing.T) {
	parent := privateDir(t)
	selected := filepath.Join(parent, "selected")
	if err := os.Mkdir(selected, 0o700); err != nil {
		t.Fatal(err)
	}
	root, _, err := openRoot(selected, false)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	moved := filepath.Join(parent, "moved")
	if err := os.Rename(selected, moved); err != nil {
		t.Fatal(err)
	}
	outside := privateDir(t)
	if err := os.Symlink(outside, selected); err != nil {
		t.Fatal(err)
	}
	f, err := openFileAt(root, "synthetic", os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600, true)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(outside, "synthetic")); !os.IsNotExist(err) {
		t.Fatal("descriptor followed replacement symlink")
	}
	if _, err := os.Stat(filepath.Join(moved, "synthetic")); err != nil {
		t.Fatal("descriptor lost the selected directory")
	}
}

func privateDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestWorkspaceIdentityScopeAndBinding(t *testing.T) {
	cleanConfigEnvironment(t)
	dir := privateDir(t)
	opts := Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app-*"}}
	created, err := Initialize(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(created.WorkspaceID) != 32 || created.PrincipalStatus != "unavailable" || created.Repositories != nil || created.Projects != nil {
		t.Fatalf("invalid initial state: %+v", created)
	}
	configPath := filepath.Join(dir, "reportgen.yaml")
	original, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	shown, err := Show(context.Background(), Options{Path: dir})
	if err != nil || shown.WorkspaceID != created.WorkspaceID {
		t.Fatalf("reopen failed: %+v %v", shown, err)
	}
	if _, err := Initialize(context.Background(), opts); Code(err) != "WORKSPACE_EXISTS" {
		t.Fatalf("repeat init: %v", err)
	}
	if after, err := os.ReadFile(configPath); err != nil || string(after) != string(original) {
		t.Fatal("repeat init changed configuration")
	}
	principal := &Principal{Host: "github.com", ID: "101"}
	if _, err := Show(context.Background(), Options{Path: dir, Principal: principal}); Code(err) != "WORKSPACE_PRINCIPAL_UNBOUND" {
		t.Fatalf("unbound principal accepted: %v", err)
	}
	if err := BindPrincipal(context.Background(), Options{Path: dir, Principal: principal}); err != nil {
		t.Fatal(err)
	}
	if err := BindPrincipal(context.Background(), Options{Path: dir, Principal: principal}); err != nil {
		t.Fatal(err)
	}
	verified, err := Show(context.Background(), Options{Path: dir, Principal: principal})
	if err != nil || verified.PrincipalStatus != "verified" {
		t.Fatalf("matching principal: %+v %v", verified, err)
	}
	if _, err := Show(context.Background(), Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "102"}}); Code(err) != "WORKSPACE_PRINCIPAL_MISMATCH" {
		t.Fatalf("other principal accepted: %v", err)
	}
	if err := BindPrincipal(context.Background(), Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "102"}}); Code(err) != "WORKSPACE_PRINCIPAL_MISMATCH" {
		t.Fatalf("principal replaced: %v", err)
	}
	changed := strings.Replace(string(original), "github.com", "example.test", 1)
	if err := os.WriteFile(configPath, []byte(changed), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Show(context.Background(), Options{Path: dir}); Code(err) != "WORKSPACE_SCOPE_MISMATCH" {
		t.Fatalf("changed scope accepted: %v", err)
	}
}

func TestWorkspaceRejectsUnsafePathsAndExistingData(t *testing.T) {
	cleanConfigEnvironment(t)
	parent := privateDir(t)
	outside := t.TempDir()
	marker := filepath.Join(outside, "keep")
	if err := os.WriteFile(marker, []byte("unchanged"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(parent, "link")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{link, parent + string(os.PathSeparator) + ".." + string(os.PathSeparator) + "escape"} {
		if _, err := Initialize(context.Background(), Options{Path: path, Owner: "example", OwnerType: "organization"}); Code(err) != "PATH_NOT_ALLOWED" {
			t.Fatalf("unsafe root accepted: %v", err)
		}
	}
	if data, err := os.ReadFile(marker); err != nil || string(data) != "unchanged" {
		t.Fatal("outside data changed")
	}
	dir := privateDir(t)
	if err := os.Mkdir(filepath.Join(dir, ".reportgen"), 0o700); err != nil {
		t.Fatal(err)
	}
	keep := filepath.Join(dir, ".reportgen", "keep")
	if err := os.WriteFile(keep, []byte("unchanged"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Initialize(context.Background(), Options{Path: dir, Owner: "example", OwnerType: "organization"}); Code(err) != "WORKSPACE_EXISTS" {
		t.Fatalf("existing data accepted: %v", err)
	}
	if data, err := os.ReadFile(keep); err != nil || string(data) != "unchanged" {
		t.Fatal("existing data changed")
	}
}

func TestInitLockAndConfigSymlink(t *testing.T) {
	cleanConfigEnvironment(t)
	dir := privateDir(t)
	root, _, err := openRoot(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	first, err := acquireInitLock(root)
	if err != nil {
		t.Fatal(err)
	}
	if second, err := acquireInitLock(root); Code(err) != "WORKSPACE_BUSY" {
		if second != nil {
			second.Close()
		}
		t.Fatalf("second lock: %v", err)
	}
	unlockFile(first)
	first.Close()
	outside := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(outside, []byte("schema_version: 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "reportgen.yaml")); err != nil {
		t.Fatal(err)
	}
	if _, err := Initialize(context.Background(), Options{Path: dir, Owner: "example", OwnerType: "organization"}); Code(err) != "PATH_NOT_ALLOWED" {
		t.Fatalf("config symlink accepted: %v", err)
	}
}
