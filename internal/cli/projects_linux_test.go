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

	"github.com/agentiswho/reportgen/internal/workspace"
)

func TestProjectCollectionChecksScopeAndReportsPartial(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	source := filepath.Join(bin, "fake.go")
	fake := `package main
import("fmt";"io";"os";"strings")
func main(){
 if len(os.Args)>1&&os.Args[1]=="--version"{fmt.Println("gh version 2.106.1 (synthetic)");return}
 if len(os.Args)<3{os.Exit(1)}
 if strings.HasSuffix(os.Args[2],"/user"){fmt.Print("HTTP/1.1 200 OK\r\n\r\n{\"id\":100}");return}
 data,_:=io.ReadAll(os.Stdin)
 if !strings.Contains(string(data),"projectV2") {os.Exit(1)}
 body:=` + "`" + `{"data":{"viewer":{"databaseId":100},"user":{"projectV2":{"id":"projectA","number":7,"title":"Roadmap","shortDescription":null,"url":"https://github.com/users/example/projects/7","closed":false,"createdAt":"2026-01-01T00:00:00Z","updatedAt":"2026-01-02T00:00:00Z","owner":{"__typename":"User","login":"example"},"fields":{"nodes":[{"__typename":"ProjectV2FutureField"}],"pageInfo":{"hasNextPage":false,"endCursor":null}}}}}}` + "`" + `
 if strings.Contains(string(data), "\"number\":8") { body=strings.ReplaceAll(body, "\"number\":7", "\"number\":8"); body=strings.ReplaceAll(body,"/projects/7","/projects/8"); body=strings.ReplaceAll(body,"projectA","projectB"); body=strings.ReplaceAll(body, ` + "`" + `{"__typename":"ProjectV2FutureField"}` + "`" + `, "") }
 fmt.Print("HTTP/1.1 200 OK\r\n\r\n"+body)
}`
	if err := os.WriteFile(source, []byte(fake), 0600); err != nil {
		t.Fatal(err)
	}
	build := exec.Command("go", "build", "-buildmode=exe", "-trimpath", "-o", filepath.Join(bin, "gh"), source)
	build.Env = append(os.Environ(), "CGO_ENABLED=0", "GOPROXY=off")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("fake build failed: %v %s", err, out)
	}
	if err := os.Chmod(filepath.Join(bin, "gh"), 0700); err != nil {
		t.Fatal(err)
	}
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
	if _, err := workspace.Initialize(ctx, workspace.Options{Path: dir, Owner: "example", OwnerType: "user", Projects: []int{7, 8}}); err != nil {
		t.Fatal(err)
	}
	var out, errout bytes.Buffer
	args := []string{"collect", "--workspace", dir, "--resource", "projects", "--project-owner", "example", "--project-owner-type", "user", "--project-number", "9", "--format", "json"}
	t.Setenv("PATH", t.TempDir())
	if code := Execute(ctx, args, &out, &errout); code == 0 || !bytes.Contains(errout.Bytes(), []byte("WORKSPACE_SCOPE_MISMATCH")) {
		t.Fatal("unconfigured Project reached source", code)
	}
	args[10] = "7"
	out.Reset()
	errout.Reset()
	t.Setenv("PATH", bin)
	if code := Execute(ctx, args, &out, &errout); code != 7 || !bytes.Contains(errout.Bytes(), []byte("SOURCE_PARTIAL")) {
		t.Fatalf("collect failed: %d %s", code, errout.String())
	}
	var receipt workspace.ProjectCollectionInfo
	if err := json.Unmarshal(out.Bytes(), &receipt); err != nil || receipt.Status != "partial" || receipt.ObservationConsistency != "non_atomic" || receipt.SnapshotID == "" || receipt.Reused {
		t.Fatal("partial receipt invalid", err)
	}
	out.Reset()
	errout.Reset()
	if code := Execute(ctx, args, &out, &errout); code != 7 || !bytes.Contains(errout.Bytes(), []byte("SOURCE_PARTIAL")) {
		t.Fatalf("repeat failed: %d %s", code, errout.String())
	}
	var repeat workspace.ProjectCollectionInfo
	if err := json.Unmarshal(out.Bytes(), &repeat); err != nil || !repeat.Reused || repeat.SnapshotID != receipt.SnapshotID || repeat.Status != "partial" || repeat.ObservationConsistency != "non_atomic" {
		t.Fatal("schema not retained", err)
	}
	args[12] = "text"
	out.Reset()
	errout.Reset()
	if code := Execute(ctx, args, &out, &errout); code != 7 || !bytes.Contains(out.Bytes(), []byte(`"status": "partial"`)) || !bytes.Contains(out.Bytes(), []byte(`"observation_consistency": "non_atomic"`)) {
		t.Fatal("text partial was not reported", code)
	}
	args[10] = "8"
	args[12] = "json"
	out.Reset()
	errout.Reset()
	if code := Execute(ctx, args, &out, &errout); code != 0 {
		t.Fatalf("complete collect failed: %d %s", code, errout.String())
	}
	var complete workspace.ProjectCollectionInfo
	if err := json.Unmarshal(out.Bytes(), &complete); err != nil || complete.Status != "complete" || complete.ObservationConsistency != "non_atomic" || complete.SnapshotID == "" {
		t.Fatal("complete receipt invalid", err)
	}
}
