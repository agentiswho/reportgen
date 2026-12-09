//go:build linux

package workspace

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path"
	"strings"
	"time"

	"github.com/agentiswho/reportgen/internal/issues"
)

type issueStore struct {
	root, workspace, store *os.Root
	db                     *database
	scope                  sourceScope
	id                     string
	timeout                time.Duration
	bodyAllowed            bool
	typeFallback           map[string]string
	observed               *string
}

func (s *issueStore) close() {
	if s.db != nil {
		s.db.Close()
	}
	if s.store != nil {
		s.store.Close()
	}
	if s.workspace != nil {
		s.workspace.Close()
	}
	if s.root != nil {
		s.root.Close()
	}
}
func openIssueStore(ctx context.Context, opts Options, write bool) (*issueStore, error) {
	return openIssueStoreMode(ctx, opts, write, true)
}
func openIssueStoreMode(ctx context.Context, opts Options, write, allowRecovery bool) (_ *issueStore, err error) {
	return openIssueStoreJournalMode(ctx, opts, write, allowRecovery, false)
}

// Sync may inspect a journal through SQLite's read-only VFS before opening a
// writer. A hot journal still fails closed; only SQLite decides its state.
func openSyncIssueStore(ctx context.Context, opts Options) (*issueStore, error) {
	return openIssueStoreJournalMode(ctx, opts, false, false, true)
}

func openIssueStoreJournalMode(ctx context.Context, opts Options, write, allowRecovery, inspectJournal bool) (_ *issueStore, err error) {
	s := &issueStore{}
	defer func() {
		if err != nil {
			s.close()
		}
	}()
	var abs string
	s.root, abs, err = openRoot(opts.Path, false)
	if err != nil {
		return nil, err
	}
	data, exists, e := readConfig(s.root)
	if e != nil {
		return nil, e
	}
	if !exists {
		return nil, failure("WORKSPACE_NOT_FOUND")
	}
	config, e := loadConfig(abs, data)
	if e != nil {
		return nil, e
	}
	s.scope, s.timeout, e = makeScope(config.Config)
	if e != nil {
		return nil, e
	}
	if !matchesFlags(s.scope, opts) {
		return nil, failure("WORKSPACE_CONFIG_CONFLICT")
	}
	collection, _ := config.Config["collection"].(map[string]any)
	s.bodyAllowed, _ = collection["include_issue_bodies"].(bool)
	s.typeFallback = map[string]string{}
	mapping, _ := config.Config["mapping"].(map[string]any)
	fallback, _ := mapping["issue_type_fallback"].(map[string]any)
	for key, value := range fallback {
		s.typeFallback[key], _ = value.(string)
	}
	s.observed, e = principalID(s.scope.Host, opts.Principal)
	if e != nil {
		return nil, e
	}
	if write && s.observed == nil {
		return nil, failure("WORKSPACE_PRINCIPAL_UNBOUND")
	}
	s.workspace, e = childRoot(s.root, ".reportgen")
	if e != nil {
		return nil, e
	}
	metadata, e := readManifest(s.workspace, s.scope)
	if e != nil {
		return nil, e
	}
	s.id = metadata.WorkspaceID
	if opts.ExpectedWorkspaceID != "" && opts.ExpectedWorkspaceID != s.id {
		return nil, failure("WORKSPACE_ID_MISMATCH")
	}
	s.store, e = childRoot(s.workspace, "store")
	if e != nil {
		return nil, e
	}
	if opts.expectedStore != nil {
		identity, statErr := s.store.Stat(".")
		if statErr != nil || !os.SameFile(identity, opts.expectedStore) {
			return nil, failure("WORKSPACE_STORE_MISMATCH")
		}
	}
	if allowRecovery {
		if e = recoverDatabase(ctx, s.store, s.timeout); e != nil {
			return nil, e
		}
	} else if _, e = s.store.Lstat(databaseName + "-journal"); e == nil && !inspectJournal {
		return nil, failure("DATABASE_RECOVERY_REQUIRED")
	} else if e != nil && !errors.Is(e, os.ErrNotExist) {
		return nil, failure("DATABASE_ERROR")
	}
	s.db, e = openBoundDatabase(ctx, s.store, !write, s.timeout, opts.expectedDatabase)
	if e != nil {
		return nil, e
	}
	var app, version int
	if e = s.db.db.QueryRowContext(ctx, "PRAGMA application_id").Scan(&app); e != nil || app != applicationID {
		if e != nil {
			return nil, sqliteError(e)
		}
		return nil, failure("DATABASE_ERROR")
	}
	if e = s.db.db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); e != nil {
		return nil, failure("DATABASE_ERROR")
	}
	if version < schemaVersion {
		return nil, failure("MIGRATION_REQUIRED")
	}
	if version > schemaVersion {
		return nil, failure("MIGRATION_UNSUPPORTED")
	}
	return s, nil
}
func (s *issueStore) allowed(repo issues.Repository) bool {
	if !strings.EqualFold(repo.Owner, s.scope.Owner) || !issueRepoName.MatchString(repo.Name) || repo.Name == "." || repo.Name == ".." {
		return false
	}
	name := strings.ToLower(repo.Name)
	included := false
	for _, p := range s.scope.Include {
		if ok, _ := path.Match(p, name); ok {
			included = true
		}
	}
	for _, p := range s.scope.Exclude {
		if ok, _ := path.Match(p, name); ok {
			return false
		}
	}
	return included
}
func (s *issueStore) checkScope(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}) error {
	expected, err := json.Marshal(s.scope)
	if err != nil {
		return failure("WORKSPACE_SCOPE_MISMATCH")
	}
	var id, scope sql.NullString
	var principal sql.NullString
	var invalidPrincipal int
	if err := q.QueryRowContext(ctx, `SELECT CASE WHEN typeof(w.id)='text' AND length(CAST(w.id AS BLOB))=32 THEN w.id END,
 CASE WHEN typeof(s.scope_json)='text' AND length(CAST(s.scope_json AS BLOB))=? THEN s.scope_json END,
 CASE WHEN typeof(s.principal_id)='text' AND length(CAST(s.principal_id AS BLOB))<=19 THEN s.principal_id END,
 CASE WHEN s.principal_id IS NOT NULL AND (typeof(s.principal_id)!='text' OR length(CAST(s.principal_id AS BLOB))>19) THEN 1 ELSE 0 END
 FROM workspace w JOIN source_scope s ON s.workspace_id=w.id`, len(expected)).Scan(&id, &scope, &principal, &invalidPrincipal); err != nil {
		return failure("DATABASE_ERROR")
	}
	if !id.Valid || invalidPrincipal != 0 {
		return failure("DATABASE_ERROR")
	}
	if id.String != s.id {
		return failure("WORKSPACE_ID_MISMATCH")
	}
	if !scope.Valid || scope.String != string(expected) {
		return failure("WORKSPACE_SCOPE_MISMATCH")
	}
	if s.observed != nil && principal.Valid && principal.String != *s.observed {
		return failure("WORKSPACE_PRINCIPAL_MISMATCH")
	}
	return nil
}

type preparedIssueSnapshot struct {
	canonical issues.Snapshot
	encoded   []byte
}

func prepareIssueSnapshot(source issues.Snapshot) (preparedIssueSnapshot, error) {
	canonical, encoded, err := canonicalIssues(source)
	if err != nil {
		return preparedIssueSnapshot{}, err
	}
	return preparedIssueSnapshot{canonical: canonical, encoded: encoded}, nil
}

// SaveIssues atomically binds the principal and stores a complete observation.
func SaveIssues(ctx context.Context, opts Options, source issues.Snapshot, observedAt time.Time) (CollectionInfo, error) {
	prepared, err := prepareIssueSnapshot(source)
	if err != nil {
		return CollectionInfo{}, err
	}
	if observedAt.IsZero() {
		return CollectionInfo{}, failure("SOURCE_INVALID")
	}
	s, err := openIssueStore(ctx, opts, true)
	if err != nil {
		return CollectionInfo{}, err
	}
	defer s.close()
	tx, err := s.db.db.BeginTx(ctx, nil)
	if err != nil {
		return CollectionInfo{}, sqliteError(err)
	}
	defer tx.Rollback()
	result, err := s.saveIssueSnapshotTx(ctx, tx, prepared, observedAt)
	if err != nil {
		return CollectionInfo{}, err
	}
	if err = tx.Commit(); err != nil {
		return CollectionInfo{}, sqliteError(err)
	}
	return result, nil
}

// saveIssueSnapshotTx accepts only canonical validated data and participates in
// its caller's transaction. It performs scope and collection-policy checks so
// a future sync commit cannot bypass them.
func (s *issueStore) saveIssueSnapshotTx(ctx context.Context, tx *sql.Tx, prepared preparedIssueSnapshot, observedAt time.Time) (CollectionInfo, error) {
	canonical, encoded, err := canonicalIssues(prepared.canonical)
	if err != nil {
		return CollectionInfo{}, err
	}
	if !bytes.Equal(encoded, prepared.encoded) {
		return CollectionInfo{}, failure("SOURCE_INVALID")
	}
	if observedAt.IsZero() {
		return CollectionInfo{}, failure("SOURCE_INVALID")
	}
	if !s.allowed(canonical.Repository) {
		return CollectionInfo{}, failure("WORKSPACE_SCOPE_MISMATCH")
	}
	for _, item := range canonical.Issues {
		expected := item
		if err := issues.ApplyTypeFallback(&expected, s.typeFallback); err != nil {
			return CollectionInfo{}, failure("COLLECTION_POLICY_MISMATCH")
		}
		if (expected.MappedType == nil) != (item.MappedType == nil) || expected.MappedType != nil && *expected.MappedType != *item.MappedType {
			return CollectionInfo{}, failure("COLLECTION_POLICY_MISMATCH")
		}
	}
	if !s.bodyAllowed {
		for _, item := range canonical.Issues {
			if item.Body != nil {
				return CollectionInfo{}, failure("COLLECTION_POLICY_MISMATCH")
			}
		}
	}
	if err = s.checkScope(ctx, tx); err != nil {
		return CollectionInfo{}, err
	}
	if _, err = tx.ExecContext(ctx, "UPDATE source_scope SET principal_id=? WHERE workspace_id=? AND principal_id IS NULL", *s.observed, s.id); err != nil {
		return CollectionInfo{}, sqliteError(err)
	}
	repo := canonical.Repository
	if _, err = tx.ExecContext(ctx, "INSERT INTO issue_repositories(id,owner,name) VALUES(?,?,?) ON CONFLICT(id) DO NOTHING", repo.ID, repo.Owner, repo.Name); err != nil {
		return CollectionInfo{}, sqliteError(err)
	}
	var oldOwner, oldName string
	if err = tx.QueryRowContext(ctx, "SELECT owner,name FROM issue_repositories WHERE id=?", repo.ID).Scan(&oldOwner, &oldName); err != nil {
		return CollectionInfo{}, sqliteError(err)
	}
	if !strings.EqualFold(oldOwner, repo.Owner) {
		return CollectionInfo{}, failure("SOURCE_SCOPE_MISMATCH")
	}
	// The source request already verified this stable ID under the explicitly
	// selected name. Preserve historical snapshot names while updating the
	// current identity, without requiring a discovery run.
	if !strings.EqualFold(oldName, repo.Name) {
		if _, err = tx.ExecContext(ctx, "UPDATE issue_repositories SET name=? WHERE id=?", repo.Name, repo.ID); err != nil {
			return CollectionInfo{}, sqliteError(err)
		}
	}
	digest := sha256.Sum256(encoded)
	var snapshot string
	err = tx.QueryRowContext(ctx, "SELECT id FROM issue_snapshots WHERE repository_id=? AND content_digest=?", repo.ID, digest[:]).Scan(&snapshot)
	reused := err == nil
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return CollectionInfo{}, sqliteError(err)
	}
	stamp := observedAt.UTC().Format(time.RFC3339Nano)
	if !reused {
		snapshot, err = randomID()
		if err != nil {
			return CollectionInfo{}, err
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO issue_snapshots(id,repository_id,owner,repository_name,type_capability,content_digest,created_at) VALUES(?,?,?,?,?,?,?)", snapshot, repo.ID, repo.Owner, repo.Name, canonical.TypeCapability, digest[:], stamp); err != nil {
			return CollectionInfo{}, sqliteError(err)
		}
		for _, item := range canonical.Issues {
			if err = saveIssue(ctx, tx, snapshot, repo.ID, item); err != nil {
				return CollectionInfo{}, err
			}
		}
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO issue_observations(snapshot_id,observed_at) VALUES(?,?)", snapshot, stamp); err != nil {
		return CollectionInfo{}, sqliteError(err)
	}
	return CollectionInfo{SnapshotID: snapshot, Reused: reused}, nil
}

func saveIssue(ctx context.Context, tx *sql.Tx, snapshot, repo string, item issues.Issue) error {
	if _, err := tx.ExecContext(ctx, "INSERT INTO issue_entities(id,repository_id,number) VALUES(?,?,?) ON CONFLICT(id) DO NOTHING", item.ID, repo, item.Number); err != nil {
		return sqliteError(err)
	}
	var existingRepo string
	var number int
	if err := tx.QueryRowContext(ctx, "SELECT repository_id,number FROM issue_entities WHERE id=?", item.ID).Scan(&existingRepo, &number); err != nil {
		return sqliteError(err)
	}
	if existingRepo != repo || number != item.Number {
		return failure("SOURCE_INCONSISTENT")
	}
	var typeID, typeName, milestoneID, milestoneNumber, milestoneTitle, milestoneOpen, milestoneClosed any
	if item.Type != nil {
		typeID = item.Type.ID
		typeName = item.Type.Name
		if _, err := tx.ExecContext(ctx, "INSERT INTO issue_types(id) VALUES(?) ON CONFLICT DO NOTHING", typeID); err != nil {
			return sqliteError(err)
		}
	}
	if item.Milestone != nil {
		m := item.Milestone
		milestoneID = m.ID
		milestoneNumber = m.Number
		milestoneTitle = m.Title
		milestoneOpen = m.OpenIssues
		milestoneClosed = m.ClosedIssues
		if _, err := tx.ExecContext(ctx, "INSERT INTO issue_milestones(id) VALUES(?) ON CONFLICT DO NOTHING", milestoneID); err != nil {
			return sqliteError(err)
		}
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO issue_snapshot_items(snapshot_id,issue_id,number,title,state,state_reason,type_id,type_name,type_status,mapped_type,created_at,updated_at,closed_at,milestone_id,milestone_number,milestone_title,milestone_open,milestone_closed,body) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, snapshot, item.ID, item.Number, item.Title, item.State, item.StateReason, typeID, typeName, item.TypeStatus, item.MappedType, item.CreatedAt, item.UpdatedAt, item.ClosedAt, milestoneID, milestoneNumber, milestoneTitle, milestoneOpen, milestoneClosed, item.Body)
	if err != nil {
		return sqliteError(err)
	}
	for _, l := range item.Labels {
		if _, err = tx.ExecContext(ctx, "INSERT INTO issue_labels(id) VALUES(?) ON CONFLICT DO NOTHING", l.ID); err != nil {
			return sqliteError(err)
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO issue_snapshot_labels(snapshot_id,issue_id,label_id,name,color) VALUES(?,?,?,?,?)", snapshot, item.ID, l.ID, l.Name, l.Color); err != nil {
			return sqliteError(err)
		}
	}
	for _, a := range item.Assignees {
		if _, err = tx.ExecContext(ctx, "INSERT INTO issue_assignees(id) VALUES(?) ON CONFLICT DO NOTHING", a.ID); err != nil {
			return sqliteError(err)
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO issue_snapshot_assignees(snapshot_id,issue_id,assignee_id,login) VALUES(?,?,?,?)", snapshot, item.ID, a.ID, a.Login); err != nil {
			return sqliteError(err)
		}
	}
	return nil
}

// QueryIssues reads an immutable snapshot locally and never returns bodies.
func QueryIssues(ctx context.Context, opts Options, repo, snapshot string, limit int) (IssueDataset, error) {
	if limit < 1 || limit > 500 || !issueRepoName.MatchString(repo) || repo == "." || repo == ".." {
		return IssueDataset{}, failure("QUERY_INVALID")
	}
	if snapshot != "" {
		if len(snapshot) != 32 {
			return IssueDataset{}, failure("QUERY_INVALID")
		}
		for _, c := range snapshot {
			if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
				return IssueDataset{}, failure("QUERY_INVALID")
			}
		}
	}
	s, err := openIssueStore(ctx, opts, false)
	if err != nil {
		return IssueDataset{}, err
	}
	defer s.close()
	if !s.allowed(issues.Repository{Owner: s.scope.Owner, Name: repo}) {
		return IssueDataset{}, failure("WORKSPACE_SCOPE_MISMATCH")
	}
	if err = s.checkScope(ctx, s.db.db); err != nil {
		return IssueDataset{}, err
	}
	// Neither existing full collectors nor incremental sync can prove an atomic
	// repository view. Keep all retained observations fail-closed as partial.
	out := IssueDataset{SchemaVersion: 1, Dataset: "issues", Source: IssueSource{Provider: "github", Host: s.scope.Host}, WorkspaceID: s.id, Status: "partial", Items: []issues.Issue{}}
	query := `SELECT sn.id,sn.repository_id,sn.owner,sn.repository_name,sn.type_capability,sn.created_at FROM issue_snapshots sn JOIN issue_observations o ON o.snapshot_id=sn.id WHERE sn.owner=? AND sn.repository_name=?`
	args := []any{s.scope.Owner, strings.ToLower(repo)}
	if snapshot != "" {
		query += " AND sn.id=?"
		args = append(args, snapshot)
	}
	query += " ORDER BY o.sequence DESC LIMIT 1"
	err = s.db.db.QueryRowContext(ctx, query, args...).Scan(&out.SnapshotID, &out.Repository.ID, &out.Repository.Owner, &out.Repository.Name, &out.TypeCapability, &out.ObservedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return IssueDataset{}, failure("SNAPSHOT_NOT_FOUND")
	}
	if err != nil {
		return IssueDataset{}, sqliteError(err)
	}
	rows, err := s.db.db.QueryContext(ctx, `SELECT issue_id,number,title,state,state_reason,type_id,type_name,type_status,mapped_type,created_at,updated_at,closed_at,milestone_id,milestone_number,milestone_title,milestone_open,milestone_closed FROM issue_snapshot_items WHERE snapshot_id=? ORDER BY number LIMIT ?`, out.SnapshotID, limit+1)
	if err != nil {
		return IssueDataset{}, sqliteError(err)
	}
	for rows.Next() {
		var i issues.Issue
		var reason, tid, tname, mapped, closed, mid, mtitle sql.NullString
		var mnumber, mopen, mclosed sql.NullInt64
		if err = rows.Scan(&i.ID, &i.Number, &i.Title, &i.State, &reason, &tid, &tname, &i.TypeStatus, &mapped, &i.CreatedAt, &i.UpdatedAt, &closed, &mid, &mnumber, &mtitle, &mopen, &mclosed); err != nil {
			rows.Close()
			return IssueDataset{}, sqliteError(err)
		}
		if mapped.Valid {
			i.MappedType = &mapped.String
		}
		if reason.Valid {
			i.StateReason = &reason.String
		}
		if closed.Valid {
			i.ClosedAt = &closed.String
		}
		if tid.Valid {
			i.Type = &issues.IssueType{ID: tid.String, Name: tname.String}
		}
		if mid.Valid {
			i.Milestone = &issues.Milestone{ID: mid.String, Number: int(mnumber.Int64), Title: mtitle.String}
			if mopen.Valid {
				x := int(mopen.Int64)
				i.Milestone.OpenIssues = &x
			}
			if mclosed.Valid {
				x := int(mclosed.Int64)
				i.Milestone.ClosedIssues = &x
			}
		}
		i.Labels = []issues.Label{}
		i.Assignees = []issues.Assignee{}
		out.Items = append(out.Items, i)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return IssueDataset{}, sqliteError(err)
	}
	if len(out.Items) > limit {
		out.HasMore = true
		out.Items = out.Items[:limit]
	}
	// Queries are made after closing the base cursor because the confined store has one connection.
	for index := range out.Items {
		i := &out.Items[index]
		labels, e := s.db.db.QueryContext(ctx, "SELECT label_id,name,color FROM issue_snapshot_labels WHERE snapshot_id=? AND issue_id=? ORDER BY label_id", out.SnapshotID, i.ID)
		if e != nil {
			return IssueDataset{}, sqliteError(e)
		}
		for labels.Next() {
			var l issues.Label
			if e = labels.Scan(&l.ID, &l.Name, &l.Color); e != nil {
				labels.Close()
				return IssueDataset{}, sqliteError(e)
			}
			i.Labels = append(i.Labels, l)
		}
		e = labels.Err()
		labels.Close()
		if e != nil {
			return IssueDataset{}, sqliteError(e)
		}
		people, e := s.db.db.QueryContext(ctx, "SELECT assignee_id,login FROM issue_snapshot_assignees WHERE snapshot_id=? AND issue_id=? ORDER BY assignee_id", out.SnapshotID, i.ID)
		if e != nil {
			return IssueDataset{}, sqliteError(e)
		}
		for people.Next() {
			var a issues.Assignee
			if e = people.Scan(&a.ID, &a.Login); e != nil {
				people.Close()
				return IssueDataset{}, sqliteError(e)
			}
			i.Assignees = append(i.Assignees, a)
		}
		e = people.Err()
		people.Close()
		if e != nil {
			return IssueDataset{}, sqliteError(e)
		}
	}
	out.Returned = len(out.Items)
	return out, nil
}

// IssueCollectionSettings validates the workspace and repository before any source request.
func IssueCollectionSettings(ctx context.Context, opts Options, repo string) (IssueSettings, error) {
	s, err := openIssueStore(ctx, opts, false)
	if err != nil {
		return IssueSettings{}, err
	}
	defer s.close()
	if !s.allowed(issues.Repository{Owner: s.scope.Owner, Name: repo}) {
		return IssueSettings{}, failure("WORKSPACE_SCOPE_MISMATCH")
	}
	if err = s.checkScope(ctx, s.db.db); err != nil {
		return IssueSettings{}, err
	}
	return IssueSettings{WorkspaceID: s.id, Host: s.scope.Host, Owner: s.scope.Owner, OwnerType: s.scope.OwnerType, Include: append([]string(nil), s.scope.Include...), Exclude: append([]string(nil), s.scope.Exclude...), IncludeBodies: s.bodyAllowed, TypeFallback: s.typeFallback}, nil
}
