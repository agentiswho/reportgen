//go:build linux

package workspace

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/agentiswho/reportgen/internal/issues"
)

func TestSyncSnapshotReadReconstructsCanonicalRawData(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app"}}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "reportgen.yaml")
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.WriteString("\ncollection:\n  include_issue_bodies: true\n"); err != nil {
		f.Close()
		t.Fatal(err)
	}
	f.Close()
	source := issueSnapshot("label")
	body := "Example body"
	source.Issues[0].Body = &body
	opts := Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}
	saved, err := SaveIssues(ctx, opts, source, time.Now())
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
	if _, err = readIssueSnapshotTx(ctx, tx, strings.Repeat("z", 32)); Code(err) != "SOURCE_INVALID" {
		tx.Rollback()
		t.Fatal("invalid snapshot selector accepted", err)
	}
	if _, err = readIssueSnapshotTx(ctx, tx, strings.Repeat("0", 32)); Code(err) != "SNAPSHOT_NOT_FOUND" {
		tx.Rollback()
		t.Fatal("missing snapshot not reported", err)
	}
	got, err := readIssueSnapshotTx(ctx, tx, saved.SnapshotID)
	if err != nil {
		tx.Rollback()
		t.Fatal(err)
	}
	tx.Rollback()
	_, want, err := canonicalIssues(source)
	if err != nil {
		t.Fatal(err)
	}
	_, actual, err := canonicalIssues(got)
	if err != nil || !bytes.Equal(want, actual) {
		t.Fatal("retained data changed during reconstruction", err)
	}
	if _, err = store.db.db.ExecContext(ctx, `UPDATE issue_snapshot_items SET title='tampered' WHERE snapshot_id=?`, saved.SnapshotID); err != nil {
		t.Fatal(err)
	}
	tx, err = store.db.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err = readIssueSnapshotTx(ctx, tx, saved.SnapshotID); Code(err) != "DATABASE_ERROR" {
		t.Fatal("content digest mismatch accepted", err)
	}
}

func TestSyncSnapshotReadRejectsCorruptEntityBinding(t *testing.T) {
	for _, mutation := range []string{
		`UPDATE issue_entities SET number=11 WHERE id='1'`,
		`UPDATE issue_entities SET repository_id='102' WHERE id='1'`,
	} {
		t.Run(mutation, func(t *testing.T) {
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
			store, err := openIssueStore(ctx, opts, true)
			if err != nil {
				t.Fatal(err)
			}
			defer store.close()
			if _, err = store.db.db.ExecContext(ctx, `INSERT INTO issue_repositories(id,owner,name) VALUES('102','example','other')`); err != nil {
				t.Fatal(err)
			}
			if _, err = store.db.db.ExecContext(ctx, mutation); err != nil {
				t.Fatal(err)
			}
			tx, err := store.db.db.BeginTx(ctx, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback()
			if _, err = readIssueSnapshotTx(ctx, tx, saved.SnapshotID); Code(err) != "DATABASE_ERROR" {
				t.Fatal("mismatched entity binding accepted", err)
			}
		})
	}
}

func TestSyncSnapshotReadRejectsOversizeHiddenOptionalValues(t *testing.T) {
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
	store, err := openIssueStore(ctx, opts, true)
	if err != nil {
		t.Fatal(err)
	}
	defer store.close()
	for _, field := range []string{"body", "state_reason", "mapped_type", "closed_at", "type_name"} {
		if _, err = store.db.db.ExecContext(ctx, `UPDATE issue_snapshot_items SET `+field+`=? WHERE snapshot_id=?`, strings.Repeat("x", (1<<20)+1), saved.SnapshotID); err != nil {
			t.Fatal(err)
		}
		tx, err := store.db.db.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = readIssueSnapshotTx(ctx, tx, saved.SnapshotID); Code(err) != "DATABASE_ERROR" {
			tx.Rollback()
			t.Fatal("oversize optional field was treated as absent", field, err)
		}
		tx.Rollback()
		if _, err = store.db.db.ExecContext(ctx, `UPDATE issue_snapshot_items SET `+field+`=NULL WHERE snapshot_id=?`, saved.SnapshotID); err != nil {
			t.Fatal(err)
		}
	}
}

func TestSyncSnapshotBudgetAccountsForEscapedJSON(t *testing.T) {
	budget := syncSnapshotBudget{limit: 128}
	value := struct {
		Body string `json:"body"`
	}{Body: strings.Repeat("<", 30)}
	if len(value.Body) >= 128 {
		t.Fatal("fixture does not exercise expansion")
	}
	if err := budget.add(value, false); Code(err) != "SOURCE_LIMIT" {
		t.Fatal("escaped content bypassed output budget", err)
	}
	small := syncSnapshotBudget{limit: 128}
	if err := small.add(struct {
		Body string `json:"body"`
	}{Body: "safe"}, false); err != nil {
		t.Fatal("bounded value rejected", err)
	}
}

func TestSyncSnapshotBudgetMatchesActualSerializedFraming(t *testing.T) {
	item := issueSnapshot("unused").Issues[0]
	item.Labels = []issues.Label{}
	item.Assignees = []issues.Assignee{}
	fullItem := item
	for i := 0; i < 1000; i++ {
		fullItem.Labels = append(fullItem.Labels, issues.Label{ID: fmt.Sprint(i + 1), Name: "label <escaped>", Color: "abcdef"})
		fullItem.Assignees = append(fullItem.Assignees, issues.Assignee{ID: fmt.Sprint(i + 1), Login: "person"})
	}
	full := issues.Snapshot{Repository: issueSnapshot("unused").Repository, TypeCapability: "unknown", Issues: []issues.Issue{fullItem}}
	want, err := json.Marshal(full)
	if err != nil {
		t.Fatal(err)
	}
	empty := full
	empty.Issues = []issues.Issue{}
	envelope, err := json.Marshal(empty)
	if err != nil {
		t.Fatal(err)
	}
	budget := syncSnapshotBudget{used: len(envelope), limit: len(want)}
	if err = budget.add(item, false); err != nil {
		t.Fatal(err)
	}
	for i, label := range fullItem.Labels {
		if err = budget.add(label, i > 0); err != nil {
			t.Fatal("valid label framing rejected", err)
		}
	}
	for i, person := range fullItem.Assignees {
		if err = budget.add(person, i > 0); err != nil {
			t.Fatal("valid assignee framing rejected", err)
		}
	}
	if budget.used != len(want) {
		t.Fatal("budget differs from actual serialized length")
	}
}
