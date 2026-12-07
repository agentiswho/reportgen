//go:build linux

package workspace

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestConfiguredCollectionRequiresExplicitPermissionAndSourceBinding(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app"}}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "reportgen.yaml")
	base, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	policy := "\nsecurity:\n  disclosure:\n    audiences:\n      internal:\n        collect:\n          allowed: true\n          private_repositories: true\n"
	if err = os.WriteFile(path, append(base, []byte(policy)...), 0600); err != nil {
		t.Fatal(err)
	}
	database := filepath.Join(dir, ".reportgen", "store", databaseName)
	before, err := os.ReadFile(database)
	if err != nil {
		t.Fatal(err)
	}
	settings, err := IssueCollectionSettings(ctx, Options{Path: dir}, "app")
	if err != nil || settings.Owner != "example" {
		t.Fatal("authorized preflight was denied")
	}
	after, err := os.ReadFile(database)
	if err != nil || string(before) != string(after) {
		t.Fatal("preflight changed workspace")
	}
	opts := Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}
	if _, err = IssueCollectionSettings(ctx, opts, "app"); err != nil {
		t.Fatal(err)
	}
	issueReceipt, err := SaveIssues(ctx, opts, issueSnapshot("label"), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if issueReceipt.Status != "complete" || issueReceipt.SnapshotID != "" || issueReceipt.Reused != nil {
		t.Fatal("issue receipt leaked snapshot metadata")
	}
	repoReceipt, err := SaveRepositories(ctx, opts, repositorySnapshot("app"), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if repoReceipt.Status != "complete" || repoReceipt.RunID != "" || repoReceipt.Count != nil {
		t.Fatal("repository receipt leaked source metadata")
	}

	if _, err = IssueCollectionSettings(ctx, Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "101"}}, "app"); Code(err) != "WORKSPACE_PRINCIPAL_MISMATCH" {
		t.Fatal("different source principal accepted")
	}
	if _, err = RepositoryCollectionSettings(ctx, opts, true); Code(err) != "DISCLOSURE_ENFORCEMENT_UNAVAILABLE" {
		t.Fatal("unfiltered preview was enabled")
	}
	called := false
	if err = WithRepositoryPreviewScope(ctx, opts, "99", func() error { called = true; return nil }); Code(err) != "DISCLOSURE_ENFORCEMENT_UNAVAILABLE" || called {
		t.Fatal("unfiltered preview escaped")
	}
	before, err = os.ReadFile(database)
	if err != nil {
		t.Fatal(err)
	}
	denied := strings.Replace(policy, "allowed: true", "allowed: false", 1)
	if err = os.WriteFile(path, append(base, []byte(denied)...), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = IssueCollectionSettings(ctx, opts, "other"); Code(err) != "POLICY_DENIED" {
		t.Fatal("denied policy leaked repository scope")
	}
	if _, err = SaveIssues(ctx, opts, issueSnapshot("changed"), time.Now()); Code(err) != "POLICY_DENIED" {
		t.Fatal("denied issue collection accepted")
	}
	if _, err = SaveRepositories(ctx, opts, repositorySnapshot("app"), time.Now()); Code(err) != "POLICY_DENIED" {
		t.Fatal("denied repository collection accepted")
	}
	after, err = os.ReadFile(database)
	if err != nil || string(before) != string(after) {
		t.Fatal("denied collection changed database")
	}
	if _, err = os.Stat(database + "-journal"); !os.IsNotExist(err) {
		t.Fatal("denied collection created a journal")
	}
	unknown := strings.Replace(policy, "private_repositories: true", "private_repositories: false", 1)
	if err = os.WriteFile(path, append(base, []byte(unknown)...), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = IssueCollectionSettings(ctx, opts, "app"); Code(err) != "POLICY_VISIBILITY_UNKNOWN" {
		t.Fatal("unknown visibility treated as public")
	}
}
