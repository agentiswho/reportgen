//go:build linux

package cli

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/agentiswho/reportgen/internal/issues"
	"github.com/agentiswho/reportgen/internal/workspace"
)

func TestTimelineCollectionRequiresRetainedIssueAndReportsCoverage(t *testing.T) {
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
 data,_:=io.ReadAll(os.Stdin);if !strings.Contains(string(data),"timelineItems"){os.Exit(1)}
 var req struct{Variables struct{After *string ` + "`" + `json:"after"` + "`" + `;Since *string ` + "`" + `json:"since"` + "`" + `} ` + "`" + `json:"variables"` + "`" + `}
 if json.Unmarshal(data,&req)!=nil || req.Variables.Since==nil{os.Exit(1)}
 viewer:=100; node:=` + "`" + `{"__typename":"ClosedEvent","id":"eventA","createdAt":"2026-01-01T00:00:00Z"}` + "`" + `;page:=` + "`" + `{"hasNextPage":true,"endCursor":"next-page"}` + "`" + `
 if req.Variables.After!=nil {
  if *req.Variables.After!="next-page"{os.Exit(1)}
  node=` + "`" + `{"__typename":"ReopenedEvent","id":"eventB","createdAt":"2026-01-02T00:00:00Z"}` + "`" + `;page=` + "`" + `{"hasNextPage":false,"endCursor":null}` + "`" + `
  if strings.HasPrefix(*req.Variables.Since,"2025-"){viewer=101}
  if strings.HasPrefix(*req.Variables.Since,"2024-") { f,e:=os.OpenFile(__CONFIG_PATH__,os.O_APPEND|os.O_WRONLY,0);if e!=nil{os.Exit(1)};_,e=f.WriteString("\ninvalid: [\n");f.Close();if e!=nil{os.Exit(1)} }
 }
 body:=fmt.Sprintf(` + "`" + `{"data":{"viewer":{"databaseId":%d},"repository":{"databaseId":101,"name":"app","nameWithOwner":"example/app","owner":{"login":"example"},"issue":{"databaseId":1,"number":10,"timelineItems":{"pageInfo":%s,"nodes":[%s]}}}}}` + "`" + `,viewer,page,node)
 fmt.Print("HTTP/1.1 200 OK\r\n\r\n"+body)
}`
	fake = strings.ReplaceAll(fake, "__CONFIG_PATH__", strconv.Quote(filepath.Join(dir, "reportgen.yaml")))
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
	if _, err := workspace.Initialize(ctx, workspace.Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app"}}); err != nil {
		t.Fatal(err)
	}
	issue := issues.Snapshot{Repository: issues.Repository{ID: "101", Owner: "example", Name: "app"}, TypeCapability: "unknown", Issues: []issues.Issue{{ID: "1", Number: 10, Title: "Example", State: "open", TypeStatus: "unknown", CreatedAt: "2026-01-01T00:00:00Z", UpdatedAt: "2026-01-02T00:00:00Z", Labels: []issues.Label{}, Assignees: []issues.Assignee{}}}}
	if _, err := workspace.SaveIssues(ctx, workspace.Options{Path: dir, Principal: &workspace.Principal{Host: "github.com", ID: "100"}}, issue, time.Now()); err != nil {
		t.Fatal(err)
	}
	args := []string{"collect", "--workspace", dir, "--resource", "events", "--repo", "app", "--issue", "11", "--format", "json"}
	var out, errout bytes.Buffer
	t.Setenv("PATH", t.TempDir())
	if code := Execute(ctx, args, &out, &errout); code == 0 || !strings.Contains(errout.String(), "SOURCE_NOT_RETAINED") || out.Len() != 0 {
		t.Fatal("unretained Issue reached source", code)
	}
	args[8] = "10"
	args = append(args, "--since", "2026-01-01T00:00:00Z")
	out.Reset()
	errout.Reset()
	t.Setenv("PATH", bin)
	started := time.Now().UTC()
	if code := Execute(ctx, args, &out, &errout); code != 7 || !strings.Contains(errout.String(), "SOURCE_PARTIAL") {
		t.Fatal("partial coverage not reported", code, errout.String())
	}
	var receipt workspace.TimelineCollectionInfo
	if err := json.Unmarshal(out.Bytes(), &receipt); err != nil || receipt.RunID == "" || receipt.Count != 2 || receipt.Coverage != "selected_types_only" {
		t.Fatal("timeline receipt invalid", err)
	}
	db, err := sql.Open("sqlite", "file:"+filepath.Join(dir, ".reportgen", "store", "reportgen.db")+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var since, observed string
	var count int
	if err = db.QueryRow(`SELECT since,observed_at FROM timeline_event_runs WHERE id=?`, receipt.RunID).Scan(&since, &observed); err != nil || since != "2026-01-01T00:00:00Z" {
		t.Fatal("run scope was not retained", err)
	}
	when, err := time.Parse(time.RFC3339Nano, observed)
	if err != nil || when.Before(started) || when.After(time.Now().UTC()) {
		t.Fatal("observation time invalid", err)
	}
	if err = db.QueryRow(`SELECT count(*) FROM timeline_event_run_items WHERE run_id=?`, receipt.RunID).Scan(&count); err != nil || count != 2 {
		t.Fatal("pagination was not retained", err)
	}
	args[len(args)-1] = "2025-01-01T00:00:00Z"
	out.Reset()
	errout.Reset()
	if code := Execute(ctx, args, &out, &errout); code == 0 || !strings.Contains(errout.String(), "SOURCE_PRINCIPAL_MISMATCH") || out.Len() != 0 {
		t.Fatal("changed principal was accepted", code)
	}
	if err = db.QueryRow(`SELECT count(*) FROM timeline_event_runs`).Scan(&count); err != nil || count != 1 {
		t.Fatal("partial failure wrote a run", err)
	}
	args[len(args)-1] = "2024-01-01T00:00:00Z"
	out.Reset()
	errout.Reset()
	if code := Execute(ctx, args, &out, &errout); code == 0 || out.Len() != 0 {
		t.Fatal("changed workspace was accepted", code)
	}
	if err = db.QueryRow(`SELECT count(*) FROM timeline_event_runs`).Scan(&count); err != nil || count != 1 {
		t.Fatal("workspace change wrote a run", err)
	}
}
