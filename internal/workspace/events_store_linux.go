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

	"github.com/agentiswho/reportgen/internal/events"
	"github.com/agentiswho/reportgen/internal/issues"
)

// SaveTimeline stores one observation atomically. It accepts caller-supplied
// evidence and cannot authenticate the collector or prove that events came
// from GitHub. Only a trusted in-process adapter may call it after binding the
// same verified principal and scope to collection and persistence. It must not
// be exposed to untrusted callers or an external/MCP adapter. Disclosure policy
// enforcement must be integrated before enabling that adapter.
func SaveTimeline(ctx context.Context, opts Options, scope events.Scope, source events.Snapshot, observedAt time.Time) (TimelineCollectionInfo, error) {
	canonical, err := events.NormalizeContext(ctx, source, scope)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return TimelineCollectionInfo{}, err
		}
		return TimelineCollectionInfo{}, failure("SOURCE_INVALID")
	}
	observed := observedAt.UTC()
	if observedAt.IsZero() || observed.Year() < 1 || observed.Year() > 9999 {
		return TimelineCollectionInfo{}, failure("SOURCE_INVALID")
	}
	s, err := openIssueStore(ctx, opts, true)
	if err != nil {
		return TimelineCollectionInfo{}, err
	}
	defer s.close()
	if !strings.EqualFold(scope.Host, s.scope.Host) || !strings.EqualFold(scope.Owner, s.scope.Owner) || !s.allowed(issues.Repository{Owner: scope.Owner, Name: scope.Repository}) {
		return TimelineCollectionInfo{}, failure("WORKSPACE_SCOPE_MISMATCH")
	}
	tx, err := s.db.db.BeginTx(ctx, nil)
	if err != nil {
		return TimelineCollectionInfo{}, sqliteError(err)
	}
	defer tx.Rollback()
	if err = s.checkScope(ctx, tx); err != nil {
		return TimelineCollectionInfo{}, err
	}
	var principal sql.NullString
	if err = tx.QueryRowContext(ctx, `SELECT principal_id FROM source_scope WHERE workspace_id=?`, s.id).Scan(&principal); err != nil {
		return TimelineCollectionInfo{}, sqliteError(err)
	}
	if !principal.Valid {
		return TimelineCollectionInfo{}, failure("WORKSPACE_PRINCIPAL_UNBOUND")
	}
	if principal.String != *s.observed {
		return TimelineCollectionInfo{}, failure("WORKSPACE_PRINCIPAL_MISMATCH")
	}
	selectedRepo, err := uniqueTimelineRepository(ctx, tx, scope.Owner, scope.Repository)
	if err != nil {
		return TimelineCollectionInfo{}, err
	}
	if selectedRepo != scope.RepositoryID {
		return TimelineCollectionInfo{}, failure("WORKSPACE_SCOPE_MISMATCH")
	}
	var owner, name, repoID string
	var number int
	err = tx.QueryRowContext(ctx, `SELECT r.owner,r.name,i.repository_id,i.number FROM issue_entities i JOIN issue_repositories r ON r.id=i.repository_id WHERE i.id=?`, scope.IssueID).Scan(&owner, &name, &repoID, &number)
	if errors.Is(err, sql.ErrNoRows) {
		return TimelineCollectionInfo{}, failure("SOURCE_NOT_RETAINED")
	}
	if err != nil {
		return TimelineCollectionInfo{}, sqliteError(err)
	}
	if repoID != scope.RepositoryID || number != scope.IssueNumber || !strings.EqualFold(owner, scope.Owner) || !strings.EqualFold(name, scope.Repository) {
		return TimelineCollectionInfo{}, failure("WORKSPACE_SCOPE_MISMATCH")
	}
	run, err := randomID()
	if err != nil {
		return TimelineCollectionInfo{}, err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO timeline_event_runs(id,repository_id,issue_id,observed_at,coverage,since) VALUES(?,?,?,?,?,?)`, run, scope.RepositoryID, scope.IssueID, observed.Format(time.RFC3339Nano), canonical.Coverage, canonical.Since); err != nil {
		return TimelineCollectionInfo{}, sqliteError(err)
	}
	for _, event := range canonical.Events {
		var occurrence any
		if event.OccurredAt != "" {
			occurrence = event.OccurredAt
		}
		if event.ObservedAt != "" {
			when, parseErr := time.Parse(time.RFC3339Nano, event.ObservedAt)
			if parseErr != nil || when.After(observed) {
				return TimelineCollectionInfo{}, failure("SOURCE_INVALID")
			}
		}
		var subjectKey any
		if event.SubjectStatus == "available" && event.Subject != nil {
			subjectKey = event.Subject.Type + ":" + event.Subject.ID
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO timeline_event_entities(id,repository_id,issue_id,event_type,occurred_at,subject_key) VALUES(?,?,?,?,?,?) ON CONFLICT(id) DO NOTHING`, event.ID, scope.RepositoryID, scope.IssueID, event.Type, occurrence, subjectKey); err != nil {
			return TimelineCollectionInfo{}, sqliteError(err)
		}
		var oldRepo, oldIssue, oldType string
		var oldTime, oldSubject sql.NullString
		if err = tx.QueryRowContext(ctx, `SELECT repository_id,issue_id,event_type,occurred_at,subject_key FROM timeline_event_entities WHERE id=?`, event.ID).Scan(&oldRepo, &oldIssue, &oldType, &oldTime, &oldSubject); err != nil {
			return TimelineCollectionInfo{}, sqliteError(err)
		}
		if oldRepo != scope.RepositoryID || oldIssue != scope.IssueID || oldType != event.Type || oldTime.Valid != (occurrence != nil) || oldTime.Valid && oldTime.String != event.OccurredAt || oldSubject.Valid && subjectKey != nil && oldSubject.String != subjectKey.(string) {
			return TimelineCollectionInfo{}, failure("SOURCE_INCONSISTENT")
		}
		if !oldSubject.Valid && subjectKey != nil {
			if _, err = tx.ExecContext(ctx, `UPDATE timeline_event_entities SET subject_key=? WHERE id=? AND subject_key IS NULL`, subjectKey, event.ID); err != nil {
				return TimelineCollectionInfo{}, sqliteError(err)
			}
		}
		encoded, e := json.Marshal(event)
		if e != nil {
			return TimelineCollectionInfo{}, failure("SOURCE_INVALID")
		}
		digest := sha256.Sum256(encoded)
		var version string
		e = tx.QueryRowContext(ctx, `SELECT id FROM timeline_event_versions WHERE event_id=? AND content_digest=?`, event.ID, digest[:]).Scan(&version)
		if errors.Is(e, sql.ErrNoRows) {
			version, e = randomID()
			if e != nil {
				return TimelineCollectionInfo{}, e
			}
			if _, e = tx.ExecContext(ctx, `INSERT INTO timeline_event_versions(id,event_id,content_digest,content_json) VALUES(?,?,?,?)`, version, event.ID, digest[:], encoded); e != nil {
				return TimelineCollectionInfo{}, sqliteError(e)
			}
		} else if e != nil {
			return TimelineCollectionInfo{}, sqliteError(e)
		}
		if _, e = tx.ExecContext(ctx, `INSERT INTO timeline_event_run_items(run_id,event_id,version_id) VALUES(?,?,?)`, run, event.ID, version); e != nil {
			return TimelineCollectionInfo{}, sqliteError(e)
		}
	}
	if err = tx.Commit(); err != nil {
		return TimelineCollectionInfo{}, sqliteError(err)
	}
	return TimelineCollectionInfo{RunID: run, Count: len(canonical.Events), Coverage: canonical.Coverage}, nil
}

// TimelineCollectionSettings resolves one retained Issue before any source
// request. The caller must recheck after authenticating the source principal.
func TimelineCollectionSettings(ctx context.Context, opts Options, repo string, number int) (TimelineSettings, error) {
	if number < 1 || int64(number) > 2147483647 {
		return TimelineSettings{}, failure("SOURCE_INVALID")
	}
	s, err := openIssueStoreMode(ctx, opts, false, false)
	if err != nil {
		return TimelineSettings{}, err
	}
	defer s.close()
	if !s.allowed(issues.Repository{Owner: s.scope.Owner, Name: repo}) {
		return TimelineSettings{}, failure("WORKSPACE_SCOPE_MISMATCH")
	}
	tx, err := s.db.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return TimelineSettings{}, sqliteError(err)
	}
	defer tx.Rollback()
	if err = s.checkScope(ctx, tx); err != nil {
		return TimelineSettings{}, err
	}
	var principal sql.NullString
	if err = tx.QueryRowContext(ctx, `SELECT principal_id FROM source_scope WHERE workspace_id=?`, s.id).Scan(&principal); err != nil {
		return TimelineSettings{}, sqliteError(err)
	}
	if !principal.Valid || !validIssueID(principal.String) {
		return TimelineSettings{}, failure("WORKSPACE_PRINCIPAL_UNBOUND")
	}
	repoID, err := uniqueTimelineRepository(ctx, tx, s.scope.Owner, repo)
	if err != nil {
		return TimelineSettings{}, err
	}
	var issueID string
	err = tx.QueryRowContext(ctx, `SELECT id FROM issue_entities WHERE repository_id=? AND number=?`, repoID, number).Scan(&issueID)
	if errors.Is(err, sql.ErrNoRows) {
		return TimelineSettings{}, failure("SOURCE_NOT_RETAINED")
	}
	if err != nil {
		return TimelineSettings{}, sqliteError(err)
	}
	if !validIssueID(issueID) {
		return TimelineSettings{}, failure("DATABASE_ERROR")
	}

	if err = tx.Commit(); err != nil {
		return TimelineSettings{}, sqliteError(err)
	}
	return TimelineSettings{WorkspaceID: s.id, Scope: events.Scope{Host: s.scope.Host, Owner: s.scope.Owner, Repository: strings.ToLower(repo), RepositoryID: repoID, IssueID: issueID, IssueNumber: number}}, nil
}

// uniqueTimelineRepository checks name ambiguity in the same transaction used
// for selection or persistence, independently of any Issue number.
func uniqueTimelineRepository(ctx context.Context, tx *sql.Tx, owner, repo string) (string, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id FROM issue_repositories WHERE owner=? COLLATE NOCASE AND name=? COLLATE NOCASE LIMIT 2`, owner, repo)
	if err != nil {
		return "", sqliteError(err)
	}
	defer rows.Close()
	if !rows.Next() {
		if err = rows.Err(); err != nil {
			return "", sqliteError(err)
		}
		return "", failure("SOURCE_NOT_RETAINED")
	}
	var id string
	if err = rows.Scan(&id); err != nil {
		return "", sqliteError(err)
	}
	if rows.Next() {
		return "", failure("SOURCE_INCONSISTENT")
	}
	if err = rows.Err(); err != nil {
		return "", sqliteError(err)
	}
	if !validIssueID(id) {
		return "", failure("DATABASE_ERROR")
	}
	return id, nil
}
