//go:build linux

package comments

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/agentiswho/reportgen/internal/github"
)

// TestVerifiedCollectionThroughGH uses a synthetic, static gh executable to
// exercise the real transport and parser without credentials or network access.
func TestVerifiedCollectionThroughGH(t *testing.T) {
	dir := t.TempDir()
	program := `package main
import("encoding/json";"fmt";"io";"os")
func main(){
 if len(os.Args)>1 && os.Args[1]=="--version" {fmt.Println("gh version 2.106.1 (synthetic)");return}
 f,e:=os.OpenFile(os.Getenv("REPORTGEN_FAKE_CALLS"),os.O_CREATE|os.O_APPEND|os.O_WRONLY,0600);if e!=nil{os.Exit(1)};f.WriteString("x");f.Close()
 data,e:=io.ReadAll(os.Stdin);if e!=nil{os.Exit(1)}
 var q struct{Variables struct{Owner string ` + "`json:\"owner\"`" + `;Repository string ` + "`json:\"repository\"`" + `;Number int ` + "`json:\"number\"`" + `;After *string ` + "`json:\"after\"`" + `} ` + "`json:\"variables\"`" + `}
 if json.Unmarshal(data,&q)!=nil || q.Variables.Owner!="example" || q.Variables.Repository!="app" || q.Variables.Number!=10 {os.Exit(2)}
 node:=` + "`" + `{"databaseId":10,"body":"synthetic comment","createdAt":"2026-01-01T00:00:00Z","updatedAt":"2026-01-02T00:00:00Z"}` + "`" + `
 info:=` + "`" + `{"hasNextPage":true,"endCursor":"next"}` + "`" + `
 if q.Variables.After!=nil {if *q.Variables.After!="next"{os.Exit(3)};node=` + "`" + `{"databaseId":20,"body":"second comment","createdAt":"2026-01-01T00:00:00Z","updatedAt":"2026-01-02T00:00:00Z"}` + "`" + `;info=` + "`" + `{"hasNextPage":false,"endCursor":null}` + "`" + `}
 fmt.Print("HTTP/2.0 200 OK\r\nContent-Type: application/json\r\n\r\n",` + "`" + `{"data":{"viewer":{"databaseId":7},"repository":{"databaseId":5,"name":"app","nameWithOwner":"example/app","owner":{"login":"example"},"issue":{"databaseId":1,"number":10,"comments":{"nodes":[` + "`" + `,node,` + "`" + `],"pageInfo":` + "`" + `,info,` + "`" + `}}}}}` + "`" + `)
}`
	source := filepath.Join(dir, "fake.go")
	if err := os.WriteFile(source, []byte(program), 0o600); err != nil {
		t.Fatal("fake gh source setup failed")
	}
	cmd := exec.Command("go", "build", "-o", filepath.Join(dir, "gh"), source)
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if err := cmd.Run(); err != nil {
		t.Fatal("fake gh build failed")
	}
	if err := os.Chmod(filepath.Join(dir, "gh"), 0o755); err != nil {
		t.Fatal("fake gh executable setup failed")
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	marker := filepath.Join(dir, "calls")
	t.Setenv("REPORTGEN_FAKE_CALLS", marker)
	t.Setenv("GH_CONFIG_DIR", t.TempDir())
	for _, key := range []string{"GH_TOKEN", "GITHUB_TOKEN", "GH_ENTERPRISE_TOKEN", "GITHUB_ENTERPRISE_TOKEN"} {
		t.Setenv(key, "")
	}
	client, err := github.New(github.Config{Host: "github.com", Owner: "example", Include: []string{"app"}, AllowComments: true, AllowPrivateComments: true, CommentIssues: map[string][]int{"app": {10}}})
	if err != nil {
		t.Fatal(err)
	}
	scope := testScope()
	disabled := scope
	disabled.Enabled = false
	if _, err = CollectVerified(context.Background(), client, disabled, nil); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("disabled collection invoked gh")
	}
	got, err := CollectVerified(context.Background(), client, scope, nil)
	if err != nil || got.Status != "complete" || len(got.Comments) != 2 || got.Comments[0].Body() != "synthetic comment" {
		t.Fatalf("collection failed: %#v, %v", got, err)
	}
	calls, err := os.ReadFile(marker)
	if err != nil || string(calls) != "xx" {
		t.Fatal("unexpected fake-gh page calls")
	}
	if strings.Contains(got.Comments[0].String(), "synthetic comment") {
		t.Fatal("body leaked in diagnostic")
	}
}
