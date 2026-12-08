//go:build linux

package workspace

import (
	"context"
	"database/sql"
	"errors"
	"sort"
	"strings"

	"github.com/agentiswho/reportgen/internal/events"
	"github.com/agentiswho/reportgen/internal/issues"
)

// timelineRefreshInput contains caller-provided candidates, not proof that a
// timeline is complete or that a source change occurred at a particular time.
// Reconciliation is an explicit bounded list, never an owner-wide scan.
type timelineRefreshInput struct {
	Changed, Active, Incomplete, Reconciliation []int
	Limit                                       int
}

type timelineRefreshItem struct {
	Scope   events.Scope
	Reasons []string
}

type timelineRefreshPlan struct {
	WorkspaceID, SnapshotID string
	ObservationSequence     int64
	Items                   []timelineRefreshItem
	HasMore                 bool
	Coverage                string
}

// planTimelineRefresh is a trusted in-process planning primitive. It performs
// no GitHub calls, writes, or checkpoint updates. The caller must authorize
// disclosure, authenticate the current principal and revalidate workspace,
// repository and issue identity before collection and persistence. The saved
// snapshot pin is evidence of selection, not a guarantee of current access.
func planTimelineRefresh(ctx context.Context, opts Options, repo string, input timelineRefreshInput) (timelineRefreshPlan, error) {
	if input.Limit < 1 || input.Limit > 500 || len(input.Changed)+len(input.Active)+len(input.Incomplete)+len(input.Reconciliation) > 4000 || opts.Principal == nil {
		return timelineRefreshPlan{}, failure("SOURCE_INVALID")
	}
	reasons := make(map[int][]string)
	for _, group := range []struct {
		name string
		ids  []int
	}{{"changed", input.Changed}, {"active", input.Active}, {"incomplete", input.Incomplete}, {"reconciliation", input.Reconciliation}} {
		seen := map[int]bool{}
		for _, number := range group.ids {
			if number < 1 || int64(number) > 2147483647 {
				return timelineRefreshPlan{}, failure("SOURCE_INVALID")
			}
			if !seen[number] {
				reasons[number] = append(reasons[number], group.name)
				seen[number] = true
			}
		}
	}
	numbers := make([]int, 0, len(reasons))
	for number := range reasons {
		numbers = append(numbers, number)
	}
	sort.Ints(numbers)
	s, err := openIssueStoreMode(ctx, opts, false, false)
	if err != nil {
		return timelineRefreshPlan{}, err
	}
	defer s.close()
	if !s.allowed(issues.Repository{Owner: s.scope.Owner, Name: repo}) {
		return timelineRefreshPlan{}, failure("WORKSPACE_SCOPE_MISMATCH")
	}
	tx, err := s.db.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return timelineRefreshPlan{}, sqliteError(err)
	}
	defer tx.Rollback()
	if err = s.checkScope(ctx, tx); err != nil {
		return timelineRefreshPlan{}, err
	}
	var principal sql.NullString
	if err = tx.QueryRowContext(ctx, `SELECT CASE WHEN typeof(principal_id)='text' AND length(CAST(principal_id AS BLOB))<=19 THEN principal_id END FROM source_scope WHERE workspace_id=?`, s.id).Scan(&principal); err != nil {
		return timelineRefreshPlan{}, sqliteError(err)
	}
	if !principal.Valid || !validIssueID(principal.String) || s.observed == nil {
		return timelineRefreshPlan{}, failure("WORKSPACE_PRINCIPAL_UNBOUND")
	}
	if principal.String != *s.observed {
		return timelineRefreshPlan{}, failure("WORKSPACE_PRINCIPAL_MISMATCH")
	}
	repoID, err := uniqueTimelineRepository(ctx, tx, s.scope.Owner, repo)
	if err != nil {
		return timelineRefreshPlan{}, err
	}
	var snapshot string
	var sequence int64
	err = tx.QueryRowContext(ctx, `SELECT CASE WHEN typeof(o.snapshot_id)='text' AND length(CAST(o.snapshot_id AS BLOB))=32 THEN o.snapshot_id END,CASE WHEN typeof(o.sequence)='integer' THEN o.sequence END FROM issue_observations o JOIN issue_snapshots s ON s.id=o.snapshot_id WHERE s.repository_id=? ORDER BY o.sequence DESC LIMIT 1`, repoID).Scan(&snapshot, &sequence)
	if errors.Is(err, sql.ErrNoRows) {
		return timelineRefreshPlan{}, failure("SOURCE_NOT_RETAINED")
	}
	if err != nil {
		return timelineRefreshPlan{}, sqliteError(err)
	}
	if len(snapshot) != 32 || sequence <= 0 {
		return timelineRefreshPlan{}, failure("DATABASE_ERROR")
	}
	for _, ch := range snapshot {
		if !(ch >= '0' && ch <= '9' || ch >= 'a' && ch <= 'f') {
			return timelineRefreshPlan{}, failure("DATABASE_ERROR")
		}
	}
	plan := timelineRefreshPlan{WorkspaceID: s.id, SnapshotID: snapshot, ObservationSequence: sequence, Items: []timelineRefreshItem{}, HasMore: len(numbers) > input.Limit, Coverage: "selection_only"}
	// Validate every supplied candidate, including those past the output limit,
	// before returning any partial plan. The snapshot/number index bounds each read.
	for _, number := range numbers {
		rows, err := tx.QueryContext(ctx, `SELECT CASE WHEN typeof(i.issue_id)='text' AND length(CAST(i.issue_id AS BLOB))<=19 THEN i.issue_id END,CASE WHEN typeof(e.repository_id)='text' AND length(CAST(e.repository_id AS BLOB))<=19 THEN e.repository_id END,CASE WHEN typeof(e.number)='integer' THEN e.number END FROM issue_snapshot_items i LEFT JOIN issue_entities e ON e.id=i.issue_id WHERE i.snapshot_id=? AND i.number=? LIMIT 2`, snapshot, number)
		if err != nil {
			return timelineRefreshPlan{}, sqliteError(err)
		}
		if !rows.Next() {
			err = rows.Err()
			rows.Close()
			if err != nil {
				return timelineRefreshPlan{}, sqliteError(err)
			}
			return timelineRefreshPlan{}, failure("SOURCE_NOT_RETAINED")
		}
		var issueID, entityRepo string
		var entityNumber int
		if err = rows.Scan(&issueID, &entityRepo, &entityNumber); err != nil {
			rows.Close()
			return timelineRefreshPlan{}, sqliteError(err)
		}
		if rows.Next() {
			rows.Close()
			return timelineRefreshPlan{}, failure("SOURCE_INCONSISTENT")
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return timelineRefreshPlan{}, sqliteError(err)
		}
		if !validIssueID(issueID) || entityRepo != repoID || entityNumber != number {
			return timelineRefreshPlan{}, failure("SOURCE_INCONSISTENT")
		}
		if len(plan.Items) < input.Limit {
			plan.Items = append(plan.Items, timelineRefreshItem{Scope: events.Scope{Host: s.scope.Host, Owner: s.scope.Owner, Repository: strings.ToLower(repo), RepositoryID: repoID, IssueID: issueID, IssueNumber: number}, Reasons: append([]string(nil), reasons[number]...)})
		}
	}
	if err = tx.Commit(); err != nil {
		return timelineRefreshPlan{}, sqliteError(err)
	}
	return plan, nil
}
