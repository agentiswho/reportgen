//go:build linux

package workspace

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"

	"github.com/agentiswho/reportgen/internal/disclosure"
	"github.com/agentiswho/reportgen/internal/repositories"
)

// QueryPolicyRepositories is a fixed internal/local query. It requires access
// to private repositories because retained visibility can become stale.
func QueryPolicyRepositories(ctx context.Context, opts Options, run string, limit int) (PolicyRepositoryDataset, error) {
	if limit < 1 || limit > 500 {
		return PolicyRepositoryDataset{}, failure("QUERY_INVALID")
	}
	if run != "" {
		if len(run) != 32 {
			return PolicyRepositoryDataset{}, failure("QUERY_INVALID")
		}
		for _, c := range run {
			if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
				return PolicyRepositoryDataset{}, failure("QUERY_INVALID")
			}
		}
	}
	s, err := openPolicyIssueStore(ctx, opts, false, false, true)
	if err != nil {
		return PolicyRepositoryDataset{}, err
	}
	defer s.close()
	if !s.disclosureConfigured {
		return PolicyRepositoryDataset{}, failure("DISCLOSURE_POLICY_NOT_CONFIGURED")
	}
	tx, err := s.db.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return PolicyRepositoryDataset{}, sqliteError(err)
	}
	defer tx.Rollback()
	if err = s.checkScope(ctx, tx); err != nil {
		return PolicyRepositoryDataset{}, err
	}
	var principal sql.NullString
	if err = tx.QueryRowContext(ctx, "SELECT principal_id FROM source_scope WHERE workspace_id=?", s.id).Scan(&principal); err != nil {
		return PolicyRepositoryDataset{}, sqliteError(err)
	}
	if !principal.Valid || !validIssueID(principal.String) {
		return PolicyRepositoryDataset{}, failure("WORKSPACE_PRINCIPAL_UNBOUND")
	}
	encoded, err := json.Marshal(s.scope)
	if err != nil {
		return PolicyRepositoryDataset{}, failure("CONFIG_INVALID")
	}
	digest := sha256.Sum256(encoded)
	policy, err := disclosure.Compile(s.disclosureRules, s.disclosureRules, disclosure.Scope{WorkspaceID: s.id, PrincipalID: principal.String, SourceScopeID: hex.EncodeToString(digest[:])}, disclosure.Request{Operation: disclosure.Query, Audience: "internal", Detail: "full", Destination: "local"})
	if err != nil {
		return PolicyRepositoryDataset{}, failure("POLICY_INVALID")
	}
	if err = policy.AuthorizeOperation(); err != nil {
		return PolicyRepositoryDataset{}, failure("POLICY_DENIED")
	}
	privateAllowed, err := policy.AllowsPrivateRepositories()
	if err != nil {
		return PolicyRepositoryDataset{}, failure("POLICY_DENIED")
	}
	wanted := map[disclosure.Field]bool{}
	anyField := false
	for _, field := range []disclosure.Field{disclosure.RepositoryID, disclosure.RepositoryName, disclosure.RepositoryOwner, disclosure.RepositoryURL, disclosure.RepositoryVisibility, disclosure.RepositoryArchived} {
		wanted[field], err = policy.AllowsField(field)
		if err != nil {
			return PolicyRepositoryDataset{}, failure("POLICY_DENIED")
		}
		anyField = anyField || wanted[field]
	}
	if !anyField {
		return PolicyRepositoryDataset{}, failure("POLICY_DENIED")
	}
	// A retained public observation does not prove the repository is still public.
	if !privateAllowed {
		return PolicyRepositoryDataset{}, failure("POLICY_VISIBILITY_UNKNOWN")
	}
	out := PolicyRepositoryDataset{SchemaVersion: 1, Dataset: "policy_repositories", WorkspaceID: s.id, RunIDStatus: "available", ObservedAtStatus: "available", SourceProvider: "github", SourceHostStatus: "not_disclosed", Status: "partial", Items: []PolicyRepositoryItem{}}
	query := `SELECT r.id,r.observed_at,r.host,r.owner,r.owner_type,r.owner_id,o.owner_id FROM repository_runs r LEFT JOIN repository_owners o ON o.workspace_id=r.workspace_id WHERE r.workspace_id=?`
	args := []any{s.id}
	if run != "" {
		query += " AND r.id=?"
		args = append(args, run)
	}
	query += " ORDER BY r.rowid DESC LIMIT 1"
	var runID, observed, host, owner, ownerType, ownerID string
	var boundOwner sql.NullString
	err = tx.QueryRowContext(ctx, query, args...).Scan(&runID, &observed, &host, &owner, &ownerType, &ownerID, &boundOwner)
	if errors.Is(err, sql.ErrNoRows) {
		return PolicyRepositoryDataset{}, failure("SNAPSHOT_NOT_FOUND")
	}
	if err != nil {
		return PolicyRepositoryDataset{}, sqliteError(err)
	}
	if host != s.scope.Host || !strings.EqualFold(owner, s.scope.Owner) || ownerType != s.scope.OwnerType || !boundOwner.Valid || !validIssueID(ownerID) || boundOwner.String != ownerID {
		return PolicyRepositoryDataset{}, failure("WORKSPACE_SCOPE_MISMATCH")
	}
	if len(runID) != 32 {
		return PolicyRepositoryDataset{}, failure("DATABASE_ERROR")
	}
	for _, c := range runID {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return PolicyRepositoryDataset{}, failure("DATABASE_ERROR")
		}
	}
	if !validIssueTime(observed) {
		return PolicyRepositoryDataset{}, failure("DATABASE_ERROR")
	}
	valueID := runID
	out.RunID = &valueID
	valueTime := observed
	out.ObservedAt = &valueTime
	rows, err := tx.QueryContext(ctx, `SELECT repository_id,owner,name,url,visibility,archived FROM repository_run_items WHERE run_id=? ORDER BY repository_id LIMIT ?`, runID, limit+1)
	if err != nil {
		return PolicyRepositoryDataset{}, sqliteError(err)
	}
	for rows.Next() {
		var id, owner, name, url, visibility string
		var archived bool
		if err = rows.Scan(&id, &owner, &name, &url, &visibility, &archived); err != nil {
			rows.Close()
			return PolicyRepositoryDataset{}, sqliteError(err)
		}
		source := repositories.Snapshot{Host: s.scope.Host, Owner: s.scope.Owner, OwnerType: s.scope.OwnerType, OwnerID: ownerID, Repositories: []repositories.Repository{{ID: id, Owner: owner, Name: name, URL: url, Visibility: visibility, Archived: archived}}}
		scope := repositories.Scope{Host: s.scope.Host, Owner: s.scope.Owner, OwnerType: s.scope.OwnerType, OwnerID: ownerID, Include: s.scope.Include, Exclude: s.scope.Exclude}
		if _, e := repositories.Validate(source, scope); e != nil {
			rows.Close()
			return PolicyRepositoryDataset{}, failure("DATABASE_ERROR")
		}
		item := PolicyRepositoryItem{}
		if wanted[disclosure.RepositoryID] {
			v := id
			item.ID = &v
		}
		if wanted[disclosure.RepositoryName] {
			v := name
			item.Name = &v
		}
		if wanted[disclosure.RepositoryOwner] {
			v := owner
			item.Owner = &v
		}
		if wanted[disclosure.RepositoryURL] {
			v := url
			item.URL = &v
		}
		if wanted[disclosure.RepositoryVisibility] {
			v := visibility
			item.Visibility = &v
		}
		if wanted[disclosure.RepositoryArchived] {
			v := archived
			item.Archived = &v
		}
		out.Items = append(out.Items, item)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return PolicyRepositoryDataset{}, sqliteError(err)
	}
	if len(out.Items) > limit {
		out.HasMore = true
		out.Items = out.Items[:limit]
	}
	if err = tx.Commit(); err != nil {
		return PolicyRepositoryDataset{}, sqliteError(err)
	}
	out.Returned = len(out.Items)
	return out, nil
}
