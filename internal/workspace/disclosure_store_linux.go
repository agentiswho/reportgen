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
	"github.com/agentiswho/reportgen/internal/issues"
)

// QueryPolicyIssues is a fixed internal/local query for the workspace OS owner.
// The persisted principal identifies the collection source, not the caller.
func QueryPolicyIssues(ctx context.Context, opts Options, repo, snapshot string, limit int) (PolicyIssueDataset, error) {
	if limit < 1 || limit > 500 || !issueRepoName.MatchString(repo) || repo == "." || repo == ".." {
		return PolicyIssueDataset{}, failure("QUERY_INVALID")
	}
	if snapshot != "" {
		if len(snapshot) != 32 {
			return PolicyIssueDataset{}, failure("QUERY_INVALID")
		}
		for _, c := range snapshot {
			if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
				return PolicyIssueDataset{}, failure("QUERY_INVALID")
			}
		}
	}
	s, err := openPolicyIssueStore(ctx, opts, false, false, true)
	if err != nil {
		return PolicyIssueDataset{}, err
	}
	defer s.close()
	if !s.disclosureConfigured {
		return PolicyIssueDataset{}, failure("DISCLOSURE_POLICY_NOT_CONFIGURED")
	}
	tx, err := s.db.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return PolicyIssueDataset{}, sqliteError(err)
	}
	defer tx.Rollback()
	if err = s.checkScope(ctx, tx); err != nil {
		return PolicyIssueDataset{}, err
	}
	var principal sql.NullString
	if err = tx.QueryRowContext(ctx, "SELECT principal_id FROM source_scope WHERE workspace_id=?", s.id).Scan(&principal); err != nil {
		return PolicyIssueDataset{}, sqliteError(err)
	}
	if !principal.Valid || !validIssueID(principal.String) {
		return PolicyIssueDataset{}, failure("WORKSPACE_PRINCIPAL_UNBOUND")
	}
	encoded, err := json.Marshal(s.scope)
	if err != nil {
		return PolicyIssueDataset{}, failure("CONFIG_INVALID")
	}
	digest := sha256.Sum256(encoded)
	policy, err := disclosure.Compile(s.disclosureRules, s.disclosureRules, disclosure.Scope{WorkspaceID: s.id, PrincipalID: principal.String, SourceScopeID: hex.EncodeToString(digest[:]), RepositoryIDs: nil}, disclosure.Request{Operation: disclosure.Query, Audience: "internal", Detail: "full", Destination: "local"})
	if err != nil {
		return PolicyIssueDataset{}, failure("POLICY_INVALID")
	}
	if err = policy.AuthorizeOperation(); err != nil {
		return PolicyIssueDataset{}, failure("POLICY_DENIED")
	}
	privateAllowed, err := policy.AllowsPrivateRepositories()
	if err != nil {
		return PolicyIssueDataset{}, failure("POLICY_DENIED")
	}
	// Issue snapshots do not establish repository visibility. Permission for all
	// visibilities is required until visibility is bound to a retained snapshot.
	if !privateAllowed {
		return PolicyIssueDataset{}, failure("POLICY_VISIBILITY_UNKNOWN")
	}
	wanted := map[disclosure.Field]bool{}
	for _, field := range []disclosure.Field{disclosure.RepositoryID, disclosure.RepositoryName, disclosure.RepositoryOwner, disclosure.IssueID, disclosure.IssueNumber, disclosure.IssueState, disclosure.IssueCreatedAt, disclosure.IssueUpdatedAt, disclosure.IssueTitle, disclosure.IssueLabels, disclosure.IssueAssignees, disclosure.IssueBody} {
		wanted[field], err = policy.AllowsField(field)
		if err != nil {
			return PolicyIssueDataset{}, failure("POLICY_DENIED")
		}
	}
	// This API accepts a repository name as a selector. If names are denied,
	// reject before lookup so success or errors cannot reveal name membership.
	if !wanted[disclosure.RepositoryName] {
		return PolicyIssueDataset{}, failure("POLICY_DENIED")
	}
	wanted[disclosure.IssueBody] = wanted[disclosure.IssueBody] && s.bodyAllowed
	anyField := false
	for _, field := range []disclosure.Field{disclosure.IssueID, disclosure.IssueNumber, disclosure.IssueState, disclosure.IssueCreatedAt, disclosure.IssueUpdatedAt, disclosure.IssueTitle, disclosure.IssueLabels, disclosure.IssueAssignees} {
		anyField = anyField || wanted[field]
	}
	if !anyField {
		return PolicyIssueDataset{}, failure("POLICY_DENIED")
	}
	if !s.allowed(issues.Repository{Owner: s.scope.Owner, Name: repo}) {
		return PolicyIssueDataset{}, failure("WORKSPACE_SCOPE_MISMATCH")
	}
	out := PolicyIssueDataset{SchemaVersion: 1, Dataset: "policy_issues", WorkspaceID: s.id, SourceProvider: "github", SourceHostStatus: "not_disclosed", Status: "partial", Items: []PolicyIssue{}, Repository: PolicyRepository{VisibilityStatus: "unknown"}}
	query := `SELECT sn.id,sn.repository_id,sn.owner,sn.repository_name,sn.created_at,o.observed_at FROM issue_snapshots sn JOIN issue_observations o ON o.snapshot_id=sn.id WHERE sn.owner=? AND sn.repository_name=?`
	args := []any{s.scope.Owner, strings.ToLower(repo)}
	if snapshot != "" {
		query += " AND sn.id=?"
		args = append(args, snapshot)
	}
	query += " ORDER BY o.sequence DESC LIMIT 1"
	var repoID, owner, name string
	err = tx.QueryRowContext(ctx, query, args...).Scan(&out.SnapshotID, &repoID, &owner, &name, &out.ObservedAt, &out.LastObservedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return PolicyIssueDataset{}, failure("SNAPSHOT_NOT_FOUND")
	}
	if err != nil {
		return PolicyIssueDataset{}, sqliteError(err)
	}
	if !validIssueID(repoID) || !strings.EqualFold(owner, s.scope.Owner) || !strings.EqualFold(name, repo) {
		return PolicyIssueDataset{}, failure("WORKSPACE_SCOPE_MISMATCH")
	}
	if wanted[disclosure.RepositoryID] {
		id := repoID
		out.Repository.ID = &id
	}
	if wanted[disclosure.RepositoryName] {
		value := name
		out.Repository.Name = &value
	}
	if wanted[disclosure.RepositoryOwner] {
		value := owner
		out.Repository.Owner = &value
	}
	rows, err := tx.QueryContext(ctx, `SELECT i.issue_id,i.number,i.state,i.created_at,i.updated_at,i.title,CASE WHEN ? THEN i.body ELSE NULL END,e.repository_id,e.number FROM issue_snapshot_items i LEFT JOIN issue_entities e ON e.id=i.issue_id WHERE i.snapshot_id=? ORDER BY i.number LIMIT ?`, wanted[disclosure.IssueBody], out.SnapshotID, limit+1)
	if err != nil {
		return PolicyIssueDataset{}, sqliteError(err)
	}
	ids := []string{}
	for rows.Next() {
		var id, state, created, updated, title string
		var number int
		var body, entityRepo sql.NullString
		var entityNumber sql.NullInt64
		if err = rows.Scan(&id, &number, &state, &created, &updated, &title, &body, &entityRepo, &entityNumber); err != nil {
			rows.Close()
			return PolicyIssueDataset{}, sqliteError(err)
		}
		if !entityRepo.Valid || !entityNumber.Valid || entityRepo.String != repoID || entityNumber.Int64 != int64(number) {
			rows.Close()
			return PolicyIssueDataset{}, failure("DATABASE_ERROR")
		}
		item := PolicyIssue{}
		if wanted[disclosure.IssueID] {
			v := id
			item.ID = &v
		}
		if wanted[disclosure.IssueNumber] {
			v := number
			item.Number = &v
		}
		if wanted[disclosure.IssueState] {
			v := state
			item.State = &v
		}
		if wanted[disclosure.IssueCreatedAt] {
			v := created
			item.CreatedAt = &v
		}
		if wanted[disclosure.IssueUpdatedAt] {
			v := updated
			item.UpdatedAt = &v
		}
		if wanted[disclosure.IssueTitle] {
			v := title
			item.Title = &v
		}
		if wanted[disclosure.IssueBody] && body.Valid {
			v := body.String
			item.Body = &v
		}
		ids = append(ids, id)
		out.Items = append(out.Items, item)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return PolicyIssueDataset{}, sqliteError(err)
	}
	if len(out.Items) > limit {
		out.HasMore = true
		out.Items = out.Items[:limit]
		ids = ids[:limit]
	}
	for i, id := range ids {
		if wanted[disclosure.IssueLabels] {
			labels, e := tx.QueryContext(ctx, "SELECT label_id,name,color FROM issue_snapshot_labels WHERE snapshot_id=? AND issue_id=? ORDER BY label_id", out.SnapshotID, id)
			if e != nil {
				return PolicyIssueDataset{}, sqliteError(e)
			}
			v := []issues.Label{}
			for labels.Next() {
				var l issues.Label
				if e = labels.Scan(&l.ID, &l.Name, &l.Color); e != nil {
					labels.Close()
					return PolicyIssueDataset{}, sqliteError(e)
				}
				v = append(v, l)
			}
			e = labels.Err()
			labels.Close()
			if e != nil {
				return PolicyIssueDataset{}, sqliteError(e)
			}
			out.Items[i].Labels = &v
		}
		if wanted[disclosure.IssueAssignees] {
			people, e := tx.QueryContext(ctx, "SELECT assignee_id,login FROM issue_snapshot_assignees WHERE snapshot_id=? AND issue_id=? ORDER BY assignee_id", out.SnapshotID, id)
			if e != nil {
				return PolicyIssueDataset{}, sqliteError(e)
			}
			v := []issues.Assignee{}
			for people.Next() {
				var a issues.Assignee
				if e = people.Scan(&a.ID, &a.Login); e != nil {
					people.Close()
					return PolicyIssueDataset{}, sqliteError(e)
				}
				v = append(v, a)
			}
			e = people.Err()
			people.Close()
			if e != nil {
				return PolicyIssueDataset{}, sqliteError(e)
			}
			out.Items[i].Assignees = &v
		}
	}
	if err = tx.Commit(); err != nil {
		return PolicyIssueDataset{}, sqliteError(err)
	}
	out.Returned = len(out.Items)
	return out, nil
}
