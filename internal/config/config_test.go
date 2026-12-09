package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProjectNumbersFitGraphQLInt(t *testing.T) {
	const max = 2147483647
	tooLarge := "schema_version: 1\nsource:\n  owner: {type: organization, login: example}\n  projects: [{owner: example, owner_type: organization, number: 2147483648}]\n"
	if result := Load(Options{WorkspacePath: fixture(t, tooLarge), WorkspaceRequired: true}); result.Valid {
		t.Fatal("oversized source project accepted without other references")
	}
	for _, tc := range []struct {
		name                      string
		source, context, override int64
		valid                     bool
	}{
		{"maximum", max, max, max, true},
		{"source overflow", max + 1, max + 1, max + 1, false},
		{"context overflow", max, max + 1, max, false},
		{"override overflow", max, max, max + 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			text := fmt.Sprintf("schema_version: 1\nsource:\n  owner: {type: organization, login: example}\n  projects: [{owner: example, owner_type: organization, number: %d}]\nproject_contexts: [{id: context, project_numbers: [%d]}]\nmapping:\n  project_overrides: [{owner: example, number: %d, fields: {}}]\n", tc.source, tc.context, tc.override)
			result := Load(Options{WorkspacePath: fixture(t, text), WorkspaceRequired: true})
			if result.Valid != tc.valid {
				t.Fatal("unexpected validation result", result.Diagnostics)
			}
		})
	}
}

func fixture(t *testing.T, text string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLayerPrecedenceAndPolicy(t *testing.T) {
	global := fixture(t, "schema_version: 1\nworkspace:\n  name: Global\nsource:\n  owner: {type: organization}\nsecurity:\n  allow_remote_assets: false\n")
	workspace := fixture(t, "schema_version: 1\nworkspace:\n  name: Workspace\nsource:\n  host: example.test\n  owner: {login: example}\n")
	opts := Options{GlobalPath: global, GlobalRequired: true, WorkspacePath: workspace, WorkspaceRequired: true,
		Environment: map[string]string{"REPORTGEN_WORKSPACE_NAME": "Environment", "REPORTGEN_SOURCE_HOST": "env.example.test"},
		Overrides:   map[string]any{"workspace": map[string]any{"name": "CLI"}}}
	r := Load(opts)
	if !r.Valid {
		t.Fatalf("unexpected diagnostics: %+v", r.Diagnostics)
	}
	if got := r.Config["workspace"].(map[string]any)["name"]; got != "CLI" {
		t.Fatalf("name=%v", got)
	}
	if got := r.Config["source"].(map[string]any)["host"]; got != "env.example.test" {
		t.Fatalf("host=%v", got)
	}
	owner := r.Config["source"].(map[string]any)["owner"].(map[string]any)
	if owner["type"] != "organization" || owner["login"] != "example" {
		t.Fatalf("owner did not merge: %v", owner)
	}
	opts.Overrides["security"] = map[string]any{"allow_remote_assets": true}
	r = Load(opts)
	if r.Valid || len(r.Diagnostics) == 0 || r.Diagnostics[0].Code != "POLICY_DENIED" {
		t.Fatalf("policy was weakened: %+v", r)
	}
	workspace = fixture(t, "schema_version: 1\nsecurity:\n  allow_external_paths: false\n")
	opts = Options{WorkspacePath: workspace, WorkspaceRequired: true, Overrides: map[string]any{"security": map[string]any{"allow_external_paths": true}}}
	if r := Load(opts); r.Valid || r.Diagnostics[0].Code != "POLICY_DENIED" {
		t.Fatalf("workspace policy was weakened: %+v", r)
	}
}

func TestContextsAndFieldPrecedence(t *testing.T) {
	path := fixture(t, `schema_version: 1
source:
  owner: {type: organization, login: example}
  repositories: {include: ["app-*"], exclude: ["private-*"]}
  projects:
    - {owner: example, owner_type: organization, number: 7}
    - {owner: example, owner_type: organization, number: 8}
project_contexts:
  - {id: alpha, project_numbers: [7], default_brand: default}
  - {id: beta, project_numbers: [8], default_brand: default}
mapping:
  default_project_fields:
    status: {id: stable-id, name: Status}
  project_overrides:
    - owner: example
      number: 7
      fields:
        status: {id: project-id, name: Custom Status}
        priority: {name: Priority}
  statuses: {backlog: [Todo], active: ["In Progress"], completed: [Done]}
`)
	r := Load(Options{WorkspacePath: path, WorkspaceRequired: true})
	if !r.Valid {
		t.Fatalf("unexpected diagnostics: %+v", r.Diagnostics)
	}
	for _, tc := range []struct {
		project            int
		field, kind, value string
	}{{7, "status", "id", "project-id"}, {8, "status", "id", "stable-id"}, {7, "priority", "name", "Priority"}} {
		kind, value, ok := FieldSelector(r.Config, "example", tc.project, tc.field)
		if !ok || kind != tc.kind || value != tc.value {
			t.Fatalf("selector %v: %q %q %v", tc, kind, value, ok)
		}
	}
}

func TestInvalidInputsFailClosed(t *testing.T) {
	secret := "ghp_" + strings.Repeat("a", 36)
	deep := "schema_version: 1\nworkspace:\n"
	for i := 1; i <= 40; i++ {
		deep += strings.Repeat("  ", i) + "nested:\n"
	}
	cases := []struct{ name, text, path string }{
		{"version", "schema_version: 2\n", "$.schema_version"},
		{"unknown field", "schema_version: 1\nunknown: true\n", "$"},
		{"duplicate key", "schema_version: 1\nschema_version: 1\n", "$.schema_version"},
		{"alias", "schema_version: 1\nworkspace: &x {name: Sample}\nsource: *x\n", "$.workspace"},
		{"invalid unit", "schema_version: 1\nanalytics: {effort: {internal_unit: fortnight}}\n", "$.analytics.effort.internal_unit"},
		{"invalid busy timeout", "schema_version: 1\nstorage: {busy_timeout: 4h}\n", "$.storage.busy_timeout"},
		{"unknown project", "schema_version: 1\nproject_contexts: [{id: one, project_numbers: [9]}]\n", "$.project_contexts.project_numbers"},
		{"ambiguous status", "schema_version: 1\nmapping: {statuses: {active: [Done], completed: [done]}}\n", "$.mapping.statuses"},
		{"contradictory repository", "schema_version: 1\nsource: {repositories: {include: [app], exclude: [app]}}\n", "$.source.repositories"},
		{"credential key", "schema_version: 1\n" + "pass" + "word: harmless\n", "$"},
		{"credential value", "schema_version: 1\nworkspace: {name: " + secret + "}\n", "$"},
		{"credential url", "schema_version: 1\nsource: {host: 'https://" + "user" + ":" + "pass" + "@" + "example.test'}\n", "$"},
		{"credential query", "schema_version: 1\nworkspace: {name: 'https://example.test/?token=synthetic'}\n", "$"},
		{"deep structure", deep, "$.workspace"},
		{"oversized", "schema_version: 1\nworkspace: {name: " + strings.Repeat("x", maxBytes) + "}\n", "$"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			result := Load(Options{WorkspacePath: fixture(t, tc.text), WorkspaceRequired: true})
			if result.Valid || len(result.Diagnostics) == 0 || result.Diagnostics[0].Path != tc.path {
				t.Fatalf("result=%+v", result)
			}
			encoded, err := json.Marshal(result)
			if err != nil || strings.Contains(string(encoded), secret) || strings.Contains(string(encoded), "user"+":"+"pass") {
				t.Fatalf("sensitive diagnostics or encoding failure: %v", err)
			}
		})
	}
}

func TestMissingFilesAndSchema(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing.yaml")
	if r := Load(Options{WorkspacePath: path}); !r.Valid {
		t.Fatalf("optional file: %+v", r.Diagnostics)
	}
	if r := Load(Options{WorkspacePath: path, WorkspaceRequired: true}); r.Valid {
		t.Fatal("required missing file was accepted")
	}
	var schema map[string]any
	if err := json.Unmarshal(Schema(), &schema); err != nil || schema["$schema"] == "" {
		t.Fatalf("schema: %v", err)
	}
}

func TestIssueBodyCollectionPolicyCannotBeWeakened(t *testing.T) {
	global := fixture(t, "schema_version: 1\ncollection: {include_issue_bodies: false}\n")
	workspace := fixture(t, "schema_version: 1\ncollection: {include_issue_bodies: true}\n")
	result := Load(Options{GlobalPath: global, GlobalRequired: true, WorkspacePath: workspace, WorkspaceRequired: true})
	if result.Valid || len(result.Diagnostics) == 0 || result.Diagnostics[0].Code != "POLICY_DENIED" {
		t.Fatal("global body restriction was weakened")
	}
	result = Load(Options{WorkspacePath: workspace, WorkspaceRequired: true})
	if !result.Valid {
		t.Fatal("explicit body opt-in was rejected without a restriction")
	}
}
