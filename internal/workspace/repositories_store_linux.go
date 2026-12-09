//go:build linux

package workspace

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/agentiswho/reportgen/internal/repositories"
)

// RepositoryCollectionSettings reads scope and bound owner identity. When
// dryRun is true, recovery and all database writes are forbidden.
func RepositoryCollectionSettings(ctx context.Context, opts Options, dryRun bool) (RepositorySettings, error) {
	s, err := openPolicyIssueStore(ctx, opts, false, !dryRun, true)
	if err != nil {
		return RepositorySettings{}, err
	}
	defer s.close()
	if s.disclosureConfigured && dryRun {
		return RepositorySettings{}, failure("DISCLOSURE_ENFORCEMENT_UNAVAILABLE")
	}
	if err = s.authorizeLocalCollection(false); err != nil {
		return RepositorySettings{}, err
	}
	if err = s.checkScope(ctx, s.db.db); err != nil {
		return RepositorySettings{}, err
	}
	var owner string
	err = s.db.db.QueryRowContext(ctx, "SELECT owner_id FROM repository_owners WHERE workspace_id=?", s.id).Scan(&owner)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return RepositorySettings{}, sqliteError(err)
	}
	return RepositorySettings{WorkspaceID: s.id, Host: s.scope.Host, Owner: s.scope.Owner, OwnerType: s.scope.OwnerType, OwnerID: owner, Include: append([]string(nil), s.scope.Include...), Exclude: append([]string(nil), s.scope.Exclude...)}, nil
}

// SaveRepositories atomically records one complete discovery and its source
// identity. Existing issue snapshots retain their historical repository names.
func SaveRepositories(ctx context.Context, opts Options, source repositories.Snapshot, observedAt time.Time) (RepositoryCollectionInfo, error) {
	if observedAt.IsZero() {
		return RepositoryCollectionInfo{}, failure("SOURCE_INVALID")
	}
	s, err := openPolicyIssueStore(ctx, opts, true, true, true)
	if err != nil {
		return RepositoryCollectionInfo{}, err
	}
	defer s.close()
	if err = s.authorizeLocalCollection(true); err != nil {
		return RepositoryCollectionInfo{}, err
	}
	if err = s.checkScope(ctx, s.db.db); err != nil {
		return RepositoryCollectionInfo{}, err
	}
	scope := repositories.Scope{Host: s.scope.Host, Owner: s.scope.Owner, OwnerType: s.scope.OwnerType, OwnerID: source.OwnerID, Include: s.scope.Include, Exclude: s.scope.Exclude}
	canonical, err := repositories.Validate(source, scope)
	if err != nil {
		return RepositoryCollectionInfo{}, failure("SOURCE_INVALID")
	}
	tx, err := s.db.db.BeginTx(ctx, nil)
	if err != nil {
		return RepositoryCollectionInfo{}, sqliteError(err)
	}
	defer tx.Rollback()
	if err = s.checkScope(ctx, tx); err != nil {
		return RepositoryCollectionInfo{}, err
	}
	if err = s.authorizeLocalCollection(true); err != nil {
		return RepositoryCollectionInfo{}, err
	}
	if _, err = tx.ExecContext(ctx, "UPDATE source_scope SET principal_id=? WHERE workspace_id=? AND principal_id IS NULL", *s.observed, s.id); err != nil {
		return RepositoryCollectionInfo{}, sqliteError(err)
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO repository_owners(workspace_id,owner_id) VALUES(?,?) ON CONFLICT(workspace_id) DO NOTHING", s.id, canonical.OwnerID); err != nil {
		return RepositoryCollectionInfo{}, sqliteError(err)
	}
	var owner string
	if err = tx.QueryRowContext(ctx, "SELECT owner_id FROM repository_owners WHERE workspace_id=?", s.id).Scan(&owner); err != nil {
		return RepositoryCollectionInfo{}, sqliteError(err)
	}
	if owner != canonical.OwnerID {
		return RepositoryCollectionInfo{}, failure("WORKSPACE_SCOPE_MISMATCH")
	}
	run, err := randomID()
	if err != nil {
		return RepositoryCollectionInfo{}, err
	}
	stamp := observedAt.UTC().Format(time.RFC3339Nano)
	if _, err = tx.ExecContext(ctx, "INSERT INTO repository_runs(id,workspace_id,host,owner,owner_type,owner_id,observed_at) VALUES(?,?,?,?,?,?,?)", run, s.id, canonical.Host, canonical.Owner, canonical.OwnerType, canonical.OwnerID, stamp); err != nil {
		return RepositoryCollectionInfo{}, sqliteError(err)
	}
	if _, err = tx.ExecContext(ctx, "UPDATE repository_current SET present=0 WHERE present=1"); err != nil {
		return RepositoryCollectionInfo{}, sqliteError(err)
	}
	for _, repo := range canonical.Repositories {
		if _, err = tx.ExecContext(ctx, "INSERT INTO issue_repositories(id,owner,name) VALUES(?,?,?) ON CONFLICT(id) DO UPDATE SET owner=excluded.owner,name=excluded.name", repo.ID, repo.Owner, repo.Name); err != nil {
			return RepositoryCollectionInfo{}, sqliteError(err)
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO repository_run_items(run_id,repository_id,owner,name,url,visibility,archived) VALUES(?,?,?,?,?,?,?)", run, repo.ID, repo.Owner, repo.Name, repo.URL, repo.Visibility, repo.Archived); err != nil {
			return RepositoryCollectionInfo{}, sqliteError(err)
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO repository_current(repository_id,owner,name,url,visibility,archived,present,run_id) VALUES(?,?,?,?,?,?,1,?) ON CONFLICT(repository_id) DO UPDATE SET owner=excluded.owner,name=excluded.name,url=excluded.url,visibility=excluded.visibility,archived=excluded.archived,present=1,run_id=excluded.run_id`, repo.ID, repo.Owner, repo.Name, repo.URL, repo.Visibility, repo.Archived, run); err != nil {
			return RepositoryCollectionInfo{}, sqliteError(err)
		}
	}
	if err = tx.Commit(); err != nil {
		return RepositoryCollectionInfo{}, sqliteError(err)
	}
	if s.disclosureConfigured {
		return RepositoryCollectionInfo{Status: "complete"}, nil
	}
	count := len(canonical.Repositories)
	return RepositoryCollectionInfo{RunID: run, Count: &count}, nil
}

// ListRepositories returns the most recent complete local discovery.
func ListRepositories(ctx context.Context, opts Options, limit int) (RepositoryDataset, error) {
	return QueryRepositories(ctx, opts, "", limit)
}
func QueryRepositories(ctx context.Context, opts Options, run string, limit int) (RepositoryDataset, error) {
	if run != "" {
		if len(run) != 32 {
			return RepositoryDataset{}, failure("QUERY_INVALID")
		}
		for _, c := range run {
			if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
				return RepositoryDataset{}, failure("QUERY_INVALID")
			}
		}
	}
	if limit < 1 || limit > 500 {
		return RepositoryDataset{}, failure("QUERY_INVALID")
	}
	s, err := openIssueStore(ctx, opts, false)
	if err != nil {
		return RepositoryDataset{}, err
	}
	defer s.close()
	if err = s.checkScope(ctx, s.db.db); err != nil {
		return RepositoryDataset{}, err
	}
	out := RepositoryDataset{SchemaVersion: 1, Dataset: "repositories", Source: IssueSource{Provider: "github", Host: s.scope.Host}, WorkspaceID: s.id, Status: "complete", Repositories: []repositories.Repository{}}
	query := "SELECT id,observed_at,host,owner,owner_type,owner_id FROM repository_runs WHERE workspace_id=?"
	args := []any{s.id}
	if run != "" {
		query += " AND id=?"
		args = append(args, run)
	}
	query += " ORDER BY rowid DESC LIMIT 1"
	var host string
	err = s.db.db.QueryRowContext(ctx, query, args...).Scan(&out.RunID, &out.ObservedAt, &host, &out.Owner, &out.OwnerType, &out.OwnerID)
	if err == nil && (host != s.scope.Host || out.Owner != s.scope.Owner || out.OwnerType != s.scope.OwnerType) {
		return RepositoryDataset{}, failure("WORKSPACE_SCOPE_MISMATCH")
	}
	if errors.Is(err, sql.ErrNoRows) {
		return RepositoryDataset{}, failure("SNAPSHOT_NOT_FOUND")
	}
	if err != nil {
		return RepositoryDataset{}, sqliteError(err)
	}
	rows, err := s.db.db.QueryContext(ctx, "SELECT repository_id,owner,name,url,visibility,archived FROM repository_run_items WHERE run_id=? ORDER BY name COLLATE NOCASE LIMIT ?", out.RunID, limit+1)
	if err != nil {
		return RepositoryDataset{}, sqliteError(err)
	}
	for rows.Next() {
		var repo repositories.Repository
		if err = rows.Scan(&repo.ID, &repo.Owner, &repo.Name, &repo.URL, &repo.Visibility, &repo.Archived); err != nil {
			rows.Close()
			return RepositoryDataset{}, sqliteError(err)
		}
		out.Repositories = append(out.Repositories, repo)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return RepositoryDataset{}, sqliteError(err)
	}
	if len(out.Repositories) > limit {
		out.HasMore = true
		out.Repositories = out.Repositories[:limit]
	}
	return out, nil
}

// WithRepositoryPreviewScope holds a read transaction while the caller emits
// a dry-run result, so a concurrent first binding cannot overtake the preview.
func WithRepositoryPreviewScope(ctx context.Context, opts Options, ownerID string, emit func() error) error {
	if !validIssueID(ownerID) || emit == nil {
		return failure("SOURCE_INVALID")
	}
	s, err := openIssueStoreMode(ctx, opts, false, false)
	if err != nil {
		return err
	}
	defer s.close()
	conn, err := s.db.db.Conn(ctx)
	if err != nil {
		return sqliteError(err)
	}
	defer conn.Close()
	if _, err = conn.ExecContext(ctx, "BEGIN"); err != nil {
		return sqliteError(err)
	}
	defer conn.ExecContext(context.Background(), "ROLLBACK")
	if err = s.checkScope(ctx, conn); err != nil {
		return err
	}
	var bound string
	err = conn.QueryRowContext(ctx, "SELECT owner_id FROM repository_owners WHERE workspace_id=?", s.id).Scan(&bound)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return sqliteError(err)
	}
	if err == nil && bound != ownerID {
		return failure("WORKSPACE_SCOPE_MISMATCH")
	}
	return emit()
}
