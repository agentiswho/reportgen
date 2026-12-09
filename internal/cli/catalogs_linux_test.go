//go:build linux

package cli

import (
	"bytes"
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/agentiswho/reportgen/internal/issues"
	"github.com/agentiswho/reportgen/internal/workspace"
	"modernc.org/sqlite"
)

var cliCatalogCancelRegistration sync.Once
var cliCatalogCancelRegistrationErr error
var cliCatalogCancelCallback atomic.Pointer[context.CancelFunc]

func TestCatalogCLICollectsScopedResourcesAndRejectsChangedViewer(t *testing.T) {
	cliCatalogCancelRegistration.Do(func() {
		cliCatalogCancelRegistrationErr = sqlite.RegisterScalarFunction("reportgen_test_cli_cancel_catalog", 0, func(*sqlite.FunctionContext, []driver.Value) (driver.Value, error) {
			if callback := cliCatalogCancelCallback.Load(); callback != nil {
				(*callback)()
			}
			return int64(0), nil
		})
	})
	if cliCatalogCancelRegistrationErr != nil {
		t.Fatal(cliCatalogCancelRegistrationErr)
	}
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	mode := filepath.Join(bin, "mode")
	source := filepath.Join(bin, "fake.go")
	fake := `package main
import("encoding/json";"fmt";"io";"os";"strings";"time")
func main(){
 if len(os.Args)>1&&os.Args[1]=="--version" {fmt.Println("gh version 2.106.1 (synthetic)");return}
 if len(os.Args)<3 {os.Exit(1)}
 if strings.HasSuffix(os.Args[2],"/user") {fmt.Print("HTTP/1.1 200 OK\r\n\r\n{\"id\":100}");return}
 data,_:=io.ReadAll(os.Stdin); query:=string(data); mode,_:=os.ReadFile(__MODE__)
 if string(mode)=="wait" {os.WriteFile(__MARKER__,[]byte("ready"),0600);fmt.Fprint(os.Stderr,"CONFIDENTIAL_STDERR_SENTINEL");time.Sleep(30*time.Second)}
 var req struct{Variables struct{After *string ` + "`" + `json:"after"` + "`" + `} ` + "`" + `json:"variables"` + "`" + `};if json.Unmarshal(data,&req)!=nil {os.Exit(1)}
 viewer:=100; page:=` + "`" + `{"hasNextPage":true,"endCursor":"next-page"}` + "`" + `
 if req.Variables.After!=nil {
  if *req.Variables.After!="next-page" {os.Exit(1)}
  page=` + "`" + `{"hasNextPage":false,"endCursor":null}` + "`" + `
  if string(mode)=="changed" {viewer=102}
  if string(mode)=="config" {f,e:=os.OpenFile(__CONFIG__,os.O_APPEND|os.O_WRONLY,0);if e!=nil {os.Exit(1)};_,e=f.WriteString("\ninvalid: [\n");f.Close();if e!=nil {os.Exit(1)}}
 }
 var node string
 switch {
 case strings.Contains(query,"catalog:labels"):node=` + "`" + `{"id":"labelA","name":"Unused","color":"ffffff","description":null,"isDefault":false,"createdAt":null,"updatedAt":null}` + "`" + `
 case strings.Contains(query,"catalog:issueTypes"):node=` + "`" + `{"id":"typeA","name":"Task","color":"BLUE","description":null,"isEnabled":false}` + "`" + `
 case strings.Contains(query,"catalog:milestones"):node=` + "`" + `{"id":"milestoneA","number":1,"title":"Release","description":null,"state":"OPEN","createdAt":"2026-01-01T00:00:00Z","updatedAt":"2026-01-02T00:00:00Z","closedAt":null,"dueOn":null,"openIssueCount":0,"closedIssueCount":3}` + "`" + `
 default:os.Exit(1)
 }
 if req.Variables.After!=nil {node=strings.Replace(node,"labelA","labelB",1);node=strings.Replace(node,"Unused","Second",1);node=strings.Replace(node,"typeA","typeB",1);node=strings.Replace(node,"milestoneA","milestoneB",1);node=strings.Replace(node,` + "`" + `"number":1` + "`" + `,` + "`" + `"number":2` + "`" + `,1)}
 body:=fmt.Sprintf(` + "`" + `{"data":{"viewer":{"databaseId":%d},"repository":{"databaseId":101,"name":"app","nameWithOwner":"example/app","owner":{"login":"example"},"catalog":{"pageInfo":%s,"nodes":[%s]}}}}` + "`" + `,viewer,page,node)
 fmt.Print("HTTP/1.1 200 OK\r\n\r\n"+body)
}`
	fake = strings.ReplaceAll(fake, "__MODE__", strconv.Quote(mode))
	marker := filepath.Join(bin, "marker")
	fake = strings.ReplaceAll(fake, "__MARKER__", strconv.Quote(marker))
	fake = strings.ReplaceAll(fake, "__CONFIG__", strconv.Quote(filepath.Join(dir, "reportgen.yaml")))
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
	if _, err := workspace.Initialize(ctx, workspace.Options{Path: dir, Owner: "example", OwnerType: "organization", Repositories: []string{"app", "other"}}); err != nil {
		t.Fatal(err)
	}
	issue := issues.Snapshot{Repository: issues.Repository{ID: "101", Owner: "example", Name: "app"}, TypeCapability: "unknown", Issues: []issues.Issue{{ID: "1", Number: 10, Title: "Example", State: "open", TypeStatus: "unknown", CreatedAt: "2026-01-01T00:00:00Z", UpdatedAt: "2026-01-02T00:00:00Z", Labels: []issues.Label{}, Assignees: []issues.Assignee{}}}}
	if _, err := workspace.SaveIssues(ctx, workspace.Options{Path: dir, Principal: &workspace.Principal{Host: "github.com", ID: "100"}}, issue, time.Now()); err != nil {
		t.Fatal(err)
	}
	var out, errout bytes.Buffer
	run := func(repo, resource string) int {
		out.Reset()
		errout.Reset()
		return Execute(ctx, []string{"collect", "--workspace", dir, "--repo", repo, "--resource", resource, "--format", "json"}, &out, &errout)
	}
	t.Setenv("PATH", t.TempDir())
	if code := run("other", "labels"); code == 0 || !strings.Contains(errout.String(), "SOURCE_NOT_RETAINED") || out.Len() != 0 {
		t.Fatal("unretained repository reached source", code)
	}
	t.Setenv("PATH", bin)
	for _, kind := range []string{"labels", "issue_types", "milestones"} {
		if code := run("app", kind); code != 7 || !strings.Contains(errout.String(), "SOURCE_PARTIAL") {
			t.Fatal("partial observation not reported", kind, code, errout.String())
		}
		var receipt workspace.CatalogCollectionInfo
		if err := json.Unmarshal(out.Bytes(), &receipt); err != nil || receipt.Count != 2 || receipt.SnapshotID == "" || receipt.Status != "pages_complete" || receipt.Consistency != "non_atomic" {
			t.Fatal("invalid catalog receipt", kind, err)
		}
	}
	if err := os.WriteFile(mode, []byte("wait"), 0600); err != nil {
		t.Fatal(err)
	}
	cancelCtx, cancel := context.WithCancel(ctx)
	done := make(chan int, 1)
	out.Reset()
	errout.Reset()
	go func() {
		done <- Execute(cancelCtx, []string{"collect", "--workspace", dir, "--repo", "app", "--resource", "labels", "--format", "json"}, &out, &errout)
	}()
	deadline := time.After(10 * time.Second)
	for {
		if _, err := os.Stat(marker); err == nil {
			break
		}
		select {
		case <-deadline:
			cancel()
			t.Fatal("source did not start")
		case <-time.After(10 * time.Millisecond):
		}
	}
	cancel()
	if code := <-done; code != 130 || out.Len() != 0 || !strings.Contains(errout.String(), "CANCELED") || strings.Contains(errout.String(), "CONFIDENTIAL_STDERR_SENTINEL") {
		t.Error("canceled catalog collection misreported", code, errout.String())
	}
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	timeoutCtx, releaseTimeout := context.WithTimeout(ctx, 3*time.Second)
	out.Reset()
	errout.Reset()
	codeTimeout := Execute(timeoutCtx, []string{"collect", "--workspace", dir, "--repo", "app", "--resource", "labels", "--format", "json"}, &out, &errout)
	releaseTimeout()
	if _, err := os.Stat(marker); err != nil {
		t.Fatal("deadline occurred before source request", err)
	}
	if codeTimeout != 1 || out.Len() != 0 || !strings.Contains(errout.String(), "DEADLINE_EXCEEDED") || strings.Contains(errout.String(), "CONFIDENTIAL_STDERR_SENTINEL") {
		t.Fatal("catalog deadline misreported", codeTimeout, errout.String())
	}
	if err := os.WriteFile(mode, []byte(""), 0600); err != nil {
		t.Fatal(err)
	}
	writeDB, err := sql.Open("sqlite", "file:"+filepath.Join(dir, ".reportgen", "store", "reportgen.db")+"?mode=rw")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = writeDB.Exec(`CREATE TRIGGER cancel_cli_catalog AFTER INSERT ON catalog_observations BEGIN SELECT reportgen_test_cli_cancel_catalog(); END`); err != nil {
		writeDB.Close()
		t.Fatal(err)
	}
	writeDB.Close()
	saveCtx, cancelSave := context.WithCancel(ctx)
	cliCatalogCancelCallback.Store(&cancelSave)
	out.Reset()
	errout.Reset()
	code := Execute(saveCtx, []string{"collect", "--workspace", dir, "--repo", "app", "--resource", "labels", "--format", "json"}, &out, &errout)
	cliCatalogCancelCallback.Store(nil)
	cancelSave()
	if code != 130 || out.Len() != 0 || !strings.Contains(errout.String(), "CANCELED") || strings.Contains(errout.String(), "CONFIDENTIAL_STDERR_SENTINEL") {
		t.Fatal("canceled catalog save misreported", code, errout.String())
	}
	deadlineSave, releaseSave := context.WithTimeout(ctx, 3*time.Second)
	var callbackReached atomic.Bool
	waitForDeadline := context.CancelFunc(func() { callbackReached.Store(true); <-deadlineSave.Done() })
	cliCatalogCancelCallback.Store(&waitForDeadline)
	out.Reset()
	errout.Reset()
	code = Execute(deadlineSave, []string{"collect", "--workspace", dir, "--repo", "app", "--resource", "labels", "--format", "json"}, &out, &errout)
	cliCatalogCancelCallback.Store(nil)
	releaseSave()
	if !callbackReached.Load() || code != 1 || out.Len() != 0 || !strings.Contains(errout.String(), "DEADLINE_EXCEEDED") {
		t.Fatal("catalog save deadline misreported", code, errout.String())
	}
	writeDB, err = sql.Open("sqlite", "file:"+filepath.Join(dir, ".reportgen", "store", "reportgen.db")+"?mode=rw")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = writeDB.Exec(`DROP TRIGGER cancel_cli_catalog`); err != nil {
		writeDB.Close()
		t.Fatal(err)
	}
	writeDB.Close()
	if err := os.WriteFile(mode, []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	if code := run("app", "labels"); code == 0 || !strings.Contains(errout.String(), "SOURCE_PRINCIPAL_MISMATCH") || out.Len() != 0 {
		t.Fatal("changed source principal accepted", code)
	}
	db, err := sql.Open("sqlite", "file:"+filepath.Join(dir, ".reportgen", "store", "reportgen.db")+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var count int
	if err = db.QueryRow(`SELECT count(*) FROM catalog_observations`).Scan(&count); err != nil || count != 3 {
		t.Fatal("failed collection wrote an observation", err)
	}
	if err = os.WriteFile(mode, []byte("config"), 0600); err != nil {
		t.Fatal(err)
	}
	if code := run("app", "labels"); code == 0 || out.Len() != 0 {
		t.Fatal("changed workspace configuration accepted", code)
	}
	if err = db.QueryRow(`SELECT count(*) FROM catalog_observations`).Scan(&count); err != nil || count != 3 {
		t.Fatal("workspace change wrote an observation", err)
	}
}
