//go:build linux

package workspace

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/agentiswho/reportgen/internal/issues"
	"github.com/agentiswho/reportgen/internal/pullrequests"
)

func SavePullRequests(ctx context.Context, opts Options, source pullrequests.Snapshot, observedAt time.Time) (PullRequestCollectionInfo, error) {
	canonical, encoded, err := canonicalPullRequests(source)
	if err != nil {
		return PullRequestCollectionInfo{}, err
	}
	if observedAt.IsZero() {
		return PullRequestCollectionInfo{}, failure("SOURCE_INVALID")
	}
	s, err := openIssueStore(ctx, opts, true)
	if err != nil {
		return PullRequestCollectionInfo{}, err
	}
	defer s.close()
	if !s.allowed(canonical.Repository) {
		return PullRequestCollectionInfo{}, failure("WORKSPACE_SCOPE_MISMATCH")
	}
	tx, err := s.db.db.BeginTx(ctx, nil)
	if err != nil {
		return PullRequestCollectionInfo{}, sqliteError(err)
	}
	defer tx.Rollback()
	if err = s.checkScope(ctx, tx); err != nil {
		return PullRequestCollectionInfo{}, err
	}
	if _, err = tx.ExecContext(ctx, "UPDATE source_scope SET principal_id=? WHERE workspace_id=? AND principal_id IS NULL", *s.observed, s.id); err != nil {
		return PullRequestCollectionInfo{}, sqliteError(err)
	}
	repo := canonical.Repository
	if _, err = tx.ExecContext(ctx, "INSERT INTO issue_repositories(id,owner,name) VALUES(?,?,?) ON CONFLICT(id) DO NOTHING", repo.ID, repo.Owner, repo.Name); err != nil {
		return PullRequestCollectionInfo{}, sqliteError(err)
	}
	var owner, name string
	if err = tx.QueryRowContext(ctx, "SELECT owner,name FROM issue_repositories WHERE id=?", repo.ID).Scan(&owner, &name); err != nil {
		return PullRequestCollectionInfo{}, sqliteError(err)
	}
	if !strings.EqualFold(owner, repo.Owner) {
		return PullRequestCollectionInfo{}, failure("SOURCE_SCOPE_MISMATCH")
	}
	if !strings.EqualFold(name, repo.Name) {
		if _, err = tx.ExecContext(ctx, "UPDATE issue_repositories SET name=? WHERE id=?", repo.Name, repo.ID); err != nil {
			return PullRequestCollectionInfo{}, sqliteError(err)
		}
	}
	digest := sha256.Sum256(encoded)
	var snapshot string
	err = tx.QueryRowContext(ctx, "SELECT id FROM pr_snapshots WHERE repository_id=? AND content_digest=?", repo.ID, digest[:]).Scan(&snapshot)
	reused := err == nil
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return PullRequestCollectionInfo{}, sqliteError(err)
	}
	stamp := observedAt.UTC().Format(time.RFC3339Nano)
	if !reused {
		snapshot, err = randomID()
		if err != nil {
			return PullRequestCollectionInfo{}, err
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO pr_snapshots(id,repository_id,owner,repository_name,content_digest,created_at) VALUES(?,?,?,?,?,?)", snapshot, repo.ID, repo.Owner, repo.Name, digest[:], stamp); err != nil {
			return PullRequestCollectionInfo{}, sqliteError(err)
		}
		for _, item := range canonical.PullRequests {
			if err = savePullRequest(ctx, tx, snapshot, repo.ID, item); err != nil {
				return PullRequestCollectionInfo{}, err
			}
		}
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO pr_observations(snapshot_id,observed_at) VALUES(?,?)", snapshot, stamp); err != nil {
		return PullRequestCollectionInfo{}, sqliteError(err)
	}
	if err = tx.Commit(); err != nil {
		return PullRequestCollectionInfo{}, sqliteError(err)
	}
	return PullRequestCollectionInfo{SnapshotID: snapshot, Reused: reused, Status: "partial"}, nil
}
func savePullRequest(ctx context.Context, tx *sql.Tx, snapshot, repo string, item pullrequests.PullRequest) error {
	if _, err := tx.ExecContext(ctx, "INSERT INTO pr_entities(id,repository_id,number) VALUES(?,?,?) ON CONFLICT(id) DO NOTHING", item.ID, repo, item.Number); err != nil {
		return sqliteError(err)
	}
	var previousRepo string
	var number int
	if err := tx.QueryRowContext(ctx, "SELECT repository_id,number FROM pr_entities WHERE id=?", item.ID).Scan(&previousRepo, &number); err != nil {
		return sqliteError(err)
	}
	if previousRepo != repo || number != item.Number {
		return failure("SOURCE_INCONSISTENT")
	}
	core := item
	core.Labels = []issues.Label{}
	core.Assignees = []issues.Assignee{}
	core.Reviews = []pullrequests.Review{}
	core.ReviewRequests = []pullrequests.ReviewRequest{}
	core.ReviewRequestEvents = []pullrequests.ReviewRequestEvent{}
	core.ReviewDismissalEvents = []pullrequests.ReviewDismissalEvent{}
	data, err := json.Marshal(core)
	if err != nil {
		return failure("SOURCE_INVALID")
	}
	if len(data) > 1<<20 {
		return failure("SOURCE_LIMIT")
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO pr_snapshot_items(snapshot_id,pr_id,number,data,dismissal_storage) VALUES(?,?,?,?,?)", snapshot, item.ID, item.Number, string(data), "relations"); err != nil {
		return sqliteError(err)
	}
	for _, event := range item.ReviewDismissalEvents {
		if _, err = tx.ExecContext(ctx, "INSERT INTO pr_dismissal_events(id,pr_id) VALUES(?,?) ON CONFLICT(id) DO NOTHING", event.ID, item.ID); err != nil {
			return sqliteError(err)
		}
		var owner string
		if err = tx.QueryRowContext(ctx, "SELECT pr_id FROM pr_dismissal_events WHERE id=?", event.ID).Scan(&owner); err != nil {
			return sqliteError(err)
		}
		if owner != item.ID {
			return failure("SOURCE_INCONSISTENT")
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO pr_snapshot_dismissal_events(snapshot_id,pr_id,event_id,created_at,previous_review_state,review_id) VALUES(?,?,?,?,?,?)", snapshot, item.ID, event.ID, event.CreatedAt, event.PreviousReviewState, event.ReviewID); err != nil {
			return sqliteError(err)
		}
	}
	for _, label := range item.Labels {
		if _, err = tx.ExecContext(ctx, "INSERT INTO issue_labels(id) VALUES(?) ON CONFLICT DO NOTHING", label.ID); err != nil {
			return sqliteError(err)
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO pr_snapshot_labels(snapshot_id,pr_id,label_id,name,color) VALUES(?,?,?,?,?)", snapshot, item.ID, label.ID, label.Name, label.Color); err != nil {
			return sqliteError(err)
		}
	}
	for _, person := range item.Assignees {
		if _, err = tx.ExecContext(ctx, "INSERT INTO issue_assignees(id) VALUES(?) ON CONFLICT DO NOTHING", person.ID); err != nil {
			return sqliteError(err)
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO pr_snapshot_assignees(snapshot_id,pr_id,assignee_id,login) VALUES(?,?,?,?)", snapshot, item.ID, person.ID, person.Login); err != nil {
			return sqliteError(err)
		}
	}
	for _, review := range item.Reviews {
		if _, err = tx.ExecContext(ctx, "INSERT INTO pr_reviews(id,pr_id) VALUES(?,?) ON CONFLICT(id) DO NOTHING", review.ID, item.ID); err != nil {
			return sqliteError(err)
		}
		var owner string
		if err = tx.QueryRowContext(ctx, "SELECT pr_id FROM pr_reviews WHERE id=?", review.ID).Scan(&owner); err != nil {
			return sqliteError(err)
		}
		if owner != item.ID {
			return failure("SOURCE_INCONSISTENT")
		}
		var typ, login any
		if review.Author != nil {
			typ, login = review.Author.Type, review.Author.Login
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO pr_snapshot_reviews(snapshot_id,pr_id,review_id,state,created_at,submitted_at,author_type,author_login) VALUES(?,?,?,?,?,?,?,?)", snapshot, item.ID, review.ID, review.State, review.CreatedAt, review.SubmittedAt, typ, login); err != nil {
			return sqliteError(err)
		}
	}
	for _, request := range item.ReviewRequests {
		if _, err = tx.ExecContext(ctx, "INSERT INTO pr_requests(id,pr_id) VALUES(?,?) ON CONFLICT(id) DO NOTHING", request.ID, item.ID); err != nil {
			return sqliteError(err)
		}
		var owner string
		if err = tx.QueryRowContext(ctx, "SELECT pr_id FROM pr_requests WHERE id=?", request.ID).Scan(&owner); err != nil {
			return sqliteError(err)
		}
		if owner != item.ID {
			return failure("SOURCE_INCONSISTENT")
		}
		var id, typ, name any
		if request.Reviewer != nil {
			id, typ, name = request.Reviewer.ID, request.Reviewer.Type, request.Reviewer.Name
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO pr_snapshot_requests(snapshot_id,pr_id,request_id,reviewer_id,reviewer_type,reviewer_name,requested_at,time_status) VALUES(?,?,?,?,?,?,?,?)", snapshot, item.ID, request.ID, id, typ, name, request.RequestedAt, request.TimeStatus); err != nil {
			return sqliteError(err)
		}
	}
	for _, event := range item.ReviewRequestEvents {
		if _, err = tx.ExecContext(ctx, "INSERT INTO pr_request_events(id,pr_id) VALUES(?,?) ON CONFLICT(id) DO NOTHING", event.ID, item.ID); err != nil {
			return sqliteError(err)
		}
		var owner string
		if err = tx.QueryRowContext(ctx, "SELECT pr_id FROM pr_request_events WHERE id=?", event.ID).Scan(&owner); err != nil {
			return sqliteError(err)
		}
		if owner != item.ID {
			return failure("SOURCE_INCONSISTENT")
		}
		var id, typ, name any
		if event.Reviewer != nil {
			id, typ, name = event.Reviewer.ID, event.Reviewer.Type, event.Reviewer.Name
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO pr_snapshot_request_events(snapshot_id,pr_id,event_id,action,created_at,reviewer_id,reviewer_type,reviewer_name) VALUES(?,?,?,?,?,?,?,?)", snapshot, item.ID, event.ID, event.Action, event.CreatedAt, id, typ, name); err != nil {
			return sqliteError(err)
		}
	}
	return nil
}

// QueryPullRequests reads a retained snapshot locally. Linked issue references
// remain explicitly uncollected until a scope-safe collection path exists.
func QueryPullRequests(ctx context.Context, opts Options, repo, snapshot string, limit int) (PullRequestDataset, error) {
	if limit < 1 || limit > 500 || !issueRepoName.MatchString(repo) || repo == "." || repo == ".." {
		return PullRequestDataset{}, failure("QUERY_INVALID")
	}
	if snapshot != "" {
		if len(snapshot) != 32 {
			return PullRequestDataset{}, failure("QUERY_INVALID")
		}
		for _, c := range snapshot {
			if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
				return PullRequestDataset{}, failure("QUERY_INVALID")
			}
		}
	}
	s, err := openIssueStore(ctx, opts, false)
	if err != nil {
		return PullRequestDataset{}, err
	}
	defer s.close()
	if !s.allowed(issues.Repository{Owner: s.scope.Owner, Name: repo}) {
		return PullRequestDataset{}, failure("WORKSPACE_SCOPE_MISMATCH")
	}
	if err = s.checkScope(ctx, s.db.db); err != nil {
		return PullRequestDataset{}, err
	}
	out := PullRequestDataset{SchemaVersion: 2, Dataset: "pull_requests", Source: IssueSource{Provider: "github", Host: s.scope.Host}, WorkspaceID: s.id, Status: "partial", Items: []pullrequests.PullRequest{}}
	query := `SELECT sn.id,sn.repository_id,sn.owner,sn.repository_name,sn.created_at FROM pr_snapshots sn JOIN pr_observations o ON o.snapshot_id=sn.id WHERE sn.owner=? AND sn.repository_name=?`
	args := []any{s.scope.Owner, strings.ToLower(repo)}
	if snapshot != "" {
		query += " AND sn.id=?"
		args = append(args, snapshot)
	}
	query += " ORDER BY o.sequence DESC LIMIT 1"
	err = s.db.db.QueryRowContext(ctx, query, args...).Scan(&out.SnapshotID, &out.Repository.ID, &out.Repository.Owner, &out.Repository.Name, &out.ObservedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return PullRequestDataset{}, failure("SNAPSHOT_NOT_FOUND")
	}
	if err != nil {
		return PullRequestDataset{}, sqliteError(err)
	}
	rows, err := s.db.db.QueryContext(ctx, "SELECT pr_id,number,data,dismissal_storage FROM pr_snapshot_items WHERE snapshot_id=? ORDER BY number LIMIT ?", out.SnapshotID, limit+1)
	if err != nil {
		return PullRequestDataset{}, sqliteError(err)
	}
	var dismissalRelations []bool
	totalDismissalBytes := 0
	for rows.Next() {
		var id, data, dismissalStorage string
		var number int
		if err = rows.Scan(&id, &number, &data, &dismissalStorage); err != nil {
			rows.Close()
			return PullRequestDataset{}, sqliteError(err)
		}
		item, err := decodePullRequestCore(data, id, number)
		if err != nil {
			rows.Close()
			return PullRequestDataset{}, err
		}
		if dismissalStorage != "inline" && dismissalStorage != "relations" || dismissalStorage == "relations" && len(item.ReviewDismissalEvents) != 0 {
			rows.Close()
			return PullRequestDataset{}, failure("DATABASE_ERROR")
		}
		if dismissalStorage == "relations" {
			var fields map[string]json.RawMessage
			if json.Unmarshal([]byte(data), &fields) != nil || fields["review_dismissal_events"] == nil || fields["review_dismissal_history_status"] == nil {
				rows.Close()
				return PullRequestDataset{}, failure("DATABASE_ERROR")
			}
		}
		for _, event := range item.ReviewDismissalEvents {
			totalDismissalBytes += len(event.ID) + len(event.CreatedAt) + len(event.PreviousReviewState) + len(item.ID)
			if event.ReviewID != nil {
				totalDismissalBytes += len(*event.ReviewID)
			}
			if totalDismissalBytes > 128<<20 {
				rows.Close()
				return PullRequestDataset{}, failure("DATABASE_ERROR")
			}
		}
		dismissalRelations = append(dismissalRelations, dismissalStorage == "relations")
		if item.ReviewRequestHistoryStatus == "" {
			item.ReviewRequestHistoryStatus = "not_collected"
			item.ReviewRequestEvents = []pullrequests.ReviewRequestEvent{}
		}
		out.Items = append(out.Items, item)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return PullRequestDataset{}, sqliteError(err)
	}
	if len(out.Items) > limit {
		out.HasMore = true
		out.Items = out.Items[:limit]
	}
	for index := range out.Items {
		item := &out.Items[index]
		if !dismissalRelations[index] {
			var exists bool
			if e := s.db.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM pr_snapshot_dismissal_events WHERE snapshot_id=? AND pr_id=?)", out.SnapshotID, item.ID).Scan(&exists); e != nil {
				return PullRequestDataset{}, sqliteError(e)
			}
			if exists {
				return PullRequestDataset{}, failure("DATABASE_ERROR")
			}
		}
		if dismissalRelations[index] {
			dismissals, e := s.db.db.QueryContext(ctx, `SELECT
				CASE WHEN typeof(e.event_id)='text' AND length(CAST(e.event_id AS BLOB))<=272 THEN e.event_id END,
				CASE WHEN typeof(e.created_at)='text' AND length(CAST(e.created_at AS BLOB))<=64 THEN e.created_at END,
				CASE WHEN typeof(e.previous_review_state)='text' AND length(CAST(e.previous_review_state AS BLOB))<=32 THEN e.previous_review_state END,
				CASE WHEN typeof(e.review_id)='text' AND length(CAST(e.review_id AS BLOB))<=263 THEN e.review_id END,
				CASE WHEN e.review_id IS NULL OR (typeof(e.review_id)='text' AND length(CAST(e.review_id AS BLOB))<=263) THEN 1 ELSE 0 END,
				CASE WHEN typeof(d.pr_id)='text' AND length(CAST(d.pr_id AS BLOB))<=259 THEN d.pr_id END
				FROM pr_snapshot_dismissal_events e LEFT JOIN pr_dismissal_events d ON d.id=e.event_id
				WHERE e.snapshot_id=? AND e.pr_id=? ORDER BY e.event_id LIMIT 10001`, out.SnapshotID, item.ID)
			if e != nil {
				return PullRequestDataset{}, sqliteError(e)
			}
			for dismissals.Next() {
				var event pullrequests.ReviewDismissalEvent
				var id, created, state, review, owner sql.NullString
				var reviewValid bool
				if e = dismissals.Scan(&id, &created, &state, &review, &reviewValid, &owner); e != nil {
					dismissals.Close()
					return PullRequestDataset{}, sqliteError(e)
				}
				if !id.Valid || !created.Valid || !state.Valid || !reviewValid || !owner.Valid || owner.String != item.ID {
					dismissals.Close()
					return PullRequestDataset{}, failure("DATABASE_ERROR")
				}
				event.ID, event.CreatedAt, event.PreviousReviewState = id.String, created.String, state.String
				if review.Valid {
					event.ReviewID = &review.String
				}
				totalDismissalBytes += len(id.String) + len(created.String) + len(state.String) + len(review.String) + len(owner.String)
				if totalDismissalBytes > 128<<20 || len(item.ReviewDismissalEvents) >= 10000 {
					dismissals.Close()
					return PullRequestDataset{}, failure("DATABASE_ERROR")
				}
				item.ReviewDismissalEvents = append(item.ReviewDismissalEvents, event)
			}
			e = dismissals.Err()
			dismissals.Close()
			if e != nil {
				return PullRequestDataset{}, sqliteError(e)
			}
			if item.ReviewDismissalHistoryStatus == "not_collected" && len(item.ReviewDismissalEvents) != 0 || !validStoredDismissalEvents(*item) {
				return PullRequestDataset{}, failure("DATABASE_ERROR")
			}
		}
		labels, e := s.db.db.QueryContext(ctx, "SELECT label_id,name,color FROM pr_snapshot_labels WHERE snapshot_id=? AND pr_id=? ORDER BY label_id", out.SnapshotID, item.ID)
		if e != nil {
			return PullRequestDataset{}, sqliteError(e)
		}
		for labels.Next() {
			var l issues.Label
			if e = labels.Scan(&l.ID, &l.Name, &l.Color); e != nil {
				labels.Close()
				return PullRequestDataset{}, sqliteError(e)
			}
			item.Labels = append(item.Labels, l)
		}
		e = labels.Err()
		labels.Close()
		if e != nil {
			return PullRequestDataset{}, sqliteError(e)
		}
		people, e := s.db.db.QueryContext(ctx, "SELECT assignee_id,login FROM pr_snapshot_assignees WHERE snapshot_id=? AND pr_id=? ORDER BY assignee_id", out.SnapshotID, item.ID)
		if e != nil {
			return PullRequestDataset{}, sqliteError(e)
		}
		for people.Next() {
			var a issues.Assignee
			if e = people.Scan(&a.ID, &a.Login); e != nil {
				people.Close()
				return PullRequestDataset{}, sqliteError(e)
			}
			item.Assignees = append(item.Assignees, a)
		}
		e = people.Err()
		people.Close()
		if e != nil {
			return PullRequestDataset{}, sqliteError(e)
		}
		reviews, e := s.db.db.QueryContext(ctx, "SELECT review_id,state,created_at,submitted_at,author_type,author_login FROM pr_snapshot_reviews WHERE snapshot_id=? AND pr_id=? ORDER BY review_id", out.SnapshotID, item.ID)
		if e != nil {
			return PullRequestDataset{}, sqliteError(e)
		}
		for reviews.Next() {
			var r pullrequests.Review
			var submitted, typ, login sql.NullString
			if e = reviews.Scan(&r.ID, &r.State, &r.CreatedAt, &submitted, &typ, &login); e != nil {
				reviews.Close()
				return PullRequestDataset{}, sqliteError(e)
			}
			if submitted.Valid {
				r.SubmittedAt = &submitted.String
			}
			if typ.Valid != login.Valid {
				reviews.Close()
				return PullRequestDataset{}, failure("DATABASE_ERROR")
			}
			if typ.Valid {
				r.Author = &pullrequests.Actor{Type: typ.String, Login: login.String}
			}
			item.Reviews = append(item.Reviews, r)
		}
		e = reviews.Err()
		reviews.Close()
		if e != nil {
			return PullRequestDataset{}, sqliteError(e)
		}
		requests, e := s.db.db.QueryContext(ctx, "SELECT request_id,reviewer_id,reviewer_type,reviewer_name,requested_at,time_status FROM pr_snapshot_requests WHERE snapshot_id=? AND pr_id=? ORDER BY request_id", out.SnapshotID, item.ID)
		if e != nil {
			return PullRequestDataset{}, sqliteError(e)
		}
		for requests.Next() {
			var r pullrequests.ReviewRequest
			var id, typ, name, requested sql.NullString
			if e = requests.Scan(&r.ID, &id, &typ, &name, &requested, &r.TimeStatus); e != nil {
				requests.Close()
				return PullRequestDataset{}, sqliteError(e)
			}
			if id.Valid != typ.Valid || id.Valid != name.Valid {
				requests.Close()
				return PullRequestDataset{}, failure("DATABASE_ERROR")
			}
			if id.Valid {
				r.Reviewer = &pullrequests.Reviewer{ID: id.String, Type: typ.String, Name: name.String}
			}
			if requested.Valid {
				r.RequestedAt = &requested.String
			}
			item.ReviewRequests = append(item.ReviewRequests, r)
		}
		e = requests.Err()
		requests.Close()
		if e != nil {
			return PullRequestDataset{}, sqliteError(e)
		}
		events, e := s.db.db.QueryContext(ctx, "SELECT event_id,action,created_at,reviewer_id,reviewer_type,reviewer_name FROM pr_snapshot_request_events WHERE snapshot_id=? AND pr_id=? ORDER BY event_id", out.SnapshotID, item.ID)
		if e != nil {
			return PullRequestDataset{}, sqliteError(e)
		}
		for events.Next() {
			var event pullrequests.ReviewRequestEvent
			var id, typ, name sql.NullString
			if e = events.Scan(&event.ID, &event.Action, &event.CreatedAt, &id, &typ, &name); e != nil {
				events.Close()
				return PullRequestDataset{}, sqliteError(e)
			}
			if id.Valid != typ.Valid || id.Valid != name.Valid {
				events.Close()
				return PullRequestDataset{}, failure("DATABASE_ERROR")
			}
			if id.Valid {
				event.Reviewer = &pullrequests.Reviewer{ID: id.String, Type: typ.String, Name: name.String}
			}
			item.ReviewRequestEvents = append(item.ReviewRequestEvents, event)
		}
		e = events.Err()
		events.Close()
		if e != nil {
			return PullRequestDataset{}, sqliteError(e)
		}

	}
	out.Returned = len(out.Items)
	return out, nil
}
