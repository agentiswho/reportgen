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
	if err = tx.QueryRowContext(ctx, "SELECT CASE WHEN length(CAST(principal_id AS BLOB))<=19 THEN principal_id END FROM source_scope WHERE workspace_id=?", s.id).Scan(&principal); err != nil {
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
	for _, field := range []disclosure.Field{disclosure.RepositoryID, disclosure.RepositoryName, disclosure.RepositoryOwner, disclosure.RepositoryURL, disclosure.RepositoryVisibility, disclosure.RepositoryArchived} {
		wanted[field], err = policy.AllowsField(field)
		if err != nil {
			return PolicyRepositoryDataset{}, failure("POLICY_DENIED")
		}
	}
	// A retained public observation does not prove the repository is still public.
	if !privateAllowed {
		return PolicyRepositoryDataset{}, failure("POLICY_VISIBILITY_UNKNOWN")
	}
	// Identity and scope determine membership, provenance and ordering. Their
	// explicit disclosure prevents integrity and pagination oracles.
	if !wanted[disclosure.RepositoryID] || !wanted[disclosure.RepositoryOwner] || !wanted[disclosure.RepositoryName] {
		return PolicyRepositoryDataset{}, failure("POLICY_DENIED")
	}
	out := PolicyRepositoryDataset{SchemaVersion: 1, Dataset: "policy_repositories", WorkspaceID: s.id, RunIDStatus: "available", ObservedAtStatus: "available", SourceProvider: "github", SourceHostStatus: "not_disclosed", Status: "partial", Items: []PolicyRepositoryItem{}}
	query := `SELECT CASE WHEN length(CAST(r.id AS BLOB))<=32 THEN r.id END, CASE WHEN length(CAST(r.observed_at AS BLOB))<=64 THEN r.observed_at END,
 CASE WHEN length(CAST(r.host AS BLOB))<=253 THEN r.host END, CASE WHEN length(CAST(r.owner AS BLOB))<=39 THEN r.owner END,
 CASE WHEN length(CAST(r.owner_type AS BLOB))<=12 THEN r.owner_type END, CASE WHEN length(CAST(r.owner_id AS BLOB))<=19 THEN r.owner_id END,
 CASE WHEN length(CAST(o.owner_id AS BLOB))<=19 THEN o.owner_id END
 FROM repository_runs r LEFT JOIN repository_owners o ON o.workspace_id=r.workspace_id WHERE r.workspace_id=?`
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
	rows, err := tx.QueryContext(ctx, `SELECT CASE WHEN length(CAST(repository_id AS BLOB))<=19 THEN repository_id END,
 CASE WHEN length(CAST(owner AS BLOB))<=39 THEN owner END, CASE WHEN length(CAST(name AS BLOB))<=100 THEN name END,
 CASE WHEN ? AND length(CAST(url AS BLOB))<=2048 THEN url END,
 CASE WHEN ? AND length(CAST(visibility AS BLOB))<=8 THEN visibility END,
 CASE WHEN ? AND typeof(archived)='integer' AND archived IN (0,1) THEN archived END FROM repository_run_items WHERE run_id=? ORDER BY repository_id LIMIT ?`, wanted[disclosure.RepositoryURL], wanted[disclosure.RepositoryVisibility], wanted[disclosure.RepositoryArchived], runID, limit+1)
	if err != nil {
		return PolicyRepositoryDataset{}, sqliteError(err)
	}
	budget := disclosureBudget{used: 4096}
	for rows.Next() {
		if len(out.Items) == limit {
			out.HasMore = true
			break
		}
		var id, owner, name, url, visibility sql.NullString
		var archived sql.NullBool
		if err = rows.Scan(&id, &owner, &name, &url, &visibility, &archived); err != nil {
			rows.Close()
			return PolicyRepositoryDataset{}, sqliteError(err)
		}
		if !id.Valid || !owner.Valid || !name.Valid || wanted[disclosure.RepositoryURL] && !url.Valid || wanted[disclosure.RepositoryVisibility] && !visibility.Valid || wanted[disclosure.RepositoryArchived] && !archived.Valid {
			rows.Close()
			return PolicyRepositoryDataset{}, failure("DATABASE_ERROR")
		}
		// Validate disclosed fields and structural scope without reading denied
		// URL, visibility or archive values into the projection.
		checkedURL := "https://" + s.scope.Host + "/" + owner.String + "/" + name.String
		if wanted[disclosure.RepositoryURL] {
			checkedURL = url.String
		}
		checkedVisibility := "public"
		if wanted[disclosure.RepositoryVisibility] {
			checkedVisibility = visibility.String
		}
		source := repositories.Snapshot{Host: s.scope.Host, Owner: s.scope.Owner, OwnerType: s.scope.OwnerType, OwnerID: ownerID, Repositories: []repositories.Repository{{ID: id.String, Owner: owner.String, Name: name.String, URL: checkedURL, Visibility: checkedVisibility, Archived: archived.Bool}}}
		scope := repositories.Scope{Host: s.scope.Host, Owner: s.scope.Owner, OwnerType: s.scope.OwnerType, OwnerID: ownerID, Include: s.scope.Include, Exclude: s.scope.Exclude}
		if _, e := repositories.Validate(source, scope); e != nil {
			rows.Close()
			return PolicyRepositoryDataset{}, failure("DATABASE_ERROR")
		}
		item := PolicyRepositoryItem{}
		if wanted[disclosure.RepositoryID] {
			v := id.String
			item.ID = &v
		}
		if wanted[disclosure.RepositoryName] {
			v := name.String
			item.Name = &v
		}
		if wanted[disclosure.RepositoryOwner] {
			v := owner.String
			item.Owner = &v
		}
		if wanted[disclosure.RepositoryURL] {
			v := url.String
			item.URL = &v
		}
		if wanted[disclosure.RepositoryVisibility] {
			v := visibility.String
			item.Visibility = &v
		}
		if wanted[disclosure.RepositoryArchived] {
			v := archived.Bool
			item.Archived = &v
		}
		if err = budget.add(item); err != nil {
			rows.Close()
			return PolicyRepositoryDataset{}, err
		}
		out.Items = append(out.Items, item)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return PolicyRepositoryDataset{}, sqliteError(err)
	}
	if err = tx.Commit(); err != nil {
		return PolicyRepositoryDataset{}, sqliteError(err)
	}
	out.Returned = len(out.Items)
	return out, nil
}
