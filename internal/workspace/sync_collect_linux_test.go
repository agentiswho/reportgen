//go:build linux

package workspace

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/agentiswho/reportgen/internal/github"
	"github.com/agentiswho/reportgen/internal/issues"
)

type syncFixtureSource struct {
	responses []github.Response
	requests  []github.IssueGraphQLRequest
	onRequest func()
}

func (*syncFixtureSource) Host() string { return "github.com" }
func (s *syncFixtureSource) IssueGraphQL(_ context.Context, req github.IssueGraphQLRequest) (github.Response, error) {
	s.requests = append(s.requests, req)
	if s.onRequest != nil {
		s.onRequest()
	}
	if len(s.requests) > len(s.responses) {
		return github.Response{}, fmt.Errorf("fixture exhausted")
	}
	return s.responses[len(s.requests)-1], nil
}

func syncFixturePage(viewer, repository int, title, updated string, next bool) github.Response {
	page := `{"hasNextPage":false,"endCursor":null}`
	if next {
		page = `{"hasNextPage":true,"endCursor":"next"}`
	}
	body := fmt.Sprintf(`{"viewer":{"databaseId":%d},"repository":{"databaseId":%d,"name":"app","nameWithOwner":"example/app","owner":{"login":"example"},"issues":{"nodes":[{"databaseId":1,"number":10,"title":%q,"state":"OPEN","stateReason":null,"createdAt":"2000-01-01T00:00:00Z","updatedAt":%q,"closedAt":null,"issueType":null,"milestone":null,"labels":{"nodes":[],"pageInfo":{"hasNextPage":false,"endCursor":null}},"assignees":{"nodes":[],"pageInfo":{"hasNextPage":false,"endCursor":null}}}],"pageInfo":%s}}}`, viewer, repository, title, updated, page)
	return github.Response{Status: 200, Capability: github.Supported, Body: []byte(body)}
}

func newSyncCollectFixture(t *testing.T) (context.Context, Options) {
	t.Helper()
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app"}}); err != nil {
		t.Fatal(err)
	}
	opts := Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}
	source := &syncFixtureSource{responses: []github.Response{syncFixturePage(100, 101, "Example", "2000-01-02T00:00:00Z", false)}}
	base, err := issues.CollectVerified(ctx, source, issues.Scope{Host: "github.com", Owner: "example", Repository: "app"}, "100")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = SaveIssues(ctx, opts, base, time.Now()); err != nil {
		t.Fatal(err)
	}
	return ctx, opts
}

func TestIssueSyncSessionCollectsVerifiedFullAndDelta(t *testing.T) {
	ctx, opts := newSyncCollectFixture(t)
	now := time.Now().UTC().Truncate(time.Second).Add(-2 * time.Hour)
	first, err := startIssueSyncSession(ctx, opts, "app", now, time.Minute, syncSourceClock{SourceDate: now, ReceivedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	defer first.close()
	full := &syncFixtureSource{responses: []github.Response{syncFixturePage(100, 101, "Example", "2000-01-02T00:00:00Z", false)}}
	result, quality, err := first.collectAndCommit(ctx, full)
	if err != nil || result.Status != "committed" || !result.Reused || quality != resourceSyncPartial || len(full.requests) != 1 || full.requests[0].Since != "" {
		t.Fatal("verified full collection failed", err)
	}
	then := now.Add(time.Hour)
	second, err := startIssueSyncSession(ctx, opts, "app", then, time.Minute, syncSourceClock{SourceDate: then, ReceivedAt: then})
	if err != nil {
		t.Fatal(err)
	}
	defer second.close()
	delta := &syncFixtureSource{responses: []github.Response{syncFixturePage(100, 101, "Changed", syncStamp(now.Add(30*time.Minute)), false)}}
	result, quality, err = second.collectAndCommit(ctx, delta)
	if err != nil || result.Status != "committed" || quality != resourceSyncPartial || len(delta.requests) != 1 || delta.requests[0].Since != syncStamp(now.Add(-time.Minute-time.Second)) {
		t.Fatal("verified delta collection failed", err)
	}
	dataset, err := QueryIssues(ctx, Options{Path: opts.Path}, "app", result.SnapshotID, 10)
	if err != nil || dataset.Status != "partial" || len(dataset.Items) != 1 || dataset.Items[0].Title != "Changed" {
		t.Fatal("delta output was not retained", err)
	}
	started := time.Now().UTC()
	fullAgain, err := startIssueSyncSessionMode(ctx, opts, "app", started, time.Minute, syncSourceClock{SourceDate: then, ReceivedAt: started}, issueSyncFull)
	if err != nil {
		t.Fatal(err)
	}
	defer fullAgain.close()
	fullSource := &syncFixtureSource{responses: []github.Response{syncFixturePage(100, 101, "Changed", syncStamp(now.Add(30*time.Minute)), false)}}
	fullResult, fullQuality, err := fullAgain.collectAndCommit(ctx, fullSource)
	if err != nil || fullResult.Status != "committed" || !fullResult.Reused || fullQuality != resourceSyncPartial || len(fullSource.requests) != 1 || fullSource.requests[0].Since != "" {
		t.Fatal("explicit full requested incremental data", err)
	}
}

func TestIssueSyncSessionRejectsPartialOrWrongSourceWithoutCheckpoint(t *testing.T) {
	for _, tc := range []struct {
		name  string
		pages []github.Response
	}{
		{"wrong viewer on later page", []github.Response{syncFixturePage(100, 101, "Example", "2000-01-02T00:00:00Z", true), syncFixturePage(101, 101, "Other", "2000-01-02T00:00:00Z", false)}},
		{"wrong repository", []github.Response{syncFixturePage(100, 102, "Example", "2000-01-02T00:00:00Z", true), syncFixturePage(100, 102, "Other", "2000-01-02T00:00:00Z", false)}},
		{"partial response", []github.Response{{Partial: true}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, opts := newSyncCollectFixture(t)
			now := time.Now().UTC().Truncate(time.Second).Add(-2 * time.Hour)
			session, err := startIssueSyncSession(ctx, opts, "app", now, time.Minute, syncSourceClock{SourceDate: now, ReceivedAt: now})
			if err != nil {
				t.Fatal(err)
			}
			defer session.close()
			source := &syncFixtureSource{responses: tc.pages}
			if _, _, err = session.collectAndCommit(ctx, source); err == nil {
				t.Fatal("invalid source committed")
			}
			if tc.name == "wrong repository" && len(source.requests) != 1 {
				t.Fatal("wrong repository triggered further page requests")
			}
			store, err := openIssueStore(ctx, opts, false)
			if err != nil {
				t.Fatal(err)
			}
			var count int
			if err = store.db.db.QueryRowContext(ctx, `SELECT count(*) FROM issue_sync_checkpoints`).Scan(&count); err != nil || count != 0 {
				store.close()
				t.Fatal("invalid source advanced checkpoint", err)
			}
			store.close()
			if err = session.finish(ctx, "failed", "SOURCE_FAILED", now.Add(time.Hour)); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestIssueSyncSessionReportsCancellationWithoutCheckpoint(t *testing.T) {
	for _, duringFetch := range []bool{false, true} {
		t.Run(fmt.Sprint(duringFetch), func(t *testing.T) {
			parent, opts := newSyncCollectFixture(t)
			now := time.Now().UTC().Truncate(time.Second).Add(-2 * time.Hour)
			session, err := startIssueSyncSession(parent, opts, "app", now, time.Minute, syncSourceClock{SourceDate: now, ReceivedAt: now})
			if err != nil {
				t.Fatal(err)
			}
			defer session.close()
			ctx, cancel := context.WithCancel(parent)
			defer cancel()
			source := &syncFixtureSource{responses: []github.Response{syncFixturePage(100, 101, "Example", "2000-01-02T00:00:00Z", false)}}
			if duringFetch {
				source.onRequest = cancel
			} else {
				cancel()
			}
			_, state, err := session.collectAndCommit(ctx, source)
			if err == nil || state != resourceSyncCancelled || !duringFetch && len(source.requests) != 0 {
				t.Fatal("cancellation was not reported", err)
			}
			store, err := openIssueStore(parent, opts, false)
			if err != nil {
				t.Fatal(err)
			}
			var count int
			if err = store.db.db.QueryRowContext(parent, `SELECT count(*) FROM issue_sync_checkpoints`).Scan(&count); err != nil || count != 0 {
				store.close()
				t.Fatal("cancelled run advanced checkpoint", err)
			}
			store.close()
			if err = session.finish(parent, "cancelled", "CANCELED", now.Add(time.Hour)); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestIssueSyncSessionKeepsFetchSettingsForRunningRequest(t *testing.T) {
	ctx, opts := newSyncCollectFixture(t)
	configPath := filepath.Join(opts.Path, "reportgen.yaml")
	original, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	withBodies := append(append([]byte(nil), original...), []byte("\ncollection:\n  include_issue_bodies: true\n")...)
	if err = os.WriteFile(configPath, withBodies, 0o600); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second).Add(-2 * time.Hour)
	session, err := startIssueSyncSession(ctx, opts, "app", now, time.Minute, syncSourceClock{SourceDate: now, ReceivedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	defer session.close()
	first := syncFixturePage(100, 101, "Example", "2000-01-02T00:00:00Z", true)
	second := syncFixturePage(100, 101, "Second", "2000-01-02T00:00:00Z", false)
	first.Body = []byte(strings.Replace(string(first.Body), `"issueType":null`, `"body":"synthetic","issueType":null`, 1))
	second.Body = []byte(strings.Replace(string(second.Body), `"issueType":null`, `"body":"synthetic","issueType":null`, 1))
	second.Body = []byte(strings.Replace(string(second.Body), `"databaseId":1,"number":10`, `"databaseId":2,"number":11`, 1))
	source := &syncFixtureSource{responses: []github.Response{first, second}, onRequest: func() {
		if err := os.WriteFile(configPath, original, 0o600); err != nil {
			t.Fatal(err)
		}
	}}
	if _, _, err = session.collectAndCommit(ctx, source); err == nil || len(source.requests) != 2 || !source.requests[0].IncludeBody || !source.requests[1].IncludeBody {
		t.Fatal("running request did not retain initial settings", err)
	}
	store, err := openIssueStore(ctx, opts, false)
	if err != nil {
		t.Fatal(err)
	}
	var count int
	if err = store.db.db.QueryRowContext(ctx, `SELECT count(*) FROM issue_sync_checkpoints`).Scan(&count); err != nil || count != 0 {
		store.close()
		t.Fatal("changed settings advanced checkpoint", err)
	}
	store.close()
	if err = session.finish(ctx, "failed", "SOURCE_FAILED", now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
}

func syncFixtureWithLabel(page github.Response, label string) github.Response {
	old := `"labels":{"nodes":[]`
	newValue := fmt.Sprintf(`"labels":{"nodes":[{"id":"label_a","name":%q,"color":"abcdef"}]`, label)
	page.Body = []byte(strings.Replace(string(page.Body), old, newValue, 1))
	return page
}

func newSyncReconciliationFixture(t *testing.T) (context.Context, Options, *issueSyncSession, time.Time) {
	return newSyncReconciliationFixtureMode(t, issueSyncAuto)
}

func newSyncReconciliationFixtureMode(t *testing.T, mode issueSyncMode) (context.Context, Options, *issueSyncSession, time.Time) {
	t.Helper()
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app"}}); err != nil {
		t.Fatal(err)
	}
	opts := Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}
	now := time.Now().UTC().Truncate(time.Second).Add(-time.Minute)
	updated := now.Add(30 * time.Second)
	oldPage := syncFixtureWithLabel(syncFixturePage(100, 101, "Example", syncStamp(updated), false), "old")
	base, err := issues.CollectVerified(ctx, &syncFixtureSource{responses: []github.Response{oldPage}}, issues.Scope{Host: "github.com", Owner: "example", Repository: "app"}, "100")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = SaveIssues(ctx, opts, base, time.Now()); err != nil {
		t.Fatal(err)
	}
	first, err := startIssueSyncSession(ctx, opts, "app", now, time.Minute, syncSourceClock{SourceDate: now, ReceivedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = first.collectAndCommit(ctx, &syncFixtureSource{responses: []github.Response{oldPage}}); err != nil {
		first.close()
		t.Fatal(err)
	}
	started := time.Now().UTC()
	second, err := startIssueSyncSessionMode(ctx, opts, "app", started, time.Minute, syncSourceClock{SourceDate: now, ReceivedAt: started}, mode)
	if err != nil || second.plan.Mode != "incremental" {
		if second != nil {
			second.close()
		}
		t.Fatal("incremental session unavailable", err)
	}
	t.Cleanup(second.close)
	return ctx, opts, second, updated
}

func TestIssueSyncExplicitIncrementalDoesNotFetchFullOnConflict(t *testing.T) {
	ctx, opts, session, updated := newSyncReconciliationFixtureMode(t, issueSyncIncremental)
	previousRun := session.plan.checkpoint.run
	changed := syncFixtureWithLabel(syncFixturePage(100, 101, "Example", syncStamp(updated), false), "renamed")
	source := &syncFixtureSource{responses: []github.Response{changed, changed}}
	if _, _, err := session.collectAndCommit(ctx, source); Code(err) != "RECONCILIATION_REQUIRED" || len(source.requests) != 1 || session.plan.Mode != "incremental" {
		t.Fatal("explicit incremental mode fetched full or committed", err)
	}
	store, err := openIssueStore(ctx, opts, false)
	if err != nil {
		t.Fatal(err)
	}
	defer store.close()
	var checkpoint string
	if err = store.db.db.QueryRowContext(ctx, `SELECT run_id FROM issue_sync_checkpoints WHERE repository_id='101'`).Scan(&checkpoint); err != nil || checkpoint != previousRun {
		t.Fatal("explicit incremental conflict advanced checkpoint", err)
	}
}

func TestIssueSyncSessionReconcilesMetadataConflictWithFullObservation(t *testing.T) {
	ctx, opts, session, updated := newSyncReconciliationFixture(t)
	changed := syncFixtureWithLabel(syncFixturePage(100, 101, "Example", syncStamp(updated), false), "renamed")
	source := &syncFixtureSource{responses: []github.Response{changed, changed}}
	result, quality, err := session.collectAndCommit(ctx, source)
	if err != nil || quality != resourceSyncPartial || len(source.requests) != 2 || source.requests[0].Since == "" || source.requests[1].Since != "" {
		t.Fatal("metadata conflict did not reconcile with full fetch", err)
	}
	dataset, err := QueryIssues(ctx, Options{Path: opts.Path}, "app", result.SnapshotID, 10)
	if err != nil || len(dataset.Items) != 1 || len(dataset.Items[0].Labels) != 1 || dataset.Items[0].Labels[0].Name != "renamed" || dataset.Status != "partial" {
		t.Fatal("reconciled data missing", err)
	}
	store, err := openIssueStore(ctx, opts, false)
	if err != nil {
		t.Fatal(err)
	}
	defer store.close()
	var mode, status string
	if err = store.db.db.QueryRowContext(ctx, `SELECT mode,status FROM issue_sync_runs WHERE id=?`, session.plan.RunID).Scan(&mode, &status); err != nil || mode != "full" || status != "success" {
		t.Fatal("reconciled run not recorded", err)
	}
}

func TestIssueSyncSessionDoesNotAdvanceWhenFullReconciliationIsIncomplete(t *testing.T) {
	ctx, opts, session, updated := newSyncReconciliationFixture(t)
	previousRun := session.plan.checkpoint.run
	changed := syncFixtureWithLabel(syncFixturePage(100, 101, "Example", syncStamp(updated), false), "renamed")
	source := &syncFixtureSource{responses: []github.Response{changed, {Partial: true}}}
	if _, _, err := session.collectAndCommit(ctx, source); err == nil || len(source.requests) != 2 {
		t.Fatal("incomplete reconciliation accepted", err)
	}
	store, err := openIssueStore(ctx, opts, false)
	if err != nil {
		t.Fatal(err)
	}
	var checkpoint, mode, status string
	if err = store.db.db.QueryRowContext(ctx, `SELECT run_id FROM issue_sync_checkpoints WHERE repository_id='101'`).Scan(&checkpoint); err != nil || checkpoint != previousRun {
		store.close()
		t.Fatal("incomplete reconciliation advanced checkpoint", err)
	}
	if err = store.db.db.QueryRowContext(ctx, `SELECT mode,status FROM issue_sync_runs WHERE id=?`, session.plan.RunID).Scan(&mode, &status); err != nil || mode != "incremental" || status != "running" {
		store.close()
		t.Fatal("incomplete reconciliation mutated run", err)
	}
	store.close()
}

func TestIssueSyncSessionRejectsConcurrentObservationDuringReconciliation(t *testing.T) {
	ctx, opts, session, updated := newSyncReconciliationFixture(t)
	previousRun := session.plan.checkpoint.run
	oldPage := syncFixtureWithLabel(syncFixturePage(100, 101, "Example", syncStamp(updated), false), "old")
	old, err := issues.CollectVerified(ctx, &syncFixtureSource{responses: []github.Response{oldPage}}, issues.Scope{Host: "github.com", Owner: "example", Repository: "app"}, "100")
	if err != nil {
		t.Fatal(err)
	}
	changed := syncFixtureWithLabel(syncFixturePage(100, 101, "Example", syncStamp(updated), false), "renamed")
	var source *syncFixtureSource
	var concurrentErr error
	source = &syncFixtureSource{responses: []github.Response{changed, changed}, onRequest: func() {
		if len(source.requests) == 2 {
			_, concurrentErr = SaveIssues(ctx, opts, old, time.Now())
		}
	}}
	_, _, err = session.collectAndCommit(ctx, source)
	if concurrentErr != nil || Code(err) != "SYNC_CONFLICT" || session.plan.Mode != "full" {
		t.Fatal("concurrent observation was not rejected", err, concurrentErr)
	}
	store, err := openIssueStore(ctx, opts, false)
	if err != nil {
		t.Fatal(err)
	}
	var checkpoint string
	if err = store.db.db.QueryRowContext(ctx, `SELECT run_id FROM issue_sync_checkpoints WHERE repository_id='101'`).Scan(&checkpoint); err != nil || checkpoint != previousRun {
		store.close()
		t.Fatal("concurrent observation advanced checkpoint", err)
	}
	store.close()
	if err = session.finish(ctx, "failed", "RECONCILIATION_REQUIRED", time.Now()); err != nil {
		t.Fatal("promoted run could not be finished", err)
	}
}

func TestIssueSyncSessionRetriesAfterPromotedCommitFailure(t *testing.T) {
	ctx, opts, session, updated := newSyncReconciliationFixture(t)
	previousRun := session.plan.checkpoint.run
	store, err := openIssueStore(ctx, opts, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.db.db.ExecContext(ctx, `CREATE TRIGGER fail_reconcile_checkpoint BEFORE UPDATE ON issue_sync_checkpoints BEGIN SELECT RAISE(ABORT,'synthetic failure'); END`); err != nil {
		store.close()
		t.Fatal(err)
	}
	store.close()
	changed := syncFixtureWithLabel(syncFixturePage(100, 101, "Example", syncStamp(updated), false), "renamed")
	source := &syncFixtureSource{responses: []github.Response{changed, changed}}
	if _, _, err = session.collectAndCommit(ctx, source); err == nil || session.plan.Mode != "full" || len(source.requests) != 2 {
		t.Fatal("failed full commit was not retained for retry", err)
	}
	store, err = openIssueStore(ctx, opts, true)
	if err != nil {
		t.Fatal(err)
	}
	var checkpoint, status string
	if err = store.db.db.QueryRowContext(ctx, `SELECT run_id FROM issue_sync_checkpoints WHERE repository_id='101'`).Scan(&checkpoint); err != nil || checkpoint != previousRun {
		store.close()
		t.Fatal("failed full commit advanced checkpoint", err)
	}
	if err = store.db.db.QueryRowContext(ctx, `SELECT status FROM issue_sync_runs WHERE id=?`, session.plan.RunID).Scan(&status); err != nil || status != "running" {
		store.close()
		t.Fatal("failed full commit lost running state", err)
	}
	if _, err = store.db.db.ExecContext(ctx, `DROP TRIGGER fail_reconcile_checkpoint`); err != nil {
		store.close()
		t.Fatal(err)
	}
	store.close()
	retry := &syncFixtureSource{responses: []github.Response{changed}}
	result, quality, err := session.collectAndCommit(ctx, retry)
	if err != nil || result.Status != "committed" || quality != resourceSyncPartial || len(retry.requests) != 1 || retry.requests[0].Since != "" {
		t.Fatal("full retry failed", err)
	}
	store, err = openIssueStore(ctx, opts, false)
	if err != nil {
		t.Fatal(err)
	}
	defer store.close()
	if err = store.db.db.QueryRowContext(ctx, `SELECT run_id FROM issue_sync_checkpoints WHERE repository_id='101'`).Scan(&checkpoint); err != nil || checkpoint != session.plan.RunID {
		t.Fatal("retried full commit did not advance checkpoint", err)
	}
}

func TestIssueSyncSessionRejectsChangedCollectionSettingsBeforeNetwork(t *testing.T) {
	ctx, opts := newSyncCollectFixture(t)
	now := time.Now().UTC().Truncate(time.Second).Add(-2 * time.Hour)
	session, err := startIssueSyncSession(ctx, opts, "app", now, time.Minute, syncSourceClock{SourceDate: now, ReceivedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	defer session.close()
	configPath := filepath.Join(opts.Path, "reportgen.yaml")
	original, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	changed := append(append([]byte(nil), original...), []byte("\ncollection:\n  include_issue_bodies: true\n")...)
	if err = os.WriteFile(configPath, changed, 0o600); err != nil {
		t.Fatal(err)
	}
	source := &syncFixtureSource{responses: []github.Response{syncFixturePage(100, 101, "Example", "2000-01-02T00:00:00Z", false)}}
	if _, _, err = session.collectAndCommit(ctx, source); err == nil || len(source.requests) != 0 {
		t.Fatal("changed settings reached network", err)
	}
	if err = os.WriteFile(configPath, original, 0o600); err != nil {
		t.Fatal(err)
	}
	if err = session.finish(ctx, "failed", "SOURCE_FAILED", now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
}

func TestIssueSyncSessionRejectsChangedCollectionSettingsAfterFetch(t *testing.T) {
	ctx, opts := newSyncCollectFixture(t)
	now := time.Now().UTC().Truncate(time.Second).Add(-2 * time.Hour)
	session, err := startIssueSyncSession(ctx, opts, "app", now, time.Minute, syncSourceClock{SourceDate: now, ReceivedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	defer session.close()
	configPath := filepath.Join(opts.Path, "reportgen.yaml")
	original, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	changed := append(append([]byte(nil), original...), []byte("\ncollection:\n  include_issue_bodies: true\n")...)
	source := &syncFixtureSource{responses: []github.Response{syncFixturePage(100, 101, "Example", "2000-01-02T00:00:00Z", false)}, onRequest: func() {
		if err := os.WriteFile(configPath, changed, 0o600); err != nil {
			t.Fatal(err)
		}
	}}
	if _, _, err = session.collectAndCommit(ctx, source); err == nil || len(source.requests) != 1 {
		t.Fatal("changed settings committed after fetch", err)
	}
	if err = os.WriteFile(configPath, original, 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := openIssueStore(ctx, opts, false)
	if err != nil {
		t.Fatal(err)
	}
	var count int
	if err = store.db.db.QueryRowContext(ctx, `SELECT count(*) FROM issue_sync_checkpoints`).Scan(&count); err != nil || count != 0 {
		store.close()
		t.Fatal("changed settings advanced checkpoint", err)
	}
	store.close()
	if err = session.finish(ctx, "failed", "SOURCE_FAILED", now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
}
