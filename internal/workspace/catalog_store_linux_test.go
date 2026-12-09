//go:build linux

package workspace

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/agentiswho/reportgen/internal/catalogs"
	"github.com/agentiswho/reportgen/internal/github"
	"github.com/agentiswho/reportgen/internal/issues"
	"modernc.org/sqlite"
)

var catalogCancelRegistration sync.Once
var catalogCancelRegistrationErr error
var catalogCancelCallback atomic.Pointer[context.CancelFunc]

type cancelAtCommitBoundary struct {
	context.Context
	cancel context.CancelFunc
}

type failedCatalogCommit struct{ err error }

func (f failedCatalogCommit) ExecContext(ctx context.Context, query string, _ ...any) (sql.Result, error) {
	if ctx.Err() != nil || ctx.Done() != nil || query != "COMMIT" {
		return nil, errors.New("commit inherited cancellation")
	}
	return nil, f.err
}
func (c cancelAtCommitBoundary) Err() error {
	err := c.Context.Err()
	if err == nil {
		c.cancel()
	}
	return err
}

func TestCatalogCommitPreservesSuccessAfterCancellationDecision(t *testing.T) {
	cleanConfigEnvironment(t)
	base := context.Background()
	dir := privateDir(t)
	if _, err := Initialize(base, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app"}}); err != nil {
		t.Fatal(err)
	}
	opts := Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}
	store, err := openIssueStore(base, opts, true)
	if err != nil {
		t.Fatal(err)
	}
	defer store.close()
	conn, err := store.db.db.Conn(base)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err = conn.ExecContext(base, "BEGIN IMMEDIATE"); err != nil {
		t.Fatal(err)
	}
	defer conn.ExecContext(base, "ROLLBACK")
	if _, err = conn.ExecContext(base, `INSERT INTO issue_labels(id) VALUES('node:commitBoundary')`); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(base)
	defer cancel()
	started, err := commitCatalog(cancelAtCommitBoundary{Context: ctx, cancel: cancel}, conn)
	if !started || err != nil || !errors.Is(ctx.Err(), context.Canceled) {
		t.Fatal("commit result lost after cancellation", err)
	}
	var count int
	if err = conn.QueryRowContext(base, `SELECT count(*) FROM issue_labels WHERE id='node:commitBoundary'`).Scan(&count); err != nil || count != 1 {
		t.Fatal("commit did not persist", err)
	}
}

func TestCatalogCommitPreservesFailureAfterCancellationDecision(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	commitFailure := errors.New("synthetic commit failure")
	started, err := commitCatalog(cancelAtCommitBoundary{Context: ctx, cancel: cancel}, failedCatalogCommit{err: commitFailure})
	if !started || !errors.Is(err, commitFailure) || !errors.Is(ctx.Err(), context.Canceled) {
		t.Fatal("commit error was replaced by cancellation", err)
	}
}

func catalogScope() catalogs.Scope {
	return catalogs.Scope{Host: "github.com", Owner: "example", Repository: "app", RepositoryID: "101"}
}
func labelCatalog() catalogs.Snapshot {
	return catalogs.Snapshot{Kind: github.CatalogLabels, Repository: issues.Repository{ID: "101", Owner: "example", Name: "app"}, Status: "pages_complete", Consistency: "non_atomic", Labels: []catalogs.Label{{ID: "node:labelA", Name: "Old", Color: "ffffff"}, {ID: "node:labelB", Name: "Unused", Color: "000000"}}}
}

func TestSaveCatalogCanceledContextReturnsContextErrorWithoutWrite(t *testing.T) {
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
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if result, err := SaveCatalog(canceled, opts, catalogScope(), labelCatalog(), time.Now()); !errors.Is(err, context.Canceled) || result.SnapshotID != "" {
		t.Fatal("cancellation was not preserved", err)
	}
	expired, release := context.WithDeadline(ctx, time.Unix(1, 0))
	defer release()
	if result, err := SaveCatalog(expired, opts, catalogScope(), labelCatalog(), time.Now()); !errors.Is(err, context.DeadlineExceeded) || result.SnapshotID != "" {
		t.Fatal("deadline was not preserved", err)
	}
	store, err := openIssueStore(ctx, opts, false)
	if err != nil {
		t.Fatal(err)
	}
	defer store.close()
	for _, query := range []string{`SELECT count(*) FROM catalog_snapshots`, `SELECT count(*) FROM catalog_observations`, `SELECT count(*) FROM issue_labels WHERE id='node:labelB'`} {
		var count int
		if err = store.db.db.QueryRowContext(ctx, query).Scan(&count); err != nil || count != 0 {
			t.Fatal("canceled operation wrote data", err)
		}
	}
}

func TestSaveCatalogCancellationDuringIdentityWriteRollsBack(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	catalogCancelCallback.Store(&cancel)
	defer catalogCancelCallback.Store(nil)
	catalogCancelRegistration.Do(func() {
		catalogCancelRegistrationErr = sqlite.RegisterScalarFunction("reportgen_test_cancel_catalog", 0, func(*sqlite.FunctionContext, []driver.Value) (driver.Value, error) {
			if callback := catalogCancelCallback.Load(); callback != nil {
				(*callback)()
			}
			return int64(0), nil
		})
	})
	if catalogCancelRegistrationErr != nil {
		t.Fatal(catalogCancelRegistrationErr)
	}
	dir := privateDir(t)
	if _, err := Initialize(context.Background(), Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app"}}); err != nil {
		t.Fatal(err)
	}
	opts := Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}
	if _, err := SaveIssues(context.Background(), opts, issueSnapshot("label"), time.Now()); err != nil {
		t.Fatal(err)
	}
	store, err := openIssueStore(context.Background(), opts, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.db.db.Exec(`CREATE TRIGGER cancel_catalog AFTER INSERT ON issue_labels WHEN NEW.id='node:labelA' BEGIN SELECT reportgen_test_cancel_catalog(); END`); err != nil {
		t.Fatal(err)
	}
	store.close()
	if result, err := SaveCatalog(ctx, opts, catalogScope(), labelCatalog(), time.Now()); !errors.Is(err, context.Canceled) || result.SnapshotID != "" {
		t.Fatal("write cancellation not preserved", err)
	}
	store, err = openIssueStore(context.Background(), opts, false)
	if err != nil {
		t.Fatal(err)
	}
	defer store.close()
	for _, q := range []string{`SELECT count(*) FROM catalog_snapshots`, `SELECT count(*) FROM catalog_observations`, `SELECT count(*) FROM issue_labels WHERE id IN ('node:labelA','node:labelB')`} {
		var count int
		if err = store.db.db.QueryRow(q).Scan(&count); err != nil || count != 0 {
			t.Fatal("canceled transaction persisted data", err)
		}
	}
}

type largeCatalogSource struct{ calls int }

func (*largeCatalogSource) Host() string { return "github.com" }
func (s *largeCatalogSource) CatalogGraphQL(_ context.Context, req github.CatalogRequest) (github.Response, error) {
	page := s.calls
	if page >= 30 || page == 0 && req.After != "" || page > 0 && req.After != strconv.Itoa(page) {
		return github.Response{}, fmt.Errorf("invalid fixture pagination")
	}
	s.calls++
	var body strings.Builder
	fmt.Fprintf(&body, `{"viewer":{"databaseId":100},"repository":{"databaseId":101,"name":"app","nameWithOwner":"example/app","owner":{"login":"example"},"catalog":{"pageInfo":{"hasNextPage":%t,"endCursor":%q},"nodes":[`, page < 29, strconv.Itoa(page+1))
	description := strings.Repeat("a", 4096)
	for i := 0; i < 100; i++ {
		if i > 0 {
			body.WriteByte(',')
		}
		id := page*100 + i
		fmt.Fprintf(&body, `{"id":"label%d","name":"name%d","color":"ffffff","description":"%s","isDefault":false,"createdAt":null,"updatedAt":null}`, id, id, description)
	}
	body.WriteString(`]}}}`)
	return github.Response{Status: 200, Body: []byte(body.String())}, nil
}

func TestLargeCatalogCollectorNormalizesAndPersists(t *testing.T) {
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
	source := &largeCatalogSource{}
	collected, err := catalogs.Collect(ctx, source, catalogScope(), "100", github.CatalogLabels)
	if err != nil || source.calls != 30 || len(collected.Labels) != 3000 {
		t.Fatal("collection failed", err)
	}
	result, err := SaveCatalog(ctx, opts, catalogScope(), collected, time.Now())
	if err != nil || result.Count != 3000 || result.SnapshotID == "" {
		t.Fatal("valid catalog could not be persisted", err)
	}
	store, err := openIssueStore(ctx, opts, false)
	if err != nil {
		t.Fatal(err)
	}
	defer store.close()
	var size int
	if err = store.db.db.QueryRowContext(ctx, `SELECT length(content_json) FROM catalog_snapshots WHERE id=?`, result.SnapshotID).Scan(&size); err != nil || size <= 11<<20 || size >= 64<<20 {
		t.Fatal("wrong stored size", err)
	}
}

func TestCatalogReuseRejectsCorruptRetainedContentAndRollsBack(t *testing.T) {
	for _, corruption := range []struct{ name, update string }{
		{"different bytes", `UPDATE catalog_snapshots SET content_json=x'7b7d' WHERE id=?`},
		{"same length changed content", `UPDATE catalog_snapshots SET content_json=CAST(replace(CAST(content_json AS TEXT),'Old','Bad') AS BLOB) WHERE id=?`},
		{"text instead of blob", `UPDATE catalog_snapshots SET content_json=CAST(content_json AS TEXT) WHERE id=?`},
		{"oversized blob", `UPDATE catalog_snapshots SET content_json=zeroblob(67108865) WHERE id=?`},
	} {
		t.Run(corruption.name, func(t *testing.T) {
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
			catalog := labelCatalog()
			first, err := SaveCatalog(ctx, opts, catalogScope(), catalog, time.Now())
			if err != nil {
				t.Fatal(err)
			}
			store, err := openIssueStore(ctx, opts, true)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = store.db.db.ExecContext(ctx, corruption.update, first.SnapshotID); err != nil {
				t.Fatal(err)
			}
			if _, err = store.db.db.ExecContext(ctx, `DELETE FROM issue_labels WHERE id='node:labelB'`); err != nil {
				t.Fatal(err)
			}
			store.close()
			if result, err := SaveCatalog(ctx, opts, catalogScope(), catalog, time.Now()); Code(err) != "DATABASE_ERROR" || result.SnapshotID != "" {
				t.Fatal("corrupt snapshot reused", err)
			}
			store, err = openIssueStore(ctx, opts, false)
			if err != nil {
				t.Fatal(err)
			}
			defer store.close()
			var observations, added int
			if err = store.db.db.QueryRowContext(ctx, `SELECT count(*) FROM catalog_observations`).Scan(&observations); err != nil || observations != 1 {
				t.Fatal("failed reuse added observation", err)
			}
			if err = store.db.db.QueryRowContext(ctx, `SELECT count(*) FROM issue_labels WHERE id='node:labelB'`).Scan(&added); err != nil || added != 0 {
				t.Fatal("failed reuse committed earlier identity", err)
			}
		})
	}
}
func TestCatalogPersistenceRetainsRenamesAndNeverDeletesAbsentIdentities(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app"}}); err != nil {
		t.Fatal(err)
	}
	opts := Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}
	source := issueSnapshot("Old")
	source.Issues[0].Labels[0].ID = "node:labelA"
	if _, err := SaveIssues(ctx, opts, source, time.Now()); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	catalog := labelCatalog()
	first, err := SaveCatalog(ctx, opts, catalogScope(), catalog, now)
	if err != nil {
		t.Fatal(err)
	}
	repeat, err := SaveCatalog(ctx, opts, catalogScope(), catalog, now.Add(time.Minute))
	if err != nil || !repeat.Reused || repeat.SnapshotID != first.SnapshotID {
		t.Fatal("identical content not reused", err)
	}
	catalog.Labels[0].Name = "Renamed"
	renamed, err := SaveCatalog(ctx, opts, catalogScope(), catalog, now.Add(2*time.Minute))
	if err != nil || renamed.SnapshotID == first.SnapshotID {
		t.Fatal("renamed catalog not versioned", err)
	}
	catalog.Labels = []catalogs.Label{}
	empty, err := SaveCatalog(ctx, opts, catalogScope(), catalog, now.Add(3*time.Minute))
	if err != nil || empty.Count != 0 || empty.Consistency != "non_atomic" {
		t.Fatal("empty observation not explicit", err)
	}
	store, err := openIssueStore(ctx, opts, false)
	if err != nil {
		t.Fatal(err)
	}
	defer store.close()
	var count int
	for query, want := range map[string]int{`SELECT count(*) FROM issue_labels`: 2, `SELECT count(*) FROM catalog_snapshots`: 3, `SELECT count(*) FROM catalog_observations`: 4, `SELECT count(*) FROM issue_snapshot_labels WHERE label_id='node:labelA'`: 1} {
		if err = store.db.db.QueryRowContext(ctx, query).Scan(&count); err != nil || count != want {
			t.Fatal("identity or observation lost", err)
		}
	}
	var raw []byte
	if err = store.db.db.QueryRowContext(ctx, `SELECT content_json FROM catalog_snapshots WHERE id=?`, first.SnapshotID).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var prior catalogs.Snapshot
	if json.Unmarshal(raw, &prior) != nil || len(prior.Labels) != 2 || prior.Labels[0].Name != "Old" {
		t.Fatal("old catalog changed")
	}
}
func TestCatalogPersistenceKeepsRawKindsAndRejectsBadSources(t *testing.T) {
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
	base := catalogs.Snapshot{Repository: issues.Repository{ID: "101", Owner: "example", Name: "app"}, Status: "pages_complete", Consistency: "non_atomic"}
	types := base
	types.Kind = github.CatalogIssueTypes
	types.IssueTypes = []catalogs.IssueType{{ID: "node:typeA", Name: "Task", Color: "BLUE", Enabled: false}}
	milestones := base
	milestones.Kind = github.CatalogMilestones
	milestones.Milestones = []catalogs.Milestone{{ID: "node:milestoneA", Number: 1, Title: "Release", State: "open", CreatedAt: "2026-01-01T00:00:00Z", UpdatedAt: "2026-01-02T00:00:00Z", OpenIssues: 0, ClosedIssues: 3}}
	if _, err := SaveCatalog(ctx, opts, catalogScope(), types, time.Now()); err != nil {
		t.Fatal(err)
	}
	result, err := SaveCatalog(ctx, opts, catalogScope(), milestones, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	invalid := milestones
	invalid.Status = "permission_denied"
	if _, err = SaveCatalog(ctx, opts, catalogScope(), invalid, time.Now()); Code(err) != "SOURCE_INVALID" {
		t.Fatal("unavailable source replaced data", err)
	}
	wrong := opts
	wrong.Principal = &Principal{Host: "github.com", ID: "101"}
	if _, err = SaveCatalog(ctx, wrong, catalogScope(), milestones, time.Now()); Code(err) != "WORKSPACE_PRINCIPAL_MISMATCH" {
		t.Fatal("wrong principal accepted", err)
	}
	store, err := openIssueStore(ctx, opts, false)
	if err != nil {
		t.Fatal(err)
	}
	defer store.close()
	var raw []byte
	if err = store.db.db.QueryRowContext(ctx, `SELECT content_json FROM catalog_snapshots WHERE id=?`, result.SnapshotID).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var saved catalogs.Snapshot
	if json.Unmarshal(raw, &saved) != nil || saved.Milestones[0].OpenIssues != 0 || saved.Milestones[0].ClosedIssues != 3 || saved.Milestones[0].DueOn != nil {
		t.Fatal("raw milestone facts changed")
	}
	var count int
	if err = store.db.db.QueryRowContext(ctx, `SELECT count(*) FROM catalog_observations`).Scan(&count); err != nil || count != 2 {
		t.Fatal("failed save changed observations", err)
	}
}

func TestCatalogSaveRollsBackIdentityAndSnapshotOnStorageFailure(t *testing.T) {
	for _, table := range []string{"catalog_snapshots", "catalog_observations"} {
		t.Run(table, func(t *testing.T) {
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
			_, err = store.db.db.ExecContext(ctx, `CREATE TRIGGER fail_catalog BEFORE INSERT ON `+table+` BEGIN SELECT RAISE(ABORT, 'synthetic failure'); END`)
			store.close()
			if err != nil {
				t.Fatal(err)
			}
			if _, err = SaveCatalog(ctx, opts, catalogScope(), labelCatalog(), time.Now()); err == nil {
				t.Fatal("storage failure accepted")
			}
			store, err = openIssueStore(ctx, opts, false)
			if err != nil {
				t.Fatal(err)
			}
			defer store.close()
			for _, query := range []string{`SELECT count(*) FROM issue_labels WHERE id IN ('node:labelA','node:labelB')`, `SELECT count(*) FROM catalog_snapshots`, `SELECT count(*) FROM catalog_observations`} {
				var count int
				if err = store.db.db.QueryRowContext(ctx, query).Scan(&count); err != nil || count != 0 {
					t.Fatal("failed save left partial changes", err)
				}
			}
		})
	}
}

func TestCatalogSaveRejectsRepositoryMismatchAndAmbiguity(t *testing.T) {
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
	settings, err := CatalogCollectionSettings(ctx, opts, "APP")
	if err != nil || settings.Scope.RepositoryID != "101" || settings.Scope.Repository != "app" {
		t.Fatal("retained repository not resolved", err)
	}
	wrongPrincipal := opts
	wrongPrincipal.Principal = &Principal{Host: "github.com", ID: "102"}
	if _, err = CatalogCollectionSettings(ctx, wrongPrincipal, "app"); Code(err) != "WORKSPACE_PRINCIPAL_MISMATCH" {
		t.Fatal("different source principal accepted", err)
	}
	wrongScope := catalogScope()
	wrongScope.RepositoryID = "102"
	wrongCatalog := labelCatalog()
	wrongCatalog.Repository.ID = "102"
	if _, err := SaveCatalog(ctx, opts, wrongScope, wrongCatalog, time.Now()); Code(err) != "WORKSPACE_SCOPE_MISMATCH" {
		t.Fatal("different repository identity accepted", err)
	}
	store, err := openIssueStore(ctx, opts, true)
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.db.db.ExecContext(ctx, `INSERT INTO issue_repositories(id,owner,name) VALUES('102','EXAMPLE','APP')`)
	store.close()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = SaveCatalog(ctx, opts, catalogScope(), labelCatalog(), time.Now()); Code(err) != "SOURCE_INCONSISTENT" {
		t.Fatal("ambiguous repository accepted", err)
	}
	if _, err = CatalogCollectionSettings(ctx, opts, "app"); Code(err) != "SOURCE_INCONSISTENT" {
		t.Fatal("ambiguous repository reached source selection", err)
	}
	store, err = openIssueStore(ctx, opts, false)
	if err != nil {
		t.Fatal(err)
	}
	defer store.close()
	var count int
	if err = store.db.db.QueryRowContext(ctx, `SELECT count(*) FROM catalog_observations`).Scan(&count); err != nil || count != 0 {
		t.Fatal("rejected source changed observations", err)
	}
}

func TestCatalogMigrationPreservesVersionThreeAndRollsBackFailure(t *testing.T) {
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
	root, err := os.OpenRoot(filepath.Join(dir, ".reportgen", "store"))
	if err != nil {
		t.Fatal(err)
	}
	db, err := openDatabase(ctx, root, false, time.Second)
	if err != nil {
		root.Close()
		t.Fatal(err)
	}
	if _, err = db.db.ExecContext(ctx, `INSERT INTO issue_repositories(id,owner,name) VALUES('101','example','app')`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	root.Close()
	plan := append([]migration(nil), full...)
	actual := plan[3].apply
	plan[3].apply = func(ctx context.Context, tx *sql.Tx) error {
		if err := actual(ctx, tx); err != nil {
			return err
		}
		return errors.New("synthetic failure")
	}
	if _, err = upgradeWith(ctx, Options{Path: dir}, plan); Code(err) != "MIGRATION_FAILED" {
		t.Fatal("failed migration accepted", err)
	}
	if shown, err := showVersion(ctx, Options{Path: dir}, 3); err != nil || shown.WorkspaceID != created.WorkspaceID {
		t.Fatal("rollback failed", err)
	}
	upgraded, err := Upgrade(ctx, Options{Path: dir})
	if err != nil || upgraded.DatabaseSchemaVersion != schemaVersion {
		t.Fatal("upgrade failed", err)
	}
	opts := Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}
	if _, err = SaveCatalog(ctx, opts, catalogScope(), labelCatalog(), time.Now()); err != nil {
		t.Fatal("retained repository was lost", err)
	}
	backups, err := os.ReadDir(filepath.Join(dir, ".reportgen", "backups"))
	if err != nil || len(backups) != 2 {
		t.Fatal("migration backups missing", err)
	}
}
