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
	"unicode/utf8"

	"github.com/agentiswho/reportgen/internal/disclosure"
	"github.com/agentiswho/reportgen/internal/issues"
)

// Limit serialized content before it can accumulate into an unbounded result.
// This includes conservative framing overhead for each item and relation.
type disclosureBudget struct{ used int }

func (b *disclosureBudget) add(value any) error {
	encoded, err := json.Marshal(value)
	if err != nil || len(encoded) > (8<<20)-b.used-64 {
		return failure("QUERY_LIMIT")
	}
	b.used += len(encoded) + 64
	return nil
}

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
	if err = tx.QueryRowContext(ctx, "SELECT CASE WHEN length(CAST(principal_id AS BLOB))<=19 THEN principal_id END FROM source_scope WHERE workspace_id=?", s.id).Scan(&principal); err != nil {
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
	// Repository identity verifies provenance; issue ID and number control
	// binding and ordering. These fields must be disclosed to prevent hidden
	// existence, integrity or ordering oracles.
	if !wanted[disclosure.RepositoryName] || !wanted[disclosure.RepositoryID] || !wanted[disclosure.RepositoryOwner] || !wanted[disclosure.IssueID] || !wanted[disclosure.IssueNumber] {
		return PolicyIssueDataset{}, failure("POLICY_DENIED")
	}
	wanted[disclosure.IssueBody] = wanted[disclosure.IssueBody] && s.bodyAllowed
	if !s.allowed(issues.Repository{Owner: s.scope.Owner, Name: repo}) {
		return PolicyIssueDataset{}, failure("WORKSPACE_SCOPE_MISMATCH")
	}
	out := PolicyIssueDataset{SchemaVersion: 1, Dataset: "policy_issues", WorkspaceID: s.id, SourceProvider: "github", SourceHostStatus: "not_disclosed", Status: "partial", Items: []PolicyIssue{}, Repository: PolicyRepository{VisibilityStatus: "unknown"}}
	query := `SELECT CASE WHEN length(CAST(sn.id AS BLOB))<=32 THEN sn.id END, CASE WHEN length(CAST(sn.repository_id AS BLOB))<=19 THEN sn.repository_id END,
 CASE WHEN length(CAST(sn.owner AS BLOB))<=39 THEN sn.owner END, CASE WHEN length(CAST(sn.repository_name AS BLOB))<=100 THEN sn.repository_name END,
 CASE WHEN length(CAST(sn.created_at AS BLOB))<=64 THEN sn.created_at END, CASE WHEN length(CAST(o.observed_at AS BLOB))<=64 THEN o.observed_at END
 FROM issue_snapshots sn JOIN issue_observations o ON o.snapshot_id=sn.id WHERE sn.owner=? AND sn.repository_name=?`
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
	if len(out.SnapshotID) != 32 || !validIssueTime(out.ObservedAt) || !validIssueTime(out.LastObservedAt) {
		return PolicyIssueDataset{}, failure("DATABASE_ERROR")
	}
	for _, c := range out.SnapshotID {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return PolicyIssueDataset{}, failure("DATABASE_ERROR")
		}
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
	rows, err := tx.QueryContext(ctx, `SELECT CASE WHEN length(CAST(i.issue_id AS BLOB))<=19 THEN i.issue_id END,CASE WHEN typeof(i.number)='integer' THEN i.number END,
 CASE WHEN ? AND length(CAST(i.state AS BLOB))<=6 THEN i.state END,
 CASE WHEN ? AND length(CAST(i.created_at AS BLOB))<=64 THEN i.created_at END,
 CASE WHEN ? AND length(CAST(i.updated_at AS BLOB))<=64 THEN i.updated_at END,
 CASE WHEN ? AND length(CAST(i.title AS BLOB))<=4096 THEN i.title END,
 CASE WHEN ? AND length(CAST(i.body AS BLOB))<=1048576 THEN i.body END,
 CASE WHEN ? AND i.body IS NOT NULL AND length(CAST(i.body AS BLOB))>1048576 THEN 1 ELSE 0 END,
 CASE WHEN length(CAST(e.repository_id AS BLOB))<=19 THEN e.repository_id END,CASE WHEN typeof(e.number)='integer' THEN e.number END
 FROM issue_snapshot_items i LEFT JOIN issue_entities e ON e.id=i.issue_id WHERE i.snapshot_id=? ORDER BY i.number LIMIT ?`, wanted[disclosure.IssueState], wanted[disclosure.IssueCreatedAt], wanted[disclosure.IssueUpdatedAt], wanted[disclosure.IssueTitle], wanted[disclosure.IssueBody], wanted[disclosure.IssueBody], out.SnapshotID, limit+1)
	if err != nil {
		return PolicyIssueDataset{}, sqliteError(err)
	}
	ids := []string{}
	budget := disclosureBudget{used: 4096}
	for rows.Next() {
		if len(out.Items) == limit {
			out.HasMore = true
			break
		}
		var id, state, created, updated, title, body, entityRepo sql.NullString
		var number, entityNumber sql.NullInt64
		var bodyOversize int
		if err = rows.Scan(&id, &number, &state, &created, &updated, &title, &body, &bodyOversize, &entityRepo, &entityNumber); err != nil {
			rows.Close()
			return PolicyIssueDataset{}, sqliteError(err)
		}
		if !id.Valid || !number.Valid || !entityRepo.Valid || !entityNumber.Valid || entityRepo.String != repoID || entityNumber.Int64 != number.Int64 || !validIssueID(id.String) || number.Int64 <= 0 || int64(int(number.Int64)) != number.Int64 ||
			wanted[disclosure.IssueState] && (!state.Valid || state.String != "open" && state.String != "closed") ||
			wanted[disclosure.IssueCreatedAt] && (!created.Valid || !validIssueTime(created.String)) ||
			wanted[disclosure.IssueUpdatedAt] && (!updated.Valid || !validIssueTime(updated.String)) ||
			wanted[disclosure.IssueTitle] && (!title.Valid || !validText(title.String, 4096)) ||
			bodyOversize != 0 || body.Valid && !utf8.ValidString(body.String) {
			rows.Close()
			return PolicyIssueDataset{}, failure("DATABASE_ERROR")
		}
		item := PolicyIssue{}
		if wanted[disclosure.IssueID] {
			v := id.String
			item.ID = &v
		}
		if wanted[disclosure.IssueNumber] {
			v := int(number.Int64)
			item.Number = &v
		}
		if wanted[disclosure.IssueState] {
			v := state.String
			item.State = &v
		}
		if wanted[disclosure.IssueCreatedAt] {
			v := created.String
			item.CreatedAt = &v
		}
		if wanted[disclosure.IssueUpdatedAt] {
			v := updated.String
			item.UpdatedAt = &v
		}
		if wanted[disclosure.IssueTitle] {
			v := title.String
			item.Title = &v
		}
		if wanted[disclosure.IssueBody] && body.Valid {
			v := body.String
			item.Body = &v
		}
		if err = budget.add(item); err != nil {
			rows.Close()
			return PolicyIssueDataset{}, err
		}
		ids = append(ids, id.String)
		out.Items = append(out.Items, item)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return PolicyIssueDataset{}, sqliteError(err)
	}
	for i, id := range ids {
		if wanted[disclosure.IssueLabels] {
			labels, e := tx.QueryContext(ctx, "SELECT CASE WHEN length(CAST(label_id AS BLOB))<=261 THEN label_id END,CASE WHEN length(CAST(name AS BLOB))<=512 THEN name END,CASE WHEN length(CAST(color AS BLOB))<=32 THEN color END FROM issue_snapshot_labels WHERE snapshot_id=? AND issue_id=? ORDER BY label_id", out.SnapshotID, id)
			if e != nil {
				return PolicyIssueDataset{}, sqliteError(e)
			}
			v := []issues.Label{}
			for labels.Next() {
				var id, name, color sql.NullString
				if e = labels.Scan(&id, &name, &color); e != nil {
					labels.Close()
					return PolicyIssueDataset{}, sqliteError(e)
				}
				if !id.Valid || !name.Valid || !color.Valid || !validRelationID(id.String) || !validText(name.String, 512) || !utf8.ValidString(color.String) || len(v) >= 1000 {
					labels.Close()
					return PolicyIssueDataset{}, failure("DATABASE_ERROR")
				}
				l := issues.Label{ID: id.String, Name: name.String, Color: color.String}
				if e = budget.add(l); e != nil {
					labels.Close()
					return PolicyIssueDataset{}, e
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
			people, e := tx.QueryContext(ctx, "SELECT CASE WHEN length(CAST(assignee_id AS BLOB))<=19 THEN assignee_id END,CASE WHEN length(CAST(login AS BLOB))<=256 THEN login END FROM issue_snapshot_assignees WHERE snapshot_id=? AND issue_id=? ORDER BY assignee_id", out.SnapshotID, id)
			if e != nil {
				return PolicyIssueDataset{}, sqliteError(e)
			}
			v := []issues.Assignee{}
			for people.Next() {
				var id, login sql.NullString
				if e = people.Scan(&id, &login); e != nil {
					people.Close()
					return PolicyIssueDataset{}, sqliteError(e)
				}
				if !id.Valid || !login.Valid || !validIssueID(id.String) || !validText(login.String, 256) || len(v) >= 1000 {
					people.Close()
					return PolicyIssueDataset{}, failure("DATABASE_ERROR")
				}
				a := issues.Assignee{ID: id.String, Login: login.String}
				if e = budget.add(a); e != nil {
					people.Close()
					return PolicyIssueDataset{}, e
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
