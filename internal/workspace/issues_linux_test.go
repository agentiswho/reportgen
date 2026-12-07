//go:build linux

package workspace

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/agentiswho/reportgen/internal/issues"
)

func issueSnapshot(labelName string) issues.Snapshot {
	open, closed := 2, 3
	return issues.Snapshot{Repository: issues.Repository{ID: "101", Owner: "example", Name: "app"}, Issues: []issues.Issue{{ID: "1", Number: 10, Title: "Example", State: "open", TypeStatus: "unknown", CreatedAt: "2026-01-01T00:00:00Z", UpdatedAt: "2026-01-02T00:00:00Z", Labels: []issues.Label{{ID: "20", Name: labelName, Color: "abcdef"}}, Assignees: []issues.Assignee{{ID: "30", Login: "person"}}, Milestone: &issues.Milestone{ID: "40", Number: 2, Title: "M1", OpenIssues: &open, ClosedIssues: &closed}}}}
}

func TestIssueSnapshotsPreserveHistoricalRelations(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app"}}); err != nil {
		t.Fatal(err)
	}
	opts := Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}
	observed := time.Date(2026, 1, 3, 0, 0, 0, 0, time.UTC)
	first, err := SaveIssues(ctx, opts, issueSnapshot("old"), observed)
	if err != nil {
		t.Fatal(err)
	}
	repeat, err := SaveIssues(ctx, opts, issueSnapshot("old"), observed.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	firstRead, err := QueryIssues(ctx, Options{Path: dir}, "app", first.SnapshotID, 10)
	if err != nil || firstRead.ObservedAt != observed.Format(time.RFC3339Nano) {
		t.Fatal("pinned observation time changed")
	}
	if repeat.SnapshotID != first.SnapshotID || (repeat.Reused == nil || !*repeat.Reused) {
		t.Fatal("unchanged input created duplicate snapshot content")
	}
	changed, err := SaveIssues(ctx, opts, issueSnapshot("new"), observed.Add(2*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if changed.SnapshotID == first.SnapshotID {
		t.Fatal("changed content reused snapshot identity")
	}
	again, err := SaveIssues(ctx, opts, issueSnapshot("old"), observed.Add(3*time.Minute))
	if err != nil || again.SnapshotID != first.SnapshotID {
		t.Fatal("returning content did not reuse the immutable snapshot")
	}
	pinned, err := QueryIssues(ctx, Options{Path: dir}, "app", first.SnapshotID, 10)
	if err != nil || pinned.ObservedAt != observed.Format(time.RFC3339Nano) {
		t.Fatal("pinned snapshot observation changed after repeated collection")
	}

	old, err := QueryIssues(ctx, Options{Path: dir}, "app", first.SnapshotID, 10)
	if err != nil {
		t.Fatal(err)
	}
	latest, err := QueryIssues(ctx, Options{Path: dir}, "app", "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(old.Items) != 1 || old.Items[0].Labels[0].Name != "old" || len(latest.Items) != 1 || latest.Items[0].Labels[0].Name != "old" || old.SnapshotID != latest.SnapshotID {
		t.Fatal("historical snapshot followed mutable label")
	}
	store, err := os.OpenRoot(filepath.Join(dir, ".reportgen", "store"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	db, err := openDatabase(ctx, store, true, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var count int
	if err := db.db.QueryRow("SELECT COUNT(*) FROM issue_labels").Scan(&count); err != nil || count != 1 {
		t.Fatalf("label identity duplicated: %d %v", count, err)
	}
}

func TestIssuePersistenceRejectsScopeAndPrincipalMismatch(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app"}}); err != nil {
		t.Fatal(err)
	}
	opts := Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}
	bad := issueSnapshot("label")
	bad.Repository.Name = "other"
	if _, err := SaveIssues(ctx, opts, bad, time.Now()); Code(err) != "WORKSPACE_SCOPE_MISMATCH" {
		t.Fatalf("scope not rejected: %v", err)
	}
	if _, err := SaveIssues(ctx, opts, issueSnapshot("label"), time.Now()); err != nil {
		t.Fatal(err)
	}
	opts.Principal.ID = "101"
	if _, err := SaveIssues(ctx, opts, issueSnapshot("label"), time.Now()); Code(err) != "WORKSPACE_PRINCIPAL_MISMATCH" {
		t.Fatalf("principal not rejected: %v", err)
	}
}

func TestIssueMigrationFromVersionOne(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	full := migrations
	migrations = append([]migration(nil), full[:1]...)
	created, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app"}, Principal: &Principal{Host: "github.com", ID: "100"}})
	migrations = full
	if err != nil {
		t.Fatal(err)
	}
	if _, err = Show(ctx, Options{Path: dir}); Code(err) != "MIGRATION_REQUIRED" {
		t.Fatal("v1 not recognized")
	}
	plan := append([]migration(nil), full...)
	original := plan[1].apply
	plan[1].apply = func(ctx context.Context, tx *sql.Tx) error {
		if err := original(ctx, tx); err != nil {
			return err
		}
		return errors.New("synthetic failure")
	}
	if _, err = upgradeWith(ctx, Options{Path: dir}, plan); Code(err) != "MIGRATION_FAILED" {
		t.Fatal("migration failure not reported")
	}
	old, err := showVersion(ctx, Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}, 1)
	if err != nil || old.WorkspaceID != created.WorkspaceID {
		t.Fatal("v1 data was not preserved")
	}
	upgraded, err := Upgrade(ctx, Options{Path: dir})
	if err != nil || upgraded.WorkspaceID != created.WorkspaceID || upgraded.DatabaseSchemaVersion != schemaVersion {
		t.Fatal("v1 migration failed")
	}
	opts := Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}
	if _, err = SaveIssues(ctx, opts, issueSnapshot("label"), time.Now()); err != nil {
		t.Fatal(err)
	}
	if data, err := QueryIssues(ctx, Options{Path: dir}, "app", "", 10); err != nil || len(data.Items) != 1 {
		t.Fatal("v2 tables not usable after migration")
	}
	backups, err := os.ReadDir(filepath.Join(dir, ".reportgen", "backups"))
	if err != nil || len(backups) < 1 {
		t.Fatal("upgrade backup missing")
	}
}

func TestIssueCollectionPolicyAndFallbackAreEnforced(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app"}}); err != nil {
		t.Fatal(err)
	}
	opts := Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}
	snapshot := issueSnapshot("bug")
	text := "synthetic body"
	snapshot.Issues[0].Body = &text
	if _, err := SaveIssues(ctx, opts, snapshot, time.Now()); Code(err) != "COLLECTION_POLICY_MISMATCH" {
		t.Fatal("body stored without opt-in")
	}
	config := filepath.Join(dir, "reportgen.yaml")
	file, err := os.OpenFile(config, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = file.WriteString("\ncollection:\n  include_issue_bodies: true\nmapping:\n  issue_type_fallback:\n    bug: defect\n"); err != nil {
		t.Fatal(err)
	}
	if err = file.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err = SaveIssues(ctx, opts, snapshot, time.Now()); Code(err) != "COLLECTION_POLICY_MISMATCH" {
		t.Fatal("missing configured mapping accepted")
	}
	if err = issues.ApplyTypeFallback(&snapshot.Issues[0], map[string]string{"bug": "defect"}); err != nil {
		t.Fatal(err)
	}
	if _, err = SaveIssues(ctx, opts, snapshot, time.Now()); err != nil {
		t.Fatal(err)
	}
	result, err := QueryIssues(ctx, Options{Path: dir}, "app", "", 10)
	if err != nil || len(result.Items) != 1 || result.Items[0].Body != nil || result.Items[0].MappedType == nil || *result.Items[0].MappedType != "defect" || result.Items[0].Type != nil {
		t.Fatal("query lost mapping or exposed body")
	}
}
func TestIssueStoreBindsExpectedWorkspace(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app"}}); err != nil {
		t.Fatal(err)
	}
	opts := Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}, ExpectedWorkspaceID: "00000000000000000000000000000000"}
	if _, err := SaveIssues(ctx, opts, issueSnapshot("label"), time.Now()); Code(err) != "WORKSPACE_ID_MISMATCH" {
		t.Fatal("workspace replacement was accepted")
	}
}

func TestIssueCollectionAcceptsExplicitRenamedRepositoryWithoutDiscovery(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app*"}}); err != nil {
		t.Fatal(err)
	}
	opts := Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}
	first, err := SaveIssues(ctx, opts, issueSnapshot("label"), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	renamed := issueSnapshot("label")
	renamed.Repository.Name = "app-renamed"
	if _, err = SaveIssues(ctx, opts, renamed, time.Now()); err != nil {
		t.Fatal("explicit renamed source required discovery")
	}
	old, err := QueryIssues(ctx, Options{Path: dir}, "app", first.SnapshotID, 10)
	if err != nil || old.Repository.Name != "app" {
		t.Fatal("renaming changed historical snapshot")
	}
}

func TestConfiguredDisclosureBlocksUnfilteredDataOperations(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app"}}); err != nil {
		t.Fatal(err)
	}
	opts := Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}
	saved, err := SaveIssues(ctx, opts, issueSnapshot("label"), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "reportgen.yaml")
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = file.WriteString("\nsecurity:\n  disclosure: {}\n"); err != nil {
		file.Close()
		t.Fatal(err)
	}
	if err = file.Close(); err != nil {
		t.Fatal(err)
	}
	if got, err := QueryIssues(ctx, Options{Path: dir}, "app", saved.SnapshotID, 10); Code(err) != "DISCLOSURE_ENFORCEMENT_UNAVAILABLE" || len(got.Items) != 0 {
		t.Fatal("configured policy was bypassed by issue query")
	}
	if got, err := QueryRepositories(ctx, Options{Path: dir}, "", 10); Code(err) != "DISCLOSURE_ENFORCEMENT_UNAVAILABLE" || len(got.Repositories) != 0 {
		t.Fatal("configured policy was bypassed by repository query")
	}
	if _, err = IssueCollectionSettings(ctx, opts, "app"); Code(err) != "POLICY_DENIED" {
		t.Fatal("collection could run without policy enforcement")
	}
	called := false
	if err = WithRepositoryPreviewScope(ctx, opts, "100", func() error { called = true; return nil }); Code(err) != "DISCLOSURE_ENFORCEMENT_UNAVAILABLE" || called {
		t.Fatal("preview bypassed policy")
	}
	if _, err = Show(ctx, Options{Path: dir}); err != nil {
		t.Fatal("redacted workspace metadata unavailable")
	}
	if _, err = Backup(ctx, Options{Path: dir}); Code(err) != "DISCLOSURE_ENFORCEMENT_UNAVAILABLE" {
		t.Fatal("raw backup bypassed policy")
	}
	lockPath := filepath.Join(dir, ".reportgen.lock")
	if err = os.Remove(lockPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	plan := append([]migration(nil), migrations...)
	plan = append(plan, migration{version: schemaVersion + 1, apply: func(context.Context, *sql.Tx) error { return nil }})
	if _, err = upgradeWith(ctx, Options{Path: dir}, plan); Code(err) != "DISCLOSURE_ENFORCEMENT_UNAVAILABLE" {
		t.Fatal("migration backup bypassed policy")
	}
	if _, err = os.Stat(lockPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("blocked upgrade created a lock artifact")
	}
	if _, err = os.Stat(filepath.Join(dir, ".reportgen", "backups")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("blocked operations produced backup artifacts")
	}
	if err = os.WriteFile(path, original, 0600); err != nil {
		t.Fatal(err)
	}
	got, err := QueryIssues(ctx, Options{Path: dir}, "app", saved.SnapshotID, 10)
	if err != nil || len(got.Items) != 1 || got.Items[0].Title != "Example" {
		t.Fatal("blocked operations changed prior data")
	}
}

func TestUpgradeRechecksDisclosureAfterInitialRead(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization"}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "reportgen.yaml")
	plan := append([]migration(nil), migrations...)
	plan = append(plan, migration{version: schemaVersion + 1, apply: func(context.Context, *sql.Tx) error { return nil }})
	_, err := upgradeWithHooks(ctx, Options{Path: dir}, plan, nil, func() {
		file, e := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = file.WriteString("\nsecurity:\n  disclosure: {}\n"); e != nil {
			file.Close()
			t.Fatal(e)
		}
		if e = file.Close(); e != nil {
			t.Fatal(e)
		}
	})
	if Code(err) != "DISCLOSURE_ENFORCEMENT_UNAVAILABLE" {
		t.Fatal("upgrade ignored later disclosure policy")
	}
	if _, err = os.Stat(filepath.Join(dir, ".reportgen", "backups")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("blocked upgrade produced backup")
	}
	if info, err := Show(ctx, Options{Path: dir}); err != nil || info.DatabaseSchemaVersion != schemaVersion {
		t.Fatal("blocked upgrade changed database")
	}
}
