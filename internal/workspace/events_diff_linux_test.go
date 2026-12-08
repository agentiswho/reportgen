//go:build linux

package workspace

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/agentiswho/reportgen/internal/issues"
)

func TestSnapshotDiffRetainsRepeatedTransitionsAndSkipsMissingIssues(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app"}}); err != nil {
		t.Fatal(err)
	}
	opts := Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}
	a := issueSnapshot("label")
	b := issueSnapshot("label")
	b.Issues[0].State = "closed"
	base := time.Date(2026, 1, 3, 0, 0, 0, 0, time.UTC)
	for i, snapshot := range []struct{ closed, missing bool }{{}, {true, false}, {false, false}, {true, false}, {true, false}, {false, true}, {false, false}} {
		value := a
		if snapshot.closed {
			value = b
		}
		if snapshot.missing {
			value.Issues = value.Issues[:0]
		}
		if _, err := SaveIssues(ctx, opts, value, base.Add(time.Duration(i)*time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	store, err := openIssueStore(ctx, opts, false)
	if err != nil {
		t.Fatal(err)
	}
	defer store.close()
	var count, nullTimes, coverage int
	if err = store.db.db.QueryRowContext(ctx, `SELECT count(*),sum(occurred_at IS NULL) FROM observation_diff_events WHERE field='state'`).Scan(&count, &nullTimes); err != nil || count != 3 || nullTimes != 3 {
		t.Fatal("transitions lost or occurrence invented", err)
	}
	if err = store.db.db.QueryRowContext(ctx, `SELECT count(*) FROM observation_diff_coverage WHERE coverage='observed_only'`).Scan(&coverage); err != nil || coverage != 6 {
		t.Fatal("coverage missing", err)
	}
	rows, err := store.db.db.QueryContext(ctx, `SELECT previous_value,new_value,origin,precision,coverage FROM observation_diff_events WHERE field='state' ORDER BY observation_sequence`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	expected := [][2]string{{"open", "closed"}, {"closed", "open"}, {"open", "closed"}}
	i := 0
	for rows.Next() {
		var before, after, origin, precision, status string
		if err = rows.Scan(&before, &after, &origin, &precision, &status); err != nil {
			t.Fatal(err)
		}
		if i >= len(expected) || before != expected[i][0] || after != expected[i][1] || origin != "snapshot_diff" || precision != "observed_only" || status != "observed_only" {
			t.Fatal("wrong observed change")
		}
		i++
	}
	if err = rows.Err(); err != nil || i != 3 {
		t.Fatal("history incomplete", err)
	}
}

func TestSnapshotDiffEventLimitPreservesCoreObservation(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	for _, tc := range []struct {
		name         string
		extra        bool
		wantEvents   int
		wantCoverage string
	}{
		{"at limit", false, 100000, "observed_only"},
		{"over limit", true, 0, "event_limit"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := privateDir(t)
			if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app"}}); err != nil {
				t.Fatal(err)
			}
			opts := Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}
			base := issueSnapshot("label")
			labels := make([]issues.Label, 1000)
			for i := range labels {
				labels[i] = issues.Label{ID: strconv.Itoa(i + 1), Name: "label", Color: "ffffff"}
			}
			base.Issues = nil
			for i := 0; i < 100; i++ {
				item := issueSnapshot("label").Issues[0]
				item.ID = strconv.Itoa(i + 1)
				item.Number = i + 1
				item.Labels = labels
				base.Issues = append(base.Issues, item)
			}
			if tc.extra {
				item := issueSnapshot("label").Issues[0]
				item.ID = "101"
				item.Number = 101
				item.Labels = labels[:1]
				base.Issues = append(base.Issues, item)
			}
			prior := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
			if _, err := SaveIssues(ctx, opts, base, prior); err != nil {
				t.Fatal("baseline", err)
			}
			for i := range base.Issues {
				base.Issues[i].Labels = []issues.Label{}
			}
			if _, err := SaveIssues(ctx, opts, base, prior.Add(time.Minute)); err != nil {
				t.Fatal("source observation failed", err)
			}
			store, err := openIssueStore(ctx, opts, false)
			if err != nil {
				t.Fatal(err)
			}
			defer store.close()
			var observations, events int
			var coverage string
			if err = store.db.db.QueryRowContext(ctx, `SELECT count(*) FROM issue_observations`).Scan(&observations); err != nil || observations != 2 {
				t.Fatal("source observation missing", err)
			}
			if err = store.db.db.QueryRowContext(ctx, `SELECT count(*) FROM observation_diff_events`).Scan(&events); err != nil || events != tc.wantEvents {
				t.Fatal("partial or missing diff", err)
			}
			if err = store.db.db.QueryRowContext(ctx, `SELECT coverage FROM observation_diff_coverage ORDER BY observation_sequence DESC LIMIT 1`).Scan(&coverage); err != nil || coverage != tc.wantCoverage {
				t.Fatal("wrong coverage", err)
			}
			if tc.extra {
				store.close()
				store, err = openIssueStore(ctx, opts, true)
				if err != nil {
					t.Fatal(err)
				}
				if _, err = store.db.db.ExecContext(ctx, `CREATE TRIGGER fail_limit_coverage BEFORE UPDATE ON observation_diff_coverage WHEN NEW.coverage='event_limit' BEGIN SELECT RAISE(ABORT,'synthetic failure'); END`); err != nil {
					t.Fatal(err)
				}
				store.close()
				for i := range base.Issues {
					if i < 100 {
						base.Issues[i].Labels = labels
					} else {
						base.Issues[i].Labels = labels[:1]
					}
				}
				if _, err = SaveIssues(ctx, opts, base, prior.Add(2*time.Minute)); err == nil {
					t.Fatal("failed coverage update committed")
				}
				store, err = openIssueStore(ctx, opts, false)
				if err != nil {
					t.Fatal(err)
				}
				defer store.close()
				if err = store.db.db.QueryRowContext(ctx, `SELECT count(*) FROM issue_observations`).Scan(&observations); err != nil || observations != 2 {
					t.Fatal("failed coverage update left observation", err)
				}
				if err = store.db.db.QueryRowContext(ctx, `SELECT count(*) FROM observation_diff_events`).Scan(&events); err != nil || events != 0 {
					t.Fatal("failed coverage update left events", err)
				}
			}
		})
	}
}

func TestSnapshotDiffRecordsClockRegressionWithoutInventingOrder(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app"}}); err != nil {
		t.Fatal(err)
	}
	opts := Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}
	snapshot := issueSnapshot("label")
	now := time.Date(2026, 1, 3, 0, 0, 0, 0, time.UTC)
	if _, err := SaveIssues(ctx, opts, snapshot, now); err != nil {
		t.Fatal(err)
	}
	snapshot.Issues[0].State = "closed"
	if _, err := SaveIssues(ctx, opts, snapshot, now.Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	store, err := openIssueStore(ctx, opts, false)
	if err != nil {
		t.Fatal(err)
	}
	defer store.close()
	var events, gaps int
	if err = store.db.db.QueryRowContext(ctx, `SELECT count(*) FROM observation_diff_events`).Scan(&events); err != nil || events != 0 {
		t.Fatal("clock regression fabricated event", err)
	}
	if err = store.db.db.QueryRowContext(ctx, `SELECT count(*) FROM observation_diff_coverage WHERE coverage='clock_regressed'`).Scan(&gaps); err != nil || gaps != 1 {
		t.Fatal("clock regression omitted coverage", err)
	}
}

func TestSnapshotDiffMigrationFromFiveRollsBackAndPreservesRows(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	full := migrations
	migrations = append([]migration(nil), full[:5]...)
	_, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app"}, Principal: &Principal{Host: "github.com", ID: "100"}})
	migrations = full
	if err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(filepath.Join(dir, ".reportgen", "store"))
	if err != nil {
		t.Fatal(err)
	}
	db, err := openDatabase(ctx, root, false, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{`INSERT INTO issue_repositories(id,owner,name) VALUES('101','example','app')`, `INSERT INTO issue_entities(id,repository_id,number) VALUES('1','101',10)`, `INSERT INTO timeline_event_entities(id,repository_id,issue_id,event_type,occurred_at) VALUES('legacy','101','1','closed','2026-01-01T00:00:00Z')`} {
		if _, err = db.db.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()
	root.Close()
	plan := append([]migration(nil), full...)
	apply := plan[5].apply
	plan[5].apply = func(ctx context.Context, tx *sql.Tx) error {
		if err := apply(ctx, tx); err != nil {
			return err
		}
		return errors.New("synthetic failure")
	}
	if _, err = upgradeWith(ctx, Options{Path: dir}, plan); Code(err) != "MIGRATION_FAILED" {
		t.Fatal("failed migration accepted", err)
	}
	if _, err = showVersion(ctx, Options{Path: dir}, 5); err != nil {
		t.Fatal("rollback lost old schema", err)
	}
	if _, err = Upgrade(ctx, Options{Path: dir}); err != nil {
		t.Fatal("migration failed", err)
	}
	store, err := openIssueStore(ctx, Options{Path: dir}, false)
	if err != nil {
		t.Fatal(err)
	}
	defer store.close()
	var n int
	if err = store.db.db.QueryRowContext(ctx, `SELECT count(*) FROM timeline_event_entities WHERE id='legacy'`).Scan(&n); err != nil || n != 1 {
		t.Fatal("old timeline lost", err)
	}
	rows, err := store.db.db.QueryContext(ctx, `PRAGMA foreign_key_check`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	if rows.Next() {
		t.Fatal("foreign key violation")
	}
	if err = rows.Err(); err != nil {
		t.Fatal(err)
	}
}

func TestSnapshotDiffFailureRollsBackObservationAndSnapshot(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app"}}); err != nil {
		t.Fatal(err)
	}
	opts := Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}
	a := issueSnapshot("label")
	if _, err := SaveIssues(ctx, opts, a, time.Now()); err != nil {
		t.Fatal(err)
	}
	store, err := openIssueStore(ctx, opts, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.db.db.ExecContext(ctx, `CREATE TRIGGER fail_diff BEFORE INSERT ON observation_diff_events BEGIN SELECT RAISE(ABORT,'synthetic failure'); END`); err != nil {
		t.Fatal(err)
	}
	store.close()
	a.Issues[0].State = "closed"
	if _, err = SaveIssues(ctx, opts, a, time.Now()); err == nil {
		t.Fatal("failure accepted")
	}
	store, err = openIssueStore(ctx, opts, false)
	if err != nil {
		t.Fatal(err)
	}
	defer store.close()
	for _, q := range []string{`SELECT count(*) FROM issue_snapshots`, `SELECT count(*) FROM issue_observations`, `SELECT count(*) FROM observation_diff_coverage`} {
		var n int
		if err = store.db.db.QueryRowContext(ctx, q).Scan(&n); err != nil || n != 1 {
			t.Fatal("partial transaction persisted", err)
		}
	}
}

func TestSnapshotDiffTracksRelationsByStableIdentity(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app"}}); err != nil {
		t.Fatal(err)
	}
	opts := Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}
	a := issueSnapshot("label")
	if _, err := SaveIssues(ctx, opts, a, time.Now()); err != nil {
		t.Fatal(err)
	}
	b := issueSnapshot("label")
	b.Issues[0].Labels[0].ID = "21"
	b.Issues[0].Assignees = b.Issues[0].Assignees[:0]
	b.Issues[0].Milestone = nil
	if _, err := SaveIssues(ctx, opts, b, time.Now()); err != nil {
		t.Fatal(err)
	}
	store, err := openIssueStore(ctx, opts, false)
	if err != nil {
		t.Fatal(err)
	}
	defer store.close()
	for field, want := range map[string]int{"label": 2, "assignee": 1, "milestone": 1, "state": 0} {
		var n int
		if err = store.db.db.QueryRowContext(ctx, `SELECT count(*) FROM observation_diff_events WHERE field=? AND occurred_at IS NULL`, field).Scan(&n); err != nil || n != want {
			t.Fatal("missing relation change", err)
		}
	}
}
