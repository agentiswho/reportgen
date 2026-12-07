//go:build linux

package cli

import (
	"bytes"
	"context"
	"debug/elf"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/agentiswho/reportgen/internal/issues"
	"github.com/agentiswho/reportgen/internal/workspace"
	"github.com/santhosh-tekuri/jsonschema/v6"
)

func TestIssueCollectionRestartAndOfflineQuery(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	source := filepath.Join(bin, "fake.go")
	fake := `package main
import("encoding/json";"fmt";"io";"os";"strings")
func main(){
 if len(os.Args)>1&&os.Args[1]=="--version"{fmt.Println("gh version 2.106.1 (synthetic)");return}
 if len(os.Args)<3{os.Exit(1)}
 if strings.HasSuffix(os.Args[2],"/user"){fmt.Print("HTTP/1.1 200 OK\r\n\r\n{\"id\":100}");return}
 data,_:=io.ReadAll(os.Stdin);var request struct{Variables struct{After *string ` + "`" + `json:"after"` + "`" + `} ` + "`" + `json:"variables"` + "`" + `};if json.Unmarshal(data,&request)!=nil{os.Exit(1)}
 issue:=` + "`" + `{"databaseId":1,"number":10,"title":"First","state":"OPEN","stateReason":null,"createdAt":"2026-01-01T00:00:00Z","updatedAt":"2026-01-02T00:00:00Z","closedAt":null,"issueType":null,"milestone":null,"labels":{"nodes":[],"pageInfo":{"hasNextPage":false,"endCursor":null}},"assignees":{"nodes":[],"pageInfo":{"hasNextPage":false,"endCursor":null}}}` + "`" + `
 nodes:=issue;page:=` + "`" + `{"hasNextPage":true,"endCursor":"next-page"}` + "`" + `
 if request.Variables.After!=nil {nodes=strings.Replace(issue,` + "`" + `"databaseId":1,"number":10,"title":"First"` + "`" + `,` + "`" + `"databaseId":2,"number":12,"title":"Second"` + "`" + `,1);page=` + "`" + `{"hasNextPage":false,"endCursor":null}` + "`" + `}
 body:=` + "`" + `{"data":{"viewer":{"databaseId":100},"repository":{"databaseId":101,"name":"app","nameWithOwner":"example/app","owner":{"login":"example"},"issues":{"nodes":[` + "`" + `+nodes+` + "`" + `],"pageInfo":` + "`" + `+page+` + "`" + `}}}}` + "`" + `
 fmt.Print("HTTP/1.1 200 OK\r\n\r\n"+body)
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
	executable := filepath.Join(bin, "gh")
	if err := os.Chmod(executable, 0700); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(executable)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm()&022 != 0 || info.Mode().Perm()&0111 == 0 {
		t.Fatalf("fake executable permissions %o", info.Mode().Perm())
	}
	if info.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
		t.Fatal("wrong executable owner")
	}
	obj, err := elf.Open(executable)
	if err != nil {
		t.Fatal("fixture is not ELF")
	}
	for _, program := range obj.Progs {
		if program.Type == elf.PT_INTERP || program.Type == elf.PT_DYNAMIC {
			t.Fatal("fixture executable is dynamically linked")
		}
	}
	obj.Close()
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
	if _, err := exec.LookPath("gh"); err != nil {
		t.Fatal("fixture not found in PATH")
	}
	ctx := context.Background()
	if _, err := workspace.Initialize(ctx, workspace.Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app"}}); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) ([]byte, error) {
		cmd := exec.CommandContext(ctx, filepath.Join(bin, "reportgen"), args...)
		return cmd.CombinedOutput()
	}
	if output, err := run("collect", "--workspace", dir, "--repo", "app", "--format", "json"); err != nil {
		t.Fatalf("collect failed: %v %s", err, output)
	}
	t.Setenv("PATH", t.TempDir())
	out, err := run("query", "issues", "--workspace", dir, "--repo", "app", "--limit", "1", "--format", "json")
	if err != nil {
		t.Fatalf("offline query failed: %v %s", err, out)
	}
	compiler := jsonschema.NewCompiler()
	var schemaDoc any
	if err := json.Unmarshal(issues.DatasetSchema(), &schemaDoc); err != nil {
		t.Fatal(err)
	}
	if err := compiler.AddResource("https://reportgen.invalid/schema/issues-dataset-v1.json", schemaDoc); err != nil {
		t.Fatal(err)
	}
	schema, err := compiler.Compile("https://reportgen.invalid/schema/issues-dataset-v1.json")
	if err != nil {
		t.Fatal(err)
	}
	var value any
	if err := json.Unmarshal(out, &value); err != nil {
		t.Fatal(err)
	}
	if err := schema.Validate(value); err != nil {
		t.Fatal(err)
	}
	var data workspace.IssueDataset
	if err := json.Unmarshal(out, &data); err != nil {
		t.Fatal(err)
	}
	if data.Returned != 1 || !data.HasMore || data.Items[0].Number != 10 || data.Status != "complete" || bytes.Contains(out, []byte("body")) {
		t.Fatal("offline bounded query did not preserve snapshot")
	}
}
