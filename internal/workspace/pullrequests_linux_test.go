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
	"github.com/agentiswho/reportgen/internal/pullrequests"
)

func pullRequestSnapshot(reviewState string) pullrequests.Snapshot {
	decision := "APPROVED"
	submitted := "2026-01-02T01:00:00Z"
	closed := "2026-01-02T00:00:00Z"
	return pullrequests.Snapshot{Repository: issues.Repository{ID: "101", Owner: "example", Name: "app"}, PullRequests: []pullrequests.PullRequest{{ID: "pr:PR_node", Number: 10, Title: "Example PR", State: "merged", ReviewDecision: &decision, ReviewDecisionTimeStatus: "not_collected", BaseBranch: "main", HeadBranch: "feature", CreatedAt: "2026-01-01T00:00:00Z", UpdatedAt: "2026-01-02T00:00:00Z", ClosedAt: &closed, MergedAt: &closed, Labels: []issues.Label{{ID: "node:label_a", Name: "triage", Color: "abcdef"}}, Assignees: []issues.Assignee{{ID: "30", Login: "person"}}, Reviews: []pullrequests.Review{{ID: "review:review_a", State: reviewState, CreatedAt: "2026-01-01T00:00:00Z", SubmittedAt: &submitted, Author: &pullrequests.Actor{Type: "User", Login: "reviewer"}}}, ReviewRequests: []pullrequests.ReviewRequest{}, ClosingIssues: []pullrequests.IssueReference{}, ClosingIssuesStatus: "not_collected"}}}
}
func TestPullRequestReviewsPersistIndependentlyAndPreserveHistory(t *testing.T) {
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
	first, err := SavePullRequests(ctx, opts, pullRequestSnapshot("CHANGES_REQUESTED"), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	repeated, err := SavePullRequests(ctx, opts, pullRequestSnapshot("CHANGES_REQUESTED"), time.Now())
	if err != nil || !repeated.Reused || repeated.SnapshotID != first.SnapshotID {
		t.Fatal("same input duplicated snapshot")
	}
	second, err := SavePullRequests(ctx, opts, pullRequestSnapshot("APPROVED"), time.Now())
	if err != nil || second.SnapshotID == first.SnapshotID {
		t.Fatal("changed review did not make snapshot")
	}
	old, err := QueryPullRequests(ctx, Options{Path: dir}, "app", first.SnapshotID, 10)
	if err != nil || len(old.Items) != 1 || len(old.Items[0].Reviews) != 1 || old.Items[0].Reviews[0].State != "CHANGES_REQUESTED" {
		t.Fatal("historical review changed")
	}
	latest, err := QueryPullRequests(ctx, Options{Path: dir}, "app", "", 10)
	if err != nil || len(latest.Items) != 1 || latest.Items[0].Reviews[0].State != "APPROVED" || latest.Items[0].Number != 10 || latest.Items[0].ID == "1" {
		t.Fatal("PR and issue identity or latest review lost")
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
	if err = db.db.QueryRow("SELECT COUNT(*) FROM pr_reviews").Scan(&count); err != nil || count != 1 {
		t.Fatal("review identity duplicated")
	}
}

func TestPullRequestMigrationFromVersionThree(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	full := migrations
	migrations = append([]migration(nil), full[:3]...)
	created, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app"}, Principal: &Principal{Host: "github.com", ID: "100"}})
	migrations = full
	if err != nil {
		t.Fatal(err)
	}
	if _, err = Show(ctx, Options{Path: dir}); Code(err) != "MIGRATION_REQUIRED" {
		t.Fatal("v3 database was not recognized")
	}
	plan := append([]migration(nil), full...)
	original := plan[3].apply
	plan[3].apply = func(ctx context.Context, tx *sql.Tx) error {
		if err := original(ctx, tx); err != nil {
			return err
		}
		return errors.New("synthetic failure")
	}
	if _, err = upgradeWith(ctx, Options{Path: dir}, plan); Code(err) != "MIGRATION_FAILED" {
		t.Fatal("failed migration not reported")
	}
	old, err := showVersion(ctx, Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}, 3)
	if err != nil || old.WorkspaceID != created.WorkspaceID {
		t.Fatal("v3 data was not preserved")
	}
	result, err := Upgrade(ctx, Options{Path: dir})
	if err != nil || result.WorkspaceID != created.WorkspaceID || result.DatabaseSchemaVersion != schemaVersion {
		t.Fatal("v3 upgrade failed")
	}
	opts := Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}
	if _, err = SavePullRequests(ctx, opts, pullRequestSnapshot("APPROVED"), time.Now()); err != nil {
		t.Fatal(err)
	}
	if got, err := QueryPullRequests(ctx, Options{Path: dir}, "app", "", 100); err != nil || got.Status != "partial" || len(got.Items) != 1 {
		t.Fatal("PR snapshot not available after upgrade")
	}
}

func TestPullRequestPersistenceRejectsInvalidReviewTimes(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app"}}); err != nil {
		t.Fatal(err)
	}
	bad := pullRequestSnapshot("APPROVED")
	early := "2025-01-01T00:00:00Z"
	bad.PullRequests[0].Reviews[0].SubmittedAt = &early
	if _, err := SavePullRequests(ctx, Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}, bad, time.Now()); Code(err) != "SOURCE_INCONSISTENT" {
		t.Fatal("invalid review times entered storage")
	}
}
