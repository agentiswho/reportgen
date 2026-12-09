//go:build linux

package workspace

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/agentiswho/reportgen/internal/repositories"
	"github.com/santhosh-tekuri/jsonschema/v6"
)

func TestPolicyRepositoryQueryFailsClosedOnStaleVisibility(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app*"}}); err != nil {
		t.Fatal(err)
	}
	source := repositorySnapshot("app-public")
	source.Repositories[0].Visibility = "public"
	source.Repositories = append(source.Repositories, repositories.Repository{ID: "102", Owner: "example", Name: "app-CONFIDENTIAL_PRIVATE_SENTINEL", URL: "https://github.com/example/app-CONFIDENTIAL_PRIVATE_SENTINEL", Visibility: "private"})
	saved, err := SaveRepositories(ctx, Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}, source, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "reportgen.yaml")
	base, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	policy := "\nsecurity:\n  disclosure:\n    audiences:\n      internal:\n        query:\n          allowed: true\n          private_repositories: false\n          fields:\n            full: [repository.id, repository.name, repository.owner]\n"
	if err = os.WriteFile(path, append(base, []byte(policy)...), 0600); err != nil {
		t.Fatal(err)
	}
	for _, run := range []string{""} {
		if result, e := QueryPolicyRepositories(ctx, Options{Path: dir}, run, 1); Code(e) != "POLICY_VISIBILITY_UNKNOWN" || len(result.Items) != 0 {
			t.Fatal("stale visibility treated as current or run existence leaked")
		}
	}
	all := strings.Replace(policy, "private_repositories: false", "private_repositories: true", 1)
	if err = os.WriteFile(path, append(base, []byte(all)...), 0600); err != nil {
		t.Fatal(err)
	}
	out, err := QueryPolicyRepositories(ctx, Options{Path: dir}, "", 1)
	if err != nil || len(out.Items) != 1 || !out.HasMore || out.Items[0].ID == nil || *out.Items[0].ID != "101" || out.Items[0].Name == nil || *out.Items[0].Name != "app-public" || out.Items[0].URL != nil {
		t.Fatal("permitted repository projection failed")
	}
	raw, err := json.Marshal(out)
	if err != nil || strings.Contains(string(raw), "CONFIDENTIAL_") || strings.Contains(string(raw), "github.com") {
		t.Fatal("denied metadata leaked")
	}
	var doc, value any
	if json.Unmarshal(PolicyRepositoriesSchema(), &doc) != nil || json.Unmarshal(raw, &value) != nil {
		t.Fatal("invalid schema or result")
	}
	compiler := jsonschema.NewCompiler()
	if err = compiler.AddResource("https://reportgen.invalid/schema/policy-repositories-v1.json", doc); err != nil {
		t.Fatal(err)
	}
	schema, err := compiler.Compile("https://reportgen.invalid/schema/policy-repositories-v1.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = schema.Validate(value); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, append(base, []byte("\nsecurity:\n  disclosure: {}\n")...), 0600); err != nil {
		t.Fatal(err)
	}
	for _, run := range []string{saved.RunID, strings.Repeat("0", 32)} {
		if got, e := QueryPolicyRepositories(ctx, Options{Path: dir}, run, 1); Code(e) != "POLICY_DENIED" || len(got.Items) != 0 {
			t.Fatal("denied caller distinguished run existence")
		}
	}
}
func TestPolicyRepositoryQueryRejectsForgedURL(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app"}}); err != nil {
		t.Fatal(err)
	}
	saved, err := SaveRepositories(ctx, Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}, repositorySnapshot("app"), time.Now())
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
	if _, err = db.db.ExecContext(ctx, "UPDATE repository_run_items SET url='https://example.invalid/forged' WHERE run_id=?", saved.RunID); err != nil {
		t.Fatal(err)
	}
	db.Close()
	root.Close()
	file, err := os.OpenFile(filepath.Join(dir, "reportgen.yaml"), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, err = file.WriteString("\nsecurity:\n  disclosure:\n    audiences:\n      internal:\n        query:\n          allowed: true\n          private_repositories: true\n          fields:\n            full: [repository.id, repository.name, repository.owner, repository.url]\n")
	file.Close()
	if err != nil {
		t.Fatal(err)
	}
	if out, err := QueryPolicyRepositories(ctx, Options{Path: dir}, "", 10); Code(err) != "DATABASE_ERROR" || len(out.Items) != 0 {
		t.Fatal("forged repository URL accepted")
	}
	root, err = os.OpenRoot(filepath.Join(dir, ".reportgen", "store"))
	if err != nil {
		t.Fatal(err)
	}
	db, err = openDatabase(ctx, root, false, time.Second)
	if err != nil {
		root.Close()
		t.Fatal(err)
	}
	if _, err = db.db.ExecContext(ctx, "UPDATE repository_run_items SET url='https://github.com/example/app', visibility='unknown' WHERE run_id=?", saved.RunID); err != nil {
		t.Fatal(err)
	}
	db.Close()
	root.Close()
	if out, err := QueryPolicyRepositories(ctx, Options{Path: dir}, "", 10); err != nil || len(out.Items) != 1 || out.Items[0].Visibility != nil {
		t.Fatal("denied visibility affected result", err)
	}
	path := filepath.Join(dir, "reportgen.yaml")
	config, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	config = []byte(strings.Replace(string(config), "repository.owner, repository.url]", "repository.owner, repository.url, repository.visibility]", 1))
	if err = os.WriteFile(path, config, 0600); err != nil {
		t.Fatal(err)
	}
	if out, err := QueryPolicyRepositories(ctx, Options{Path: dir}, "", 10); Code(err) != "DATABASE_ERROR" || len(out.Items) != 0 {
		t.Fatal("invalid disclosed visibility accepted")
	}
}

func TestPublicOnlyQueryDoesNotRevealPrivateOnlyRun(t *testing.T) {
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
	path := filepath.Join(dir, "reportgen.yaml")
	base, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	policy := "\nsecurity:\n  disclosure:\n    audiences:\n      internal:\n        query:\n          allowed: true\n          private_repositories: false\n          fields:\n            full: [repository.id]\n"
	if err = os.WriteFile(path, append(base, []byte(policy)...), 0600); err != nil {
		t.Fatal(err)
	}
	before, e := QueryPolicyRepositories(ctx, Options{Path: dir}, "", 10)
	if Code(e) != "POLICY_VISIBILITY_UNKNOWN" || len(before.Items) != 0 {
		t.Fatal("missing run leaked")
	}
	if err = os.WriteFile(path, base, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = SaveRepositories(ctx, opts, repositorySnapshot("app"), time.Now()); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, append(base, []byte(policy)...), 0600); err != nil {
		t.Fatal(err)
	}
	after, e := QueryPolicyRepositories(ctx, Options{Path: dir}, "", 10)
	if Code(e) != "POLICY_VISIBILITY_UNKNOWN" || len(after.Items) != 0 {
		t.Fatal("private-only run leaked")
	}
}

func TestDeniedRepositoryFieldsDoNotAffectQueryOrDiagnostics(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app*"}}); err != nil {
		t.Fatal(err)
	}
	source := repositorySnapshot("app-one")
	source.Repositories = append(source.Repositories, repositories.Repository{ID: "102", Owner: "example", Name: "app-two", URL: "https://github.com/example/app-two", Visibility: "private"})
	_, err := SaveRepositories(ctx, Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}, source, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "reportgen.yaml")
	base, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	policy := "\nsecurity:\n  disclosure:\n    audiences:\n      internal:\n        query:\n          allowed: true\n          private_repositories: true\n          fields:\n            full: [repository.id, repository.name, repository.owner]\n"
	if err = os.WriteFile(path, append(base, []byte(policy)...), 0600); err != nil {
		t.Fatal(err)
	}
	before, err := QueryPolicyRepositories(ctx, Options{Path: dir}, "", 1)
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
	if _, err = db.db.ExecContext(ctx, `PRAGMA ignore_check_constraints=ON`); err != nil {
		t.Fatal(err)
	}
	if _, err = db.db.ExecContext(ctx, `UPDATE repository_run_items SET url=?,visibility='unknown',archived=77`, strings.Repeat("x", 4096)); err != nil {
		t.Fatal(err)
	}
	db.Close()
	root.Close()
	after, err := QueryPolicyRepositories(ctx, Options{Path: dir}, "", 1)
	if err != nil {
		t.Fatal("denied field affected result", err)
	}
	a, _ := json.Marshal(before)
	b, _ := json.Marshal(after)
	if string(a) != string(b) {
		t.Fatal("denied field affected output")
	}
}

func TestPolicyRepositoryQueryRequiresIdentityGrants(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app"}}); err != nil {
		t.Fatal(err)
	}
	saved, err := SaveRepositories(ctx, Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}, repositorySnapshot("app"), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "reportgen.yaml")
	base, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, fields := range []string{"repository.name, repository.owner", "repository.id, repository.owner", "repository.id, repository.name"} {
		policy := "\nsecurity:\n  disclosure:\n    audiences:\n      internal:\n        query:\n          allowed: true\n          private_repositories: true\n          fields:\n            full: [" + fields + "]\n"
		if err = os.WriteFile(path, append(base, []byte(policy)...), 0600); err != nil {
			t.Fatal(err)
		}
		for _, run := range []string{"", saved.RunID, strings.Repeat("0", 32)} {
			if out, err := QueryPolicyRepositories(ctx, Options{Path: dir}, run, 1); Code(err) != "POLICY_DENIED" || len(out.Items) != 0 {
				t.Fatal("hidden repository identity could be probed", err)
			}
		}
	}
}

func TestPolicyRepositoryQueryHidesRunMetadata(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app"}}); err != nil {
		t.Fatal(err)
	}
	opts := Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}
	source := repositorySnapshot("app")
	first, err := SaveRepositories(ctx, opts, source, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "reportgen.yaml")
	base, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	policy := []byte("\nsecurity:\n  disclosure:\n    audiences:\n      internal:\n        query:\n          allowed: true\n          private_repositories: true\n          fields:\n            full: [repository.id, repository.name, repository.owner]\n")
	if err = os.WriteFile(path, append(bytes.Clone(base), policy...), 0600); err != nil {
		t.Fatal(err)
	}
	before, err := QueryPolicyRepositories(ctx, Options{Path: dir}, "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, base, 0600); err != nil {
		t.Fatal(err)
	}
	source.Repositories[0].Archived = !source.Repositories[0].Archived
	second, err := SaveRepositories(ctx, opts, source, time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC))
	if err != nil || second.RunID == first.RunID {
		t.Fatal("fixture did not create distinct runs", err)
	}
	if err = os.WriteFile(path, append(bytes.Clone(base), policy...), 0600); err != nil {
		t.Fatal(err)
	}
	after, err := QueryPolicyRepositories(ctx, Options{Path: dir}, "", 10)
	if err != nil {
		t.Fatal(err)
	}
	a, _ := json.Marshal(before)
	b, _ := json.Marshal(after)
	if !bytes.Equal(a, b) {
		t.Fatal("run metadata changed permitted output")
	}
	for _, id := range []string{first.RunID, second.RunID, strings.Repeat("0", 32)} {
		if got, err := QueryPolicyRepositories(ctx, Options{Path: dir}, id, 10); Code(err) != "POLICY_DENIED" || len(got.Items) != 0 {
			t.Fatal("run lookup exposed existence", err)
		}
	}
}
