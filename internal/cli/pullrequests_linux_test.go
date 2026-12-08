//go:build linux

package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/agentiswho/reportgen/internal/pullrequests"
	"github.com/agentiswho/reportgen/internal/workspace"
	"github.com/santhosh-tekuri/jsonschema/v6"
)

func TestPullRequestPartialCollectionAndOfflineQuery(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	source := filepath.Join(bin, "fake.go")
	empty := `{"nodes":[],"pageInfo":{"hasNextPage":false,"endCursor":null}}`
	firstReview := `{"nodes":[{"id":"review_a","state":"CHANGES_REQUESTED","createdAt":"2026-01-01T00:00:00Z","submittedAt":"2026-01-01T01:00:00Z","author":{"login":"reviewer","__typename":"User"}}],"pageInfo":{"hasNextPage":true,"endCursor":"next-review"}}`
	secondReview := `{"nodes":[{"id":"review_b","state":"APPROVED","createdAt":"2026-01-02T00:00:00Z","submittedAt":"2026-01-02T01:00:00Z","author":null}],"pageInfo":{"hasNextPage":false,"endCursor":null}}`
	events := `{"nodes":[{"__typename":"ReviewRequestedEvent","id":"event_a","createdAt":"2026-01-01T01:00:00Z","requestedReviewer":null}],"pageInfo":{"hasNextPage":false,"endCursor":null}}`
	relations := func(reviews string) string {
		return `"labels":` + empty + `,"assignees":` + empty + `,"reviews":` + reviews + `,"reviewRequests":` + empty + `,"timelineItems":` + events
	}
	pr := `{"id":"PR_node","number":10,"title":"Example","state":"OPEN","isDraft":true,"reviewDecision":null,"baseRefName":"main","headRefName":"feature","createdAt":"2026-01-01T00:00:00Z","updatedAt":"2026-01-02T00:00:00Z","closedAt":null,"mergedAt":null,` + relations(firstReview) + `}`
	prefix := `{"data":{"viewer":{"databaseId":100},"repository":{"databaseId":101,"name":"app","nameWithOwner":"example/app","owner":{"login":"example"},`
	first := prefix + `"pullRequests":{"nodes":[` + pr + `],"pageInfo":{"hasNextPage":false,"endCursor":null}}}}}`
	more := prefix + `"pullRequest":{"id":"PR_node","number":10,` + relations(secondReview) + `}}}}`
	fake := fmt.Sprintf(`package main
import("encoding/json";"fmt";"io";"os";"strings")
func main(){
 if len(os.Args)>1&&os.Args[1]=="--version"{fmt.Println("gh version 2.106.1 (synthetic)");return};if len(os.Args)<3{os.Exit(1)}
 if strings.HasSuffix(os.Args[2],"/user"){fmt.Print("HTTP/1.1 200 OK\r\n\r\n{\"id\":100}");return}
 if os.Getenv("REPORTGEN_FAKE_DENY")=="1"{fmt.Print("HTTP/1.1 403 Forbidden\r\n\r\n{}");return}
 b,_:=io.ReadAll(os.Stdin);var req struct{Variables struct{Number int %s} %s};if json.Unmarshal(b,&req)!=nil{os.Exit(1)}
 body:=%q;if req.Variables.Number!=0{body=%q};fmt.Print("HTTP/1.1 200 OK\r\n\r\n"+body)
}`, "`json:\"number\"`", "`json:\"variables\"`", first, more)
	if err := os.WriteFile(source, []byte(fake), 0600); err != nil {
		t.Fatal(err)
	}
	for _, build := range [][]string{{"build", "-buildmode=exe", "-trimpath", "-o", filepath.Join(bin, "gh"), source}, {"build", "-buildmode=exe", "-trimpath", "-o", filepath.Join(bin, "reportgen"), "../../cmd/reportgen"}} {
		cmd := exec.Command("go", build...)
		cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOPROXY=off")
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("fixture build failed: %v %s", err, output)
		}
	}
	if err := os.Chmod(filepath.Join(bin, "gh"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	t.Setenv("GH_CONFIG_DIR", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	for _, key := range []string{"REPORTGEN_CONFIG", "REPORTGEN_WORKSPACE_NAME", "REPORTGEN_SOURCE_HOST", "REPORTGEN_ALLOW_EXTERNAL_PATHS", "REPORTGEN_ALLOW_REMOTE_ASSETS", "REPORTGEN_INCLUDE_PRIVATE_COMMENTS"} {
		value, present := os.LookupEnv(key)
		if err := os.Unsetenv(key); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if present {
				_ = os.Setenv(key, value)
			} else {
				_ = os.Unsetenv(key)
			}
		})
	}
	ctx := context.Background()
	if _, err := workspace.Initialize(ctx, workspace.Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app"}}); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) ([]byte, []byte, error) {
		cmd := exec.CommandContext(ctx, filepath.Join(bin, "reportgen"), args...)
		var out, errout bytes.Buffer
		cmd.Stdout = &out
		cmd.Stderr = &errout
		err := cmd.Run()
		return out.Bytes(), errout.Bytes(), err
	}
	out, errout, err := run("collect", "--workspace", dir, "--resource", "pull_requests", "--repo", "app", "--format", "json")
	exit, ok := err.(*exec.ExitError)
	if !ok || exit.ExitCode() != 7 || !strings.Contains(string(errout), "SOURCE_PARTIAL") {
		t.Fatal("partial collection was not explicit")
	}
	var info workspace.PullRequestCollectionInfo
	if json.Unmarshal(out, &info) != nil || info.Status != "partial" || info.SnapshotID == "" {
		t.Fatal("partial snapshot was not reported")
	}
	t.Setenv("REPORTGEN_FAKE_DENY", "1")
	if _, _, err = run("collect", "--workspace", dir, "--resource", "pull_requests", "--repo", "app", "--format", "json"); err == nil {
		t.Fatal("permission loss was accepted")
	}
	t.Setenv("PATH", t.TempDir())
	out, errout, err = run("query", "pull-requests", "--workspace", dir, "--repo", "app", "--format", "json")
	if err != nil {
		t.Fatalf("offline query failed: %v %s", err, errout)
	}
	var data workspace.PullRequestDataset
	if json.Unmarshal(out, &data) != nil || data.Status != "partial" || data.SchemaVersion != 2 || len(data.Items) != 1 || len(data.Items[0].Reviews) != 2 || len(data.Items[0].ReviewRequestEvents) != 1 || data.Items[0].ReviewRequestHistoryStatus != "collected" || data.Items[0].ClosingIssuesStatus != "not_collected" {
		t.Fatal("review evidence or partial status was lost")
	}
	var schemaDoc, value any
	if json.Unmarshal(pullrequests.DatasetSchema(), &schemaDoc) != nil || json.Unmarshal(out, &value) != nil {
		t.Fatal("invalid schema or JSON")
	}
	compiler := jsonschema.NewCompiler()
	if err = compiler.AddResource("https://reportgen.invalid/schema/pull-requests-dataset-v2.json", schemaDoc); err != nil {
		t.Fatal(err)
	}
	schema, err := compiler.Compile("https://reportgen.invalid/schema/pull-requests-dataset-v2.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = schema.Validate(value); err != nil {
		t.Fatal(err)
	}
	oldBytes, err := os.ReadFile("../pullrequests/dataset.v1.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	var oldDoc any
	if err := json.Unmarshal(oldBytes, &oldDoc); err != nil {
		t.Fatal(err)
	}
	const oldURL = "https://reportgen.invalid/schema/pull-requests-dataset-v1.json"
	if err := compiler.AddResource(oldURL, oldDoc); err != nil {
		t.Fatal(err)
	}
	oldSchema, err := compiler.Compile(oldURL)
	if err != nil {
		t.Fatal(err)
	}
	if oldSchema.Validate(value) == nil {
		t.Fatal("version 2 output unexpectedly satisfies the closed version 1 contract")
	}
	oldValue := value.(map[string]any)
	oldValue["schema_version"] = float64(1)
	for _, item := range oldValue["items"].([]any) {
		object := item.(map[string]any)
		delete(object, "review_dismissal_events")
		delete(object, "review_dismissal_history_status")
	}
	if err := oldSchema.Validate(oldValue); err != nil {
		t.Fatalf("legacy version 1 contract invalid: %v", err)
	}
}
