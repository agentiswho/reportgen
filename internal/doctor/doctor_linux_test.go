//go:build linux

package doctor

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/agentiswho/reportgen/internal/workspace"
)

func initialized(t *testing.T) string {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := workspace.Initialize(context.Background(), workspace.Options{Path: dir, Owner: "example", OwnerType: "organization"}); err != nil {
		t.Fatal(err)
	}
	return dir
}

func getCheck(t *testing.T, r Report, id string) Check {
	t.Helper()
	for _, c := range r.Checks {
		if c.ID == id {
			return c
		}
	}
	t.Fatalf("missing check %s", id)
	return Check{}
}

func TestQueryDoesNotNeedGitHub(t *testing.T) {
	dir := initialized(t)
	t.Setenv("PATH", t.TempDir())
	result, err := Run(context.Background(), Options{Path: dir, Feature: "query"})
	if err != nil {
		t.Fatal(err)
	}
	if getCheck(t, result, "workspace_config").Status != "pass" || getCheck(t, result, "workspace_database").Status != "pass" {
		t.Fatalf("local checks failed: %+v", result)
	}
	for _, c := range result.Checks {
		if c.ID == "github_cli" {
			t.Fatal("query inspected gh")
		}
	}
	if result.Status == "ready" {
		t.Fatal("unimplemented query advertised ready")
	}
}

func TestCollectReportsMissingCLIAndPDFIndependently(t *testing.T) {
	dir := initialized(t)
	t.Setenv("PATH", t.TempDir())
	result, err := Run(context.Background(), Options{Path: dir, Feature: "all"})
	if err != nil {
		t.Fatal(err)
	}
	if getCheck(t, result, "github_cli").Status != "fail" || getCheck(t, result, "pdf_backend").Status != "warn" {
		t.Fatalf("feature checks: %+v", result)
	}
	if _, err := os.Stat(filepath.Join(dir, ".reportgen", "store", "reportgen.db")); err != nil {
		t.Fatal(err)
	}
}

func TestInvalidFeatureRejected(t *testing.T) {
	if _, err := Run(context.Background(), Options{Feature: "unrecognized"}); err == nil {
		t.Fatal("invalid feature accepted")
	}
}

func TestCollectDoesNotInspectAuthentication(t *testing.T) {
	dir := initialized(t)
	bin := t.TempDir()
	marker := filepath.Join(t.TempDir(), "network")
	t.Setenv("REPORTGEN_FAKE_MARKER", marker)
	script := `#!/bin/sh
if [ "$1" = "--version" ]; then printf 'gh version 2.106.1 (synthetic)\n'; else printf invoked > "$REPORTGEN_FAKE_MARKER"; fi
`
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	result, err := Run(context.Background(), Options{Path: dir, Feature: "collect"})
	if err != nil {
		t.Fatal(err)
	}
	if getCheck(t, result, "github_cli").Status != "pass" || getCheck(t, result, "github_auth").Status != "unknown" {
		t.Fatalf("auth status: %+v", result)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("doctor accessed authentication")
	}
}

func TestCorruptWorkspaceDoesNotResetDatabase(t *testing.T) {
	dir := initialized(t)
	db := filepath.Join(dir, ".reportgen", "store", "reportgen.db")
	contents := []byte("synthetic corrupt database")
	if err := os.WriteFile(db, contents, 0o600); err != nil {
		t.Fatal(err)
	}
	result, err := Run(context.Background(), Options{Path: dir, Feature: "query"})
	if err != nil {
		t.Fatal(err)
	}
	if getCheck(t, result, "workspace_database").Status != "fail" {
		t.Fatal("corrupt database was accepted")
	}
	after, err := os.ReadFile(db)
	if err != nil || string(after) != string(contents) {
		t.Fatal("diagnostics changed the database")
	}
}

func TestMissingCLIRemainsVisibleWithInvalidConfig(t *testing.T) {
	dir := initialized(t)
	if err := os.WriteFile(filepath.Join(dir, "reportgen.yaml"), []byte("[invalid"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", t.TempDir())
	result, err := Run(context.Background(), Options{Path: dir, Feature: "collect"})
	if err != nil {
		t.Fatal(err)
	}
	if getCheck(t, result, "workspace_config").Status != "fail" || getCheck(t, result, "github_cli").Status != "fail" {
		t.Fatalf("independent checks: %+v", result)
	}
}
