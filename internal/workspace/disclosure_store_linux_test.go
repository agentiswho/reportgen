//go:build linux

package workspace

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

func TestPolicyIssueQueryBindsSourceAndOmitsDeniedFields(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app"}}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "reportgen.yaml")
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = file.WriteString("\ncollection:\n  include_issue_bodies: true\n"); err != nil {
		file.Close()
		t.Fatal(err)
	}
	file.Close()
	source := issueSnapshot("CONFIDENTIAL_LABEL_SENTINEL")
	body := "CONFIDENTIAL_BODY_SENTINEL"
	source.Issues[0].Body = &body
	source.Issues[0].Assignees[0].Login = "CONFIDENTIAL_PERSON_SENTINEL"
	opts := Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}
	firstTime := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	saved, err := SaveIssues(ctx, opts, source, firstTime)
	if err != nil {
		t.Fatal(err)
	}
	lastTime := firstTime.Add(2 * time.Hour)
	repeated, err := SaveIssues(ctx, opts, source, lastTime)
	if err != nil || (repeated.Reused == nil || !*repeated.Reused) || repeated.SnapshotID != saved.SnapshotID {
		t.Fatal("repeat observation was not retained")
	}
	base, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	policy := ` 
security:
  disclosure:
    audiences:
      internal:
        query:
          allowed: true
          private_repositories: true
          fields:
            summary: [issue.id]
            standard: [issue.id, issue.title]
            full: [issue.id, issue.number, issue.title, repository.name, repository.id, repository.owner]
`
	if err = os.WriteFile(path, append(base, []byte(policy)...), 0600); err != nil {
		t.Fatal(err)
	}
	out, err := QueryPolicyIssues(ctx, Options{Path: dir}, "app", "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Items) != 1 || out.Items[0].ID == nil || *out.Items[0].ID != "1" || out.Items[0].Title == nil || *out.Items[0].Title != "Example" || out.Items[0].Body != nil || out.Items[0].Assignees != nil || out.Items[0].Labels != nil || out.Repository.ID == nil || out.Repository.Owner == nil || out.Repository.Name == nil || *out.Repository.Name != "app" {
		t.Fatal("projection did not respect grants")
	}
	encoded, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "CONFIDENTIAL_") || strings.Contains(string(encoded), `"host"`) {
		t.Fatal("denied data entered output")
	}
	var document, value any
	if json.Unmarshal(PolicyIssuesSchema(), &document) != nil || json.Unmarshal(encoded, &value) != nil {
		t.Fatal("invalid schema or output")
	}
	compiler := jsonschema.NewCompiler()
	if err = compiler.AddResource("https://reportgen.invalid/schema/policy-issues-v1.json", document); err != nil {
		t.Fatal(err)
	}
	schema, err := compiler.Compile("https://reportgen.invalid/schema/policy-issues-v1.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = schema.Validate(value); err != nil {
		t.Fatal(err)
	}
	if _, err = QueryPolicyIssues(ctx, Options{Path: dir}, "other", "", 10); Code(err) != "WORKSPACE_SCOPE_MISMATCH" {
		t.Fatal("out-of-scope repo accepted")
	}
	if _, err = QueryPolicyIssues(ctx, Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "101"}}, "app", "", 10); Code(err) != "WORKSPACE_PRINCIPAL_MISMATCH" {
		t.Fatal("wrong principal accepted")
	}
	allowBody := strings.Replace(policy, "full: [issue.id, issue.number, issue.title, repository.name, repository.id, repository.owner]", "full: [issue.id, issue.number, issue.title, repository.name, repository.id, repository.owner, issue.body]", 1)
	if err = os.WriteFile(path, append(base, []byte(allowBody)...), 0600); err != nil {
		t.Fatal(err)
	}
	bodyOutput, err := QueryPolicyIssues(ctx, Options{Path: dir}, "app", "", 10)
	if err != nil || bodyOutput.Items[0].Body == nil || *bodyOutput.Items[0].Body != body {
		t.Fatal("explicitly allowed retained body lost")
	}
	noBodyBase := []byte(strings.Replace(string(base), "include_issue_bodies: true", "include_issue_bodies: false", 1))
	if err = os.WriteFile(path, append(noBodyBase, []byte(allowBody)...), 0600); err != nil {
		t.Fatal(err)
	}
	bodyOutput, err = QueryPolicyIssues(ctx, Options{Path: dir}, "app", "", 10)
	if err != nil || bodyOutput.Items[0].Body != nil {
		t.Fatal("collection restriction on body was bypassed")
	}
	if err = os.WriteFile(path, append(base, []byte("\nsecurity:\n  disclosure: {}\n")...), 0600); err != nil {
		t.Fatal(err)
	}
	for _, candidate := range []string{saved.SnapshotID, strings.Repeat("0", 32)} {
		if result, e := QueryPolicyIssues(ctx, Options{Path: dir}, "app", candidate, 10); Code(e) != "POLICY_DENIED" || len(result.Items) != 0 {
			t.Fatal("denied caller could distinguish snapshot existence")
		}
	}
	hiddenName := strings.Replace(policy, ", repository.name", "", 1)
	if err = os.WriteFile(path, append(base, []byte(hiddenName)...), 0600); err != nil {
		t.Fatal(err)
	}
	for _, candidate := range []string{"app", "other"} {
		if result, e := QueryPolicyIssues(ctx, Options{Path: dir}, candidate, "", 10); Code(e) != "POLICY_DENIED" || len(result.Items) != 0 {
			t.Fatal("denied name could be probed")
		}
	}
	denied := strings.Replace(policy, "private_repositories: true", "private_repositories: false", 1)
	if err = os.WriteFile(path, append(base, []byte(denied)...), 0600); err != nil {
		t.Fatal(err)
	}
	if out, err = QueryPolicyIssues(ctx, Options{Path: dir}, "app", "", 10); Code(err) != "POLICY_VISIBILITY_UNKNOWN" || len(out.Items) != 0 {
		t.Fatal("unknown visibility treated as public")
	}
}

func TestPolicyIssueQueryRejectsMismatchedStoredRepository(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app"}}); err != nil {
		t.Fatal(err)
	}
	_, err := SaveIssues(ctx, Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}, issueSnapshot("label"), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(filepath.Join(dir, ".reportgen", "store"))
	if err != nil {
		t.Fatal(err)
	}
	db, err := openDatabase(ctx, root, false, time.Second)
	if err != nil {
		root.Close()
		t.Fatal(err)
	}
	if _, err = db.db.ExecContext(ctx, "INSERT INTO issue_repositories(id,owner,name) VALUES('102','example','other')"); err != nil {
		t.Fatal(err)
	}
	if _, err = db.db.ExecContext(ctx, "UPDATE issue_entities SET repository_id='102' WHERE id='1'"); err != nil {
		t.Fatal(err)
	}
	db.Close()
	root.Close()
	file, err := os.OpenFile(filepath.Join(dir, "reportgen.yaml"), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, err = file.WriteString("\nsecurity:\n  disclosure:\n    audiences:\n      internal:\n        query:\n          allowed: true\n          private_repositories: true\n          fields:\n            full: [issue.id, issue.number, repository.name, repository.id, repository.owner]\n")
	file.Close()
	if err != nil {
		t.Fatal(err)
	}
	if out, err := QueryPolicyIssues(ctx, Options{Path: dir}, "app", "", 10); Code(err) != "DATABASE_ERROR" || len(out.Items) != 0 {
		t.Fatal("mismatched issue origin accepted")
	}
}

func TestPolicyIssuePaginationAndBodyOnlyFailClosed(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app"}}); err != nil {
		t.Fatal(err)
	}
	source := issueSnapshot("label")
	second := source.Issues[0]
	second.ID = "2"
	second.Number = 11
	source.Issues = append(source.Issues, second)
	if _, err := SaveIssues(ctx, Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}, source, time.Now()); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "reportgen.yaml")
	base, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	policy := "\nsecurity:\n  disclosure:\n    audiences:\n      internal:\n        query:\n          allowed: true\n          private_repositories: true\n          fields:\n            full: [issue.id, issue.number, repository.name, repository.id, repository.owner]\n"
	if err = os.WriteFile(path, append(base, []byte(policy)...), 0600); err != nil {
		t.Fatal(err)
	}
	out, err := QueryPolicyIssues(ctx, Options{Path: dir}, "app", "", 1)
	if err != nil || len(out.Items) != 1 || !out.HasMore || out.Items[0].ID == nil || *out.Items[0].ID != "1" {
		t.Fatal("bounded pagination failed")
	}
	bodyOnly := strings.Replace(policy, "full: [issue.id, issue.number, repository.name, repository.id, repository.owner]", "full: [issue.body, repository.name, repository.id, repository.owner]", 1)
	if err = os.WriteFile(path, append(base, []byte(bodyOnly)...), 0600); err != nil {
		t.Fatal(err)
	}
	if got, err := QueryPolicyIssues(ctx, Options{Path: dir}, "app", "", 1); Code(err) != "POLICY_DENIED" || len(got.Items) != 0 {
		t.Fatal("body-only policy exposed issue existence")
	}
}

func TestPolicyIssueQueryDoesNotRecoverJournal(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := SaveIssues(ctx, Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}, issueSnapshot("label"), time.Now()); err != nil {
		t.Fatal(err)
	}
	file, err := os.OpenFile(filepath.Join(dir, "reportgen.yaml"), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, err = file.WriteString("\nsecurity:\n  disclosure: {}\n")
	file.Close()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, ".reportgen", "store", databaseName+"-journal")
	marker := []byte("synthetic journal")
	if err = os.WriteFile(path, marker, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = QueryPolicyIssues(ctx, Options{Path: dir}, "app", "", 10); Code(err) != "DATABASE_RECOVERY_REQUIRED" {
		t.Fatal("query attempted journal recovery")
	}
	after, err := os.ReadFile(path)
	if err != nil || string(after) != string(marker) {
		t.Fatal("query changed journal")
	}
}

func TestPolicyIssueQueryRejectsCorruptStoredValues(t *testing.T) {
	for _, tc := range []struct{ name, statement string }{
		{"state", `UPDATE issue_snapshot_items SET state='broken'`},
		{"title", `UPDATE issue_snapshot_items SET title=''`},
		{"label", `UPDATE issue_snapshot_labels SET name=''`},
		{"assignee", `UPDATE issue_snapshot_assignees SET login=''`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cleanConfigEnvironment(t)
			ctx := context.Background()
			dir := privateDir(t)
			if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app"}}); err != nil {
				t.Fatal(err)
			}
			_, err := SaveIssues(ctx, Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}, issueSnapshot("label"), time.Now())
			if err != nil {
				t.Fatal(err)
			}
			root, err := os.OpenRoot(filepath.Join(dir, ".reportgen", "store"))
			if err != nil {
				t.Fatal(err)
			}
			db, err := openDatabase(ctx, root, false, time.Second)
			if err != nil {
				root.Close()
				t.Fatal(err)
			}
			if _, err = db.db.ExecContext(ctx, tc.statement); err != nil {
				t.Fatal(err)
			}
			db.Close()
			root.Close()
			path := filepath.Join(dir, "reportgen.yaml")
			base, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			policy := "\nsecurity:\n  disclosure:\n    audiences:\n      internal:\n        query:\n          allowed: true\n          private_repositories: true\n          fields:\n            full: [issue.id, issue.number, issue.state, issue.title, issue.labels, issue.assignees, repository.name, repository.id, repository.owner]\n"
			if err = os.WriteFile(path, append(base, []byte(policy)...), 0600); err != nil {
				t.Fatal(err)
			}
			if out, err := QueryPolicyIssues(ctx, Options{Path: dir}, "app", "", 10); Code(err) != "DATABASE_ERROR" || len(out.Items) != 0 {
				t.Fatal("invalid stored data was returned", err)
			}
		})
	}
}

func TestDeniedIssueFieldsDoNotAffectQueryOrDiagnostics(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app"}}); err != nil {
		t.Fatal(err)
	}
	_, err := SaveIssues(ctx, Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}, issueSnapshot("label"), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "reportgen.yaml")
	base, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	policy := "\nsecurity:\n  disclosure:\n    audiences:\n      internal:\n        query:\n          allowed: true\n          private_repositories: true\n          fields:\n            full: [issue.id, issue.number, repository.name, repository.id, repository.owner]\n"
	if err = os.WriteFile(path, append(base, []byte(policy)...), 0600); err != nil {
		t.Fatal(err)
	}
	before, err := QueryPolicyIssues(ctx, Options{Path: dir}, "app", "", 10)
	if err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(filepath.Join(dir, ".reportgen", "store"))
	if err != nil {
		t.Fatal(err)
	}
	db, err := openDatabase(ctx, root, false, time.Second)
	if err != nil {
		root.Close()
		t.Fatal(err)
	}
	if _, err = db.db.ExecContext(ctx, `UPDATE issue_snapshot_items SET title='',state='invalid',created_at='bad',updated_at='bad',body=?`, strings.Repeat("x", (1<<20)+1)); err != nil {
		t.Fatal(err)
	}
	if _, err = db.db.ExecContext(ctx, `UPDATE issue_snapshots SET created_at='invalid'`); err != nil {
		t.Fatal(err)
	}
	if _, err = db.db.ExecContext(ctx, `UPDATE issue_observations SET observed_at='invalid'`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	root.Close()
	after, err := QueryPolicyIssues(ctx, Options{Path: dir}, "app", "", 10)
	if err != nil {
		t.Fatal("denied field affected result", err)
	}
	a, _ := json.Marshal(before)
	b, _ := json.Marshal(after)
	if !bytes.Equal(a, b) {
		t.Fatal("denied field affected output")
	}
}

func TestPolicyIssueQueryLimitsTotalProjectedBytes(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app"}}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "reportgen.yaml")
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.WriteString("\ncollection:\n  include_issue_bodies: true\n"); err != nil {
		t.Fatal(err)
	}
	f.Close()
	snapshot := issueSnapshot("label")
	item := snapshot.Issues[0]
	body := strings.Repeat("x", 1<<20)
	item.Body = &body
	snapshot.Issues = nil
	for i := 1; i <= 9; i++ {
		row := item
		row.ID = strconv.Itoa(i)
		row.Number = i
		snapshot.Issues = append(snapshot.Issues, row)
	}
	_, err = SaveIssues(ctx, Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}, snapshot, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	base, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	policy := "\nsecurity:\n  disclosure:\n    audiences:\n      internal:\n        query:\n          allowed: true\n          private_repositories: true\n          fields:\n            full: [issue.id, issue.number, issue.body, repository.name, repository.id, repository.owner]\n"
	if err = os.WriteFile(path, append(base, []byte(policy)...), 0600); err != nil {
		t.Fatal(err)
	}
	if out, err := QueryPolicyIssues(ctx, Options{Path: dir}, "app", "", 10); Code(err) != "QUERY_LIMIT" || len(out.Items) != 0 {
		t.Fatal("oversized projection accepted", err)
	}
	out, err := QueryPolicyIssues(ctx, Options{Path: dir}, "app", "", 1)
	if err != nil || len(out.Items) != 1 || !out.HasMore || out.Items[0].Body == nil {
		t.Fatal("bounded projection failed", err)
	}
}

func TestPolicyIssueQueryRequiresIdentityAndOrderingGrants(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app"}}); err != nil {
		t.Fatal(err)
	}
	saved, err := SaveIssues(ctx, Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}, issueSnapshot("label"), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "reportgen.yaml")
	base, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, fields := range []string{"issue.id, issue.title, repository.id, repository.name, repository.owner", "issue.number, issue.title, repository.id, repository.name, repository.owner", "issue.id, issue.number, issue.title, repository.name, repository.owner", "issue.id, issue.number, issue.title, repository.id, repository.name"} {
		policy := "\nsecurity:\n  disclosure:\n    audiences:\n      internal:\n        query:\n          allowed: true\n          private_repositories: true\n          fields:\n            full: [" + fields + "]\n"
		if err = os.WriteFile(path, append(base, []byte(policy)...), 0600); err != nil {
			t.Fatal(err)
		}
		for _, snapshot := range []string{"", saved.SnapshotID, strings.Repeat("0", 32)} {
			if out, err := QueryPolicyIssues(ctx, Options{Path: dir}, "app", snapshot, 1); Code(err) != "POLICY_DENIED" || len(out.Items) != 0 {
				t.Fatal("hidden identity or ordering could be probed", err)
			}
		}
	}
}

func TestPolicyQueriesRejectOversizedOrNonIntegerStoredMetadata(t *testing.T) {
	for _, tc := range []struct{ name, statement, query, code string }{
		{"principal", `UPDATE source_scope SET principal_id=zeroblob(2097152)`, "issue", "DATABASE_ERROR"},
		{"scope", `UPDATE source_scope SET scope_json=zeroblob(2097152)`, "issue", "WORKSPACE_SCOPE_MISMATCH"},
		{"issue-number", `UPDATE issue_snapshot_items SET number=zeroblob(2097152)`, "issue", "DATABASE_ERROR"},
		{"entity-number", `UPDATE issue_entities SET number=zeroblob(2097152)`, "issue", "DATABASE_ERROR"},
		{"archived", `UPDATE repository_run_items SET archived=zeroblob(2097152)`, "repository", "DATABASE_ERROR"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cleanConfigEnvironment(t)
			ctx := context.Background()
			dir := privateDir(t)
			if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app"}}); err != nil {
				t.Fatal(err)
			}
			opts := Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}
			if _, err := SaveIssues(ctx, opts, issueSnapshot("label"), time.Now()); err != nil {
				t.Fatal(err)
			}
			if _, err := SaveRepositories(ctx, opts, repositorySnapshot("app"), time.Now()); err != nil {
				t.Fatal(err)
			}
			root, err := os.OpenRoot(filepath.Join(dir, ".reportgen", "store"))
			if err != nil {
				t.Fatal(err)
			}
			db, err := openDatabase(ctx, root, false, time.Second)
			if err != nil {
				root.Close()
				t.Fatal(err)
			}
			if _, err = db.db.ExecContext(ctx, `PRAGMA ignore_check_constraints=ON`); err != nil {
				t.Fatal(err)
			}
			if _, err = db.db.ExecContext(ctx, tc.statement); err != nil {
				t.Fatal(err)
			}
			db.Close()
			root.Close()
			path := filepath.Join(dir, "reportgen.yaml")
			base, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			policy := "\nsecurity:\n  disclosure:\n    audiences:\n      internal:\n        query:\n          allowed: true\n          private_repositories: true\n          fields:\n            full: [issue.id, issue.number, repository.id, repository.name, repository.owner, repository.archived]\n"
			if err = os.WriteFile(path, append(base, []byte(policy)...), 0600); err != nil {
				t.Fatal(err)
			}
			if tc.query == "issue" {
				out, err := QueryPolicyIssues(ctx, Options{Path: dir}, "app", "", 10)
				if Code(err) != tc.code || len(out.Items) != 0 {
					t.Fatal("invalid issue metadata accepted", err)
				}
			} else {
				out, err := QueryPolicyRepositories(ctx, Options{Path: dir}, "", 10)
				if Code(err) != tc.code || len(out.Items) != 0 {
					t.Fatal("invalid repository metadata accepted", err)
				}
			}
		})
	}
}

func TestPolicyIssueQueryDoesNotRevealHiddenChangesViaSnapshotMetadata(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app"}}); err != nil {
		t.Fatal(err)
	}
	opts := Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}
	source := issueSnapshot("label")
	first, err := SaveIssues(ctx, opts, source, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "reportgen.yaml")
	base, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	policy := []byte("\nsecurity:\n  disclosure:\n    audiences:\n      internal:\n        query:\n          allowed: true\n          private_repositories: true\n          fields:\n            full: [issue.id, issue.number, repository.id, repository.name, repository.owner]\n")
	if err = os.WriteFile(path, append(bytes.Clone(base), policy...), 0600); err != nil {
		t.Fatal(err)
	}
	before, err := QueryPolicyIssues(ctx, Options{Path: dir}, "app", "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, base, 0600); err != nil {
		t.Fatal(err)
	}
	source.Issues[0].Title = "A different hidden title"
	second, err := SaveIssues(ctx, opts, source, time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC))
	if err != nil || second.SnapshotID == first.SnapshotID {
		t.Fatal("fixture did not create a distinct raw snapshot", err)
	}
	if err = os.WriteFile(path, append(bytes.Clone(base), policy...), 0600); err != nil {
		t.Fatal(err)
	}
	after, err := QueryPolicyIssues(ctx, Options{Path: dir}, "app", "", 10)
	if err != nil {
		t.Fatal(err)
	}
	a, _ := json.Marshal(before)
	b, _ := json.Marshal(after)
	if !bytes.Equal(a, b) {
		t.Fatal("hidden change affected permitted output")
	}
	for _, id := range []string{first.SnapshotID, second.SnapshotID, strings.Repeat("0", 32)} {
		if result, err := QueryPolicyIssues(ctx, Options{Path: dir}, "app", id, 10); Code(err) != "POLICY_DENIED" || len(result.Items) != 0 {
			t.Fatal("raw snapshot lookup exposed existence", err)
		}
	}
}
