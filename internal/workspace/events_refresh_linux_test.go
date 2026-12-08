//go:build linux

package workspace

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/agentiswho/reportgen/internal/issues"
)

func TestTimelineRefreshSelectsOnlyExplicitRetainedIssues(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app", "other"}}); err != nil {
		t.Fatal(err)
	}
	opts := Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}
	snapshot := issueSnapshot("label")
	second := snapshot.Issues[0]
	second.ID, second.Number = "2", 11
	third := snapshot.Issues[0]
	third.ID, third.Number = "3", 12
	snapshot.Issues = append(snapshot.Issues, second, third)
	if _, err := SaveIssues(ctx, opts, snapshot, time.Now()); err != nil {
		t.Fatal(err)
	}
	input := timelineRefreshInput{Changed: []int{12, 10, 12}, Active: []int{10}, Incomplete: []int{11}, Reconciliation: []int{10}, Limit: 2}
	plan, err := planTimelineRefresh(ctx, opts, "app", input)
	if err != nil || len(plan.Items) != 2 || !plan.HasMore || plan.Coverage != "selection_only" || plan.ObservationSequence <= 0 || len(plan.SnapshotID) != 32 {
		t.Fatal("unexpected refresh plan", err)
	}
	if plan.Items[0].Scope.IssueNumber != 10 || plan.Items[1].Scope.IssueNumber != 11 || !reflect.DeepEqual(plan.Items[0].Reasons, []string{"changed", "active", "reconciliation"}) || !reflect.DeepEqual(plan.Items[1].Reasons, []string{"incomplete"}) {
		t.Fatal("selection order, deduplication or reasons are wrong")
	}
	if plan.Items[0].Scope.Since != nil || plan.Items[0].Scope.RepositoryID != "101" || plan.Items[0].Scope.IssueID != "1" {
		t.Fatal("plan invented a watermark or lost identity")
	}
	// A later observation does not alter the already returned plan.
	newer := snapshot
	newer.Issues = append([]issues.Issue(nil), snapshot.Issues...)
	newer.Issues[0].Title = "Newer title"
	if _, err = SaveIssues(ctx, opts, newer, time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	next, err := planTimelineRefresh(ctx, opts, "app", input)
	if err != nil || next.ObservationSequence <= plan.ObservationSequence || next.SnapshotID == plan.SnapshotID {
		t.Fatal("selection was not pinned to its observation", err)
	}
}

func TestTimelineRefreshRejectsInvalidAndUnretainedCandidates(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app", "other"}}); err != nil {
		t.Fatal(err)
	}
	opts := Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}
	if _, err := SaveIssues(ctx, opts, issueSnapshot("label"), time.Now()); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		opts Options
		repo string
		in   timelineRefreshInput
		code string
	}{
		{"no principal", Options{Path: dir}, "app", timelineRefreshInput{Limit: 1}, "SOURCE_INVALID"},
		{"wrong principal", Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "101"}}, "app", timelineRefreshInput{Limit: 1}, "WORKSPACE_PRINCIPAL_MISMATCH"},
		{"outside scope", opts, "outside", timelineRefreshInput{Limit: 1}, "WORKSPACE_SCOPE_MISMATCH"},
		{"zero limit", opts, "app", timelineRefreshInput{}, "SOURCE_INVALID"},
		{"invalid number", opts, "app", timelineRefreshInput{Changed: []int{0}, Limit: 1}, "SOURCE_INVALID"},
		{"unretained beyond limit", opts, "app", timelineRefreshInput{Changed: []int{10, 99}, Limit: 1}, "SOURCE_NOT_RETAINED"},
		{"too many candidates", opts, "app", timelineRefreshInput{Changed: make([]int, 4001), Limit: 1}, "SOURCE_INVALID"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result, err := planTimelineRefresh(ctx, tc.opts, tc.repo, tc.in)
			if Code(err) != tc.code || len(result.Items) != 0 {
				t.Fatal("invalid selection accepted", err)
			}
		})
	}
	empty, err := planTimelineRefresh(ctx, opts, "app", timelineRefreshInput{Limit: 1})
	if err != nil || len(empty.Items) != 0 || empty.HasMore || empty.Coverage != "selection_only" {
		t.Fatal("empty explicit selection produced work", err)
	}
}

func TestTimelineRefreshRejectsAmbiguousRetainedNumber(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app"}}); err != nil {
		t.Fatal(err)
	}
	opts := Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}
	snapshot := issueSnapshot("label")
	second := snapshot.Issues[0]
	second.ID, second.Number = "2", 11
	snapshot.Issues = append(snapshot.Issues, second)
	if _, err := SaveIssues(ctx, opts, snapshot, time.Now()); err != nil {
		t.Fatal(err)
	}
	store, err := openIssueStore(ctx, opts, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.db.db.ExecContext(ctx, `UPDATE issue_snapshot_items SET number=10 WHERE issue_id='2'`); err != nil {
		store.close()
		t.Fatal(err)
	}
	store.close()
	if result, err := planTimelineRefresh(ctx, opts, "app", timelineRefreshInput{Changed: []int{10}, Limit: 1}); Code(err) != "SOURCE_INCONSISTENT" || len(result.Items) != 0 {
		t.Fatal("ambiguous retained issue accepted", err)
	}
}
