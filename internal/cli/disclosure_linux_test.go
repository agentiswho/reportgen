//go:build linux

package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/agentiswho/reportgen/internal/issues"
	"github.com/agentiswho/reportgen/internal/repositories"
	"github.com/agentiswho/reportgen/internal/workspace"
)

func TestCLIUsesPolicyFilteredIssueQuery(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := workspace.Initialize(ctx, workspace.Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app"}}); err != nil {
		t.Fatal(err)
	}
	source := issues.Snapshot{Repository: issues.Repository{ID: "101", Owner: "example", Name: "app"}, TypeCapability: "unknown", Issues: []issues.Issue{{ID: "1", Number: 10, Title: "Visible", State: "open", TypeStatus: "unknown", CreatedAt: "2026-01-01T00:00:00Z", UpdatedAt: "2026-01-02T00:00:00Z", Labels: []issues.Label{}, Assignees: []issues.Assignee{{ID: "30", Login: "CONFIDENTIAL_PERSON_SENTINEL"}}}}}
	saved, err := workspace.SaveIssues(ctx, workspace.Options{Path: dir, Principal: &workspace.Principal{Host: "github.com", ID: "100"}}, source, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	var out, errout bytes.Buffer
	args := []string{"query", "issues", "--workspace", dir, "--repo", "app", "--snapshot", saved.SnapshotID, "--format", "json"}
	if code := Execute(ctx, args, &out, &errout); code != 0 {
		t.Fatal("legacy snapshot query failed", code)
	}
	file, err := os.OpenFile(filepath.Join(dir, "reportgen.yaml"), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, err = file.WriteString("\nsecurity:\n  disclosure:\n    audiences:\n      internal:\n        query:\n          allowed: true\n          private_repositories: true\n          fields:\n            full: [issue.id, issue.number, issue.title, repository.name, repository.id, repository.owner]\n")
	file.Close()
	if err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errout.Reset()
	if code := Execute(ctx, args, &out, &errout); code == 0 || out.Len() != 0 || !strings.Contains(errout.String(), "POLICY_DENIED") {
		t.Fatal("raw snapshot selection was not denied", code)
	}
	out.Reset()
	errout.Reset()
	code := Execute(ctx, []string{"query", "issues", "--workspace", dir, "--repo", "app", "--format", "json"}, &out, &errout)
	if code != 0 {
		t.Fatalf("query failed: %d", code)
	}
	if strings.Contains(out.String(), "CONFIDENTIAL_PERSON_SENTINEL") {
		t.Fatal("denied assignee reached CLI")
	}
	var data workspace.PolicyIssueDataset
	if json.Unmarshal(out.Bytes(), &data) != nil || len(data.Items) != 1 || data.Items[0].Title == nil || *data.Items[0].Title != "Visible" || data.Items[0].Assignees != nil {
		t.Fatal("filtered output lost")
	}
}

func TestCLIUsesPolicyFilteredRepositoryQuery(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := workspace.Initialize(ctx, workspace.Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app*"}}); err != nil {
		t.Fatal(err)
	}
	source := repositories.Snapshot{Host: "github.com", Owner: "example", OwnerType: "organization", OwnerID: "99", Repositories: []repositories.Repository{{ID: "101", Owner: "example", Name: "app-public", URL: "https://github.com/example/app-public", Visibility: "public"}, {ID: "102", Owner: "example", Name: "app-private", URL: "https://github.com/example/app-private", Visibility: "private"}}}
	saved, err := workspace.SaveRepositories(ctx, workspace.Options{Path: dir, Principal: &workspace.Principal{Host: "github.com", ID: "100"}}, source, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	var out, errout bytes.Buffer
	args := []string{"query", "repositories", "--workspace", dir, "--run", saved.RunID, "--format", "json"}
	if code := Execute(ctx, args, &out, &errout); code != 0 {
		t.Fatal("legacy run query failed", code)
	}
	file, err := os.OpenFile(filepath.Join(dir, "reportgen.yaml"), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, err = file.WriteString("\nsecurity:\n  disclosure:\n    audiences:\n      internal:\n        query:\n          allowed: true\n          private_repositories: true\n          fields:\n            full: [repository.id, repository.name, repository.owner]\n")
	file.Close()
	if err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errout.Reset()
	if code := Execute(ctx, args, &out, &errout); code == 0 || out.Len() != 0 || !strings.Contains(errout.String(), "POLICY_DENIED") {
		t.Fatal("raw run selection was not denied", code)
	}
	out.Reset()
	errout.Reset()
	code := Execute(ctx, []string{"query", "repositories", "--workspace", dir, "--limit", "1", "--format", "json"}, &out, &errout)
	if code != 0 {
		t.Fatalf("query failed: %d", code)
	}
	var data workspace.PolicyRepositoryDataset
	if json.Unmarshal(out.Bytes(), &data) != nil || len(data.Items) != 1 || data.Items[0].ID == nil || *data.Items[0].ID != "101" || !data.HasMore {
		t.Fatal("filtered repository output lost")
	}
	if strings.Contains(out.String(), "app-private") {
		t.Fatal("private repository appeared in CLI output")
	}
	path := filepath.Join(dir, "reportgen.yaml")
	config, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, []byte(strings.Replace(string(config), "private_repositories: true", "private_repositories: false", 1)), 0600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errout.Reset()
	code = Execute(ctx, []string{"query", "repositories", "--workspace", dir, "--format", "json"}, &out, &errout)
	if code == 0 || out.Len() != 0 || !strings.Contains(errout.String(), "POLICY_VISIBILITY_UNKNOWN") {
		t.Fatal("stale visibility was not reported")
	}
}

func TestCLICollectsWithConfiguredPolicyAndQueriesOffline(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	src := filepath.Join(bin, "fake.go")
	fake := `package main
import("fmt";"os";"strings")
func main(){if len(os.Args)>1&&os.Args[1]=="--version"{fmt.Println("gh version 2.106.1 (synthetic)");return};if len(os.Args)<3{os.Exit(1)};if strings.HasSuffix(os.Args[2],"/user"){fmt.Print("HTTP/1.1 200 OK\r\n\r\n{\"id\":100}");return};fmt.Print("HTTP/1.1 200 OK\r\n\r\n"+` + "`" + `{"data":{"viewer":{"databaseId":100},"repository":{"databaseId":101,"name":"app","nameWithOwner":"example/app","owner":{"login":"example"},"issues":{"nodes":[{"databaseId":1,"number":10,"title":"Visible","state":"OPEN","stateReason":null,"createdAt":"2026-01-01T00:00:00Z","updatedAt":"2026-01-02T00:00:00Z","closedAt":null,"issueType":null,"milestone":null,"labels":{"nodes":[],"pageInfo":{"hasNextPage":false,"endCursor":null}},"assignees":{"nodes":[],"pageInfo":{"hasNextPage":false,"endCursor":null}}}],"pageInfo":{"hasNextPage":false,"endCursor":null}}}}}` + "`" + `)}
`
	if err := os.WriteFile(src, []byte(fake), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("go", "build", "-buildmode=exe", "-trimpath", "-o", filepath.Join(bin, "gh"), src)
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOPROXY=off")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("fake build failed: %v %s", err, output)
	}
	if err := os.Chmod(filepath.Join(bin, "gh"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	t.Setenv("GH_CONFIG_DIR", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	ctx := context.Background()
	if _, err := workspace.Initialize(ctx, workspace.Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app"}}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "reportgen.yaml")
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, err = file.WriteString("\nsecurity:\n  disclosure:\n    audiences:\n      internal:\n        collect:\n          allowed: true\n          private_repositories: true\n        query:\n          allowed: true\n          private_repositories: true\n          fields:\n            full: [issue.id, issue.number, issue.title, repository.name, repository.id, repository.owner]\n")
	file.Close()
	if err != nil {
		t.Fatal(err)
	}
	var out, errout bytes.Buffer
	code := Execute(ctx, []string{"collect", "--workspace", dir, "--repo", "app", "--format", "json"}, &out, &errout)
	if code != 0 {
		t.Fatalf("authorized collect failed: %d %s", code, errout.String())
	}
	var receipt map[string]any
	if json.Unmarshal(out.Bytes(), &receipt) != nil || len(receipt) != 1 || receipt["status"] != "complete" {
		t.Fatal("collection receipt disclosed metadata")
	}
	t.Setenv("PATH", t.TempDir())
	out.Reset()
	errout.Reset()
	code = Execute(ctx, []string{"query", "issues", "--workspace", dir, "--repo", "app", "--format", "json"}, &out, &errout)
	if code != 0 {
		t.Fatalf("offline policy query failed: %d", code)
	}
	var result workspace.PolicyIssueDataset
	if json.Unmarshal(out.Bytes(), &result) != nil || len(result.Items) != 1 || result.Items[0].Title == nil || *result.Items[0].Title != "Visible" {
		t.Fatal("collected snapshot was not queryable offline")
	}
	contents, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	contents = []byte(strings.Replace(string(contents), "collect:\n          allowed: true", "collect:\n          allowed: false", 1))
	if err = os.WriteFile(path, contents, 0600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errout.Reset()
	code = Execute(ctx, []string{"collect", "--workspace", dir, "--repo", "app", "--format", "json"}, &out, &errout)
	if code == 0 || out.Len() != 0 || !strings.Contains(errout.String(), "POLICY_DENIED") {
		t.Fatal("denied collect reached source or emitted data")
	}
}
