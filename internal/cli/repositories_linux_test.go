//go:build linux

package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/agentiswho/reportgen/internal/repositories"
	"github.com/agentiswho/reportgen/internal/workspace"
	"github.com/santhosh-tekuri/jsonschema/v6"
)

func TestRepositoryDiscoveryDryRunAndRestart(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	source := filepath.Join(bin, "fake.go")
	fake := `package main
import("bytes";"fmt";"io";"os";"strings")
func main(){
 if len(os.Args)>1&&os.Args[1]=="--version"{fmt.Println("gh version 2.106.1 (synthetic)");return};if len(os.Args)<3{os.Exit(1)}
 if strings.HasSuffix(os.Args[2],"/user"){fmt.Print("HTTP/1.1 200 OK\r\n\r\n{\"id\":100}");return}
 if strings.Contains(os.Args[2],"/orgs/example/repos?"){fmt.Print("HTTP/1.1 200 OK\r\nLink: <https://outside.example/organizations/101/repos?type=public&sort=full_name&direction=asc&per_page=100&page=2>; rel=\"next\"\r\n\r\n[{\"id\":201,\"name\":\"app-one\",\"full_name\":\"example/app-one\",\"private\":false,\"owner\":{\"id\":101,\"login\":\"example\"}}]");return}
 b,_:=io.ReadAll(os.Stdin);var body string
 if bytes.Contains(b,[]byte("owner:organization")){body=` + "`" + `{"data":{"viewer":{"databaseId":100},"owner":{"__typename":"Organization","databaseId":101,"login":"example","repositories":{"nodes":[{"databaseId":201,"name":"app-one"},{"databaseId":202,"name":"excluded"}],"pageInfo":{"hasNextPage":false,"endCursor":null}}}}}` + "`" + `
 }else if bytes.Contains(b,[]byte("repository(owner:")){body=` + "`" + `{"data":{"viewer":{"databaseId":100},"repository":{"databaseId":201,"name":"app-one","nameWithOwner":"example/app-one","visibility":"PUBLIC","isArchived":false,"url":"https://github.com/example/app-one","owner":{"__typename":"Organization","databaseId":101,"login":"example"}}}}` + "`" + `
 }else{os.Exit(1)};fmt.Print("HTTP/1.1 200 OK\r\n\r\n"+body)
}`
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
	if _, err := workspace.Initialize(ctx, workspace.Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app*"}}); err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(dir, ".reportgen", "store", "reportgen.db")
	before, err := os.ReadFile(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	statBefore, err := os.Stat(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) ([]byte, error) {
		return exec.CommandContext(ctx, filepath.Join(bin, "reportgen"), args...).CombinedOutput()
	}
	output, err := run("collect", "--workspace", dir, "--resource", "repositories", "--dry-run", "--format", "json")
	if err != nil {
		t.Fatalf("dry run failed: %v %s", err, output)
	}
	var preview struct {
		DryRun bool   `json:"dry_run"`
		Status string `json:"status"`
		Data   struct {
			Repositories []struct {
				Name string `json:"name"`
			} `json:"repositories"`
		} `json:"data"`
	}
	if json.Unmarshal(output, &preview) != nil || !preview.DryRun || preview.Status != "complete" || len(preview.Data.Repositories) != 1 || preview.Data.Repositories[0].Name != "app-one" {
		t.Fatal("wrong dry-run result")
	}
	after, err := os.ReadFile(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	statAfter, err := os.Stat(dbPath)
	if err != nil || !bytes.Equal(before, after) || !statBefore.ModTime().Equal(statAfter.ModTime()) {
		t.Fatal("dry run changed database")
	}
	if _, err = os.Stat(dbPath + "-journal"); !os.IsNotExist(err) {
		t.Fatal("dry run left a journal")
	}
	if output, err = run("collect", "--workspace", dir, "--resource", "repositories", "--format", "json"); err != nil {
		t.Fatalf("collect failed: %v %s", err, output)
	}
	t.Setenv("PATH", t.TempDir())
	output, err = run("query", "repositories", "--workspace", dir, "--format", "json")
	if err != nil {
		t.Fatalf("offline query failed: %v %s", err, output)
	}
	var result workspace.RepositoryDataset
	if json.Unmarshal(output, &result) != nil || len(result.Repositories) != 1 || result.Repositories[0].Name != "app-one" {
		t.Fatal("repository discovery was not durable after restart")
	}
	var schemaDoc, value any
	if json.Unmarshal(repositories.DatasetSchema(), &schemaDoc) != nil || json.Unmarshal(output, &value) != nil {
		t.Fatal("schema or output is invalid JSON")
	}
	compiler := jsonschema.NewCompiler()
	if err = compiler.AddResource("https://reportgen.invalid/schema/repositories-dataset-v1.json", schemaDoc); err != nil {
		t.Fatal(err)
	}
	schema, err := compiler.Compile("https://reportgen.invalid/schema/repositories-dataset-v1.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = schema.Validate(value); err != nil {
		t.Fatal(err)
	}
	allDir := t.TempDir()
	if err = os.Chmod(allDir, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err = workspace.Initialize(ctx, workspace.Options{Path: allDir, Owner: "example", OwnerType: "organization", Repositories: []string{"*"}}); err != nil {
		t.Fatal(err)
	}
	allDB := filepath.Join(allDir, ".reportgen", "store", "reportgen.db")
	original, err := os.ReadFile(allDB)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	if _, err = run("collect", "--workspace", allDir, "--resource", "repositories", "--dry-run", "--format", "json"); err == nil {
		t.Fatal("unsafe next-page host accepted")
	}
	unchanged, err := os.ReadFile(allDB)
	if err != nil || !bytes.Equal(original, unchanged) {
		t.Fatal("failed dry-run changed database")
	}
}
