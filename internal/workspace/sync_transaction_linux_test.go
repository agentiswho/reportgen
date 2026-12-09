//go:build linux

package workspace

import (
	"context"
	"database/sql"
	"encoding/json"
	"testing"
	"time"
)

func TestIssueSnapshotCanRollbackWithCallerTransaction(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app"}}); err != nil {
		t.Fatal(err)
	}
	opts := Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}
	prepared, err := prepareIssueSnapshot(issueSnapshot("label"))
	if err != nil {
		t.Fatal(err)
	}
	store, err := openIssueStore(ctx, opts, true)
	if err != nil {
		t.Fatal(err)
	}
	defer store.close()
	tx, err := store.db.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	info, err := store.saveIssueSnapshotTx(ctx, tx, prepared, time.Now())
	if err != nil || info.SnapshotID == "" {
		t.Fatal("snapshot not staged", err)
	}
	if err = tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{`SELECT count(*) FROM issue_repositories`, `SELECT count(*) FROM issue_snapshots`, `SELECT count(*) FROM issue_entities`, `SELECT count(*) FROM issue_observations`, `SELECT count(*) FROM issue_labels`, `SELECT count(*) FROM issue_assignees`, `SELECT count(*) FROM issue_milestones`, `SELECT count(*) FROM issue_types`, `SELECT count(*) FROM issue_snapshot_items`, `SELECT count(*) FROM issue_snapshot_labels`, `SELECT count(*) FROM issue_snapshot_assignees`} {
		var count int
		if err = store.db.db.QueryRowContext(ctx, query).Scan(&count); err != nil || count != 0 {
			t.Fatal("rollback left partial issue data", err)
		}
	}
	var principal sql.NullString
	if err = store.db.db.QueryRowContext(ctx, `SELECT principal_id FROM source_scope`).Scan(&principal); err != nil || principal.Valid {
		t.Fatal("rollback left source bound", err)
	}
}

func TestIssueSnapshotTransactionRejectsAlteredOrForgedPreparation(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app"}}); err != nil {
		t.Fatal(err)
	}
	store, err := openIssueStore(ctx, Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}, true)
	if err != nil {
		t.Fatal(err)
	}
	defer store.close()
	prepared, err := prepareIssueSnapshot(issueSnapshot("label"))
	if err != nil {
		t.Fatal(err)
	}
	prepared.canonical.Issues[0].Title = "Altered"
	forged := issueSnapshot("label")
	forged.Issues[0].Title = ""
	encoded, err := json.Marshal(forged)
	if err != nil {
		t.Fatal(err)
	}
	for _, candidate := range []preparedIssueSnapshot{prepared, {canonical: forged, encoded: encoded}} {
		tx, err := store.db.db.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = store.saveIssueSnapshotTx(ctx, tx, candidate, time.Now()); Code(err) != "SOURCE_INVALID" {
			tx.Rollback()
			t.Fatal("altered or forged prepared snapshot accepted", err)
		}
		var count int
		if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM issue_snapshots`).Scan(&count); err != nil || count != 0 {
			tx.Rollback()
			t.Fatal("invalid preparation wrote snapshot", err)
		}
		tx.Rollback()
	}
}
