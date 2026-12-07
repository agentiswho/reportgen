//go:build linux

package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/agentiswho/reportgen/internal/issues"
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
	if _, err := workspace.SaveIssues(ctx, workspace.Options{Path: dir, Principal: &workspace.Principal{Host: "github.com", ID: "100"}}, source, time.Now()); err != nil {
		t.Fatal(err)
	}
	file, err := os.OpenFile(filepath.Join(dir, "reportgen.yaml"), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, err = file.WriteString("\nsecurity:\n  disclosure:\n    audiences:\n      internal:\n        query:\n          allowed: true\n          private_repositories: true\n          fields:\n            full: [issue.id, issue.title, repository.name]\n")
	file.Close()
	if err != nil {
		t.Fatal(err)
	}
	var out, errout bytes.Buffer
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
