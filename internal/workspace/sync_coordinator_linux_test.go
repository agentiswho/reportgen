//go:build linux

package workspace

import (
	"context"
	"testing"
	"time"
)

// A synthetic complete resource and a failed issue resource use independent
// SQLite transactions. Issue snapshots are non-atomic and are not represented
// as complete here. Real adapters must bind source evidence and policy.
func TestSyncCoordinatorKeepsOnlySuccessfulResourceCheckpoint(t *testing.T) {
	for _, tc := range []struct {
		name string
		opts syncExecutionOptions
		want resourceSyncState
	}{
		{"strict", syncExecutionOptions{Strict: true}, resourceSyncFailed},
		{"allow partial", syncExecutionOptions{AllowPartial: true}, resourceSyncPartial},
	} {
		t.Run(tc.name, func(t *testing.T) {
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
			store, err := openIssueStore(ctx, opts, true)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = store.db.db.ExecContext(ctx, `CREATE TABLE synthetic_resource (value TEXT NOT NULL, checkpoint TEXT NOT NULL)`); err != nil {
				store.close()
				t.Fatal(err)
			}
			store.close()
			now := time.Date(2026, 1, 4, 0, 0, 0, 0, time.UTC)
			clock := syncSourceClock{SourceDate: now, ReceivedAt: now}
			jobs := []resourceSyncJob{
				{ID: "synthetic/app", Run: func(ctx context.Context) resourceSyncState {
					store, err := openIssueStore(ctx, opts, true)
					if err != nil {
						t.Fatal(err)
					}
					defer store.close()
					tx, err := store.db.db.BeginTx(ctx, nil)
					if err != nil {
						t.Fatal(err)
					}
					defer tx.Rollback()
					if _, err = tx.ExecContext(ctx, `INSERT INTO synthetic_resource(value,checkpoint) VALUES('complete','committed')`); err != nil {
						t.Fatal(err)
					}
					if err = tx.Commit(); err != nil {
						t.Fatal(err)
					}
					return resourceSyncSuccess
				}},
				{ID: "issues/app", Run: func(ctx context.Context) resourceSyncState {
					plan, err := beginIssueSync(ctx, opts, "app", now, time.Minute, clock)
					if err != nil {
						t.Fatal(err)
					}
					if err = finishIssueSync(ctx, opts, plan, "failed", "SOURCE_FAILED", now.Add(time.Minute)); err != nil {
						t.Fatal(err)
					}
					return resourceSyncFailed
				}},
			}
			result, err := coordinateResources(ctx, tc.opts, jobs)
			if err != nil || result.State != tc.want {
				t.Fatal("incorrect overall status", err)
			}
			store, err = openIssueStore(ctx, opts, false)
			if err != nil {
				t.Fatal(err)
			}
			defer store.close()
			var successCount, failedCount, checkpoints int
			if err = store.db.db.QueryRowContext(ctx, `SELECT count(*) FROM synthetic_resource WHERE value='complete' AND checkpoint='committed'`).Scan(&successCount); err != nil || successCount != 1 {
				t.Fatal("successful resource data or checkpoint missing", err)
			}
			if err = store.db.db.QueryRowContext(ctx, `SELECT count(*) FROM issue_sync_runs WHERE repository_id='101' AND status='failed'`).Scan(&failedCount); err != nil || failedCount != 1 {
				t.Fatal("failed run missing", err)
			}
			if err = store.db.db.QueryRowContext(ctx, `SELECT count(*) FROM issue_sync_checkpoints WHERE repository_id='101'`).Scan(&checkpoints); err != nil || checkpoints != 0 {
				t.Fatal("failed resource advanced checkpoint", err)
			}
		})
	}
}
