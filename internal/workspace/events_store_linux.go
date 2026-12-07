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
	canonical, err := events.Normalize(source, scope)
	if err != nil {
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
		var subjectKey any
		if event.SubjectStatus == "available" && event.Subject != nil {
			subjectKey = event.Subject.Type + ":" + event.Subject.ID
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO timeline_event_entities(id,repository_id,issue_id,event_type,occurred_at,subject_key) VALUES(?,?,?,?,?,?) ON CONFLICT(id) DO NOTHING`, event.ID, scope.RepositoryID, scope.IssueID, event.Type, event.OccurredAt, subjectKey); err != nil {
			return TimelineCollectionInfo{}, sqliteError(err)
		}
		var oldRepo, oldIssue, oldType, oldTime string
		var oldSubject sql.NullString
		if err = tx.QueryRowContext(ctx, `SELECT repository_id,issue_id,event_type,occurred_at,subject_key FROM timeline_event_entities WHERE id=?`, event.ID).Scan(&oldRepo, &oldIssue, &oldType, &oldTime, &oldSubject); err != nil {
			return TimelineCollectionInfo{}, sqliteError(err)
		}
		if oldRepo != scope.RepositoryID || oldIssue != scope.IssueID || oldType != event.Type || oldTime != event.OccurredAt || oldSubject.Valid && subjectKey != nil && oldSubject.String != subjectKey.(string) {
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
