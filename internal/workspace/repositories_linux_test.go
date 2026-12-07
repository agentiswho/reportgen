//go:build linux

package workspace

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/agentiswho/reportgen/internal/repositories"
)

func repositorySnapshot(name string) repositories.Snapshot {
	return repositories.Snapshot{Host: "github.com", Owner: "example", OwnerType: "organization", OwnerID: "99", Repositories: []repositories.Repository{{ID: "101", Owner: "example", Name: name, URL: "https://github.com/example/" + name, Visibility: "private", Archived: false}}}
}
func TestRepositoryDiscoveryPersistsIdentityAcrossRename(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app*"}}); err != nil {
		t.Fatal(err)
	}
	opts := Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}
	before, err := SaveIssues(ctx, opts, issueSnapshot("label"), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	first, err := SaveRepositories(ctx, opts, repositorySnapshot("app"), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = SaveRepositories(ctx, opts, repositorySnapshot("app-renamed"), time.Now()); err != nil {
		t.Fatal(err)
	}
	results, err := ListRepositories(ctx, Options{Path: dir}, 100)
	if err != nil || len(results.Repositories) != 1 || results.Repositories[0].ID != "101" || results.Repositories[0].Name != "app-renamed" {
		t.Fatal("rename duplicated or lost repository identity")
	}
	historical, err := QueryRepositories(ctx, Options{Path: dir}, first.RunID, 100)
	if err != nil || len(historical.Repositories) != 1 || historical.Repositories[0].Name != "app" {
		t.Fatal("rename changed retained repository run")
	}
	old, err := QueryIssues(ctx, Options{Path: dir}, "app", before.SnapshotID, 10)
	if err != nil || len(old.Items) != 1 || old.Repository.Name != "app" {
		t.Fatal("rename changed retained issue snapshot")
	}
	changed := issueSnapshot("label")
	changed.Repository.Name = "app-renamed"
	if _, err = SaveIssues(ctx, opts, changed, time.Now()); err != nil {
		t.Fatal("renamed repository could not collect issues")
	}
}
func TestRepositoryDryRunDoesNotMutateDatabaseOrJournal(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app*"}}); err != nil {
		t.Fatal(err)
	}
	databasePath := filepath.Join(dir, ".reportgen", "store", databaseName)
	before, err := os.ReadFile(databasePath)
	if err != nil {
		t.Fatal(err)
	}
	opts := Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}
	if _, err := RepositoryCollectionSettings(ctx, opts, true); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(databasePath)
	if err != nil || string(before) != string(after) {
		t.Fatal("dry-run settings changed database")
	}
	journal := databasePath + "-journal"
	if err = os.WriteFile(journal, []byte("synthetic journal"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = RepositoryCollectionSettings(ctx, opts, true); Code(err) != "DATABASE_RECOVERY_REQUIRED" {
		t.Fatal("journal did not block dry run")
	}
	kept, err := os.ReadFile(journal)
	if err != nil || string(kept) != "synthetic journal" {
		t.Fatal("dry run changed journal")
	}
}

func TestRepositoryMigrationFromVersionTwo(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	full := migrations
	migrations = append([]migration(nil), full[:2]...)
	created, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app*"}, Principal: &Principal{Host: "github.com", ID: "100"}})
	migrations = full
	if err != nil {
		t.Fatal(err)
	}
	if _, err = Show(ctx, Options{Path: dir}); Code(err) != "MIGRATION_REQUIRED" {
		t.Fatal("v2 database was not recognized")
	}
	result, err := Upgrade(ctx, Options{Path: dir})
	if err != nil || result.WorkspaceID != created.WorkspaceID || result.DatabaseSchemaVersion != schemaVersion {
		t.Fatal("v2 upgrade failed")
	}
	opts := Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}
	if _, err = SaveRepositories(ctx, opts, repositorySnapshot("app"), time.Now()); err != nil {
		t.Fatal(err)
	}
	if got, err := ListRepositories(ctx, Options{Path: dir}, 100); err != nil || len(got.Repositories) != 1 {
		t.Fatal("repository migration not usable after reopen")
	}
}

func TestRepositoryEmptyRunAndOwnerMismatch(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app*"}}); err != nil {
		t.Fatal(err)
	}
	opts := Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}
	if _, err := SaveRepositories(ctx, opts, repositorySnapshot("app"), time.Now()); err != nil {
		t.Fatal(err)
	}
	bad := repositorySnapshot("app")
	bad.OwnerID = "98"
	if _, err := SaveRepositories(ctx, opts, bad, time.Now()); Code(err) != "WORKSPACE_SCOPE_MISMATCH" {
		t.Fatal("changed owner identity accepted")
	}
	empty := repositorySnapshot("app")
	empty.Repositories = []repositories.Repository{}
	if _, err := SaveRepositories(ctx, opts, empty, time.Now()); err != nil {
		t.Fatal(err)
	}
	got, err := ListRepositories(ctx, Options{Path: dir}, 100)
	if err != nil || got.Status != "complete" || len(got.Repositories) != 0 {
		t.Fatal("complete empty discovery was not retained")
	}
}

func TestPreviewOwnerBindingRemainsStableWhileOutputIsEmitted(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app*"}}); err != nil {
		t.Fatal(err)
	}
	opts := Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}
	entered, release, previewDone := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		previewDone <- WithRepositoryPreviewScope(ctx, opts, "99", func() error { close(entered); <-release; return nil })
	}()
	<-entered
	writerStarted, writerDone := make(chan struct{}), make(chan error, 1)
	go func() {
		close(writerStarted)
		other := repositorySnapshot("app")
		other.OwnerID = "98"
		_, err := SaveRepositories(ctx, opts, other, time.Now())
		writerDone <- err
	}()
	<-writerStarted
	select {
	case <-writerDone:
		t.Fatal("concurrent binding committed before preview completed")
	case <-time.After(100 * time.Millisecond):
	}
	close(release)
	if err := <-previewDone; err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-writerDone:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("writer remained blocked after preview")
	}
	emitted := false
	if err := WithRepositoryPreviewScope(ctx, opts, "99", func() error { emitted = true; return nil }); Code(err) != "WORKSPACE_SCOPE_MISMATCH" || emitted {
		t.Fatal("preview ignored a changed owner binding")
	}
}
