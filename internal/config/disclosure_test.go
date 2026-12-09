package config

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/agentiswho/reportgen/internal/disclosure"
)

const disclosureGlobal = `schema_version: 1
security:
  disclosure:
    require_external_approval: true
    audiences:
      internal:
        query:
          allowed: true
          private_repositories: false
          fields:
            summary: [issue.id]
            standard: [issue.id, issue.title]
            full: [issue.id, issue.title]
`
const disclosureWorkspace = `schema_version: 1
security:
  disclosure:
    require_external_approval: true
    audiences:
      internal:
        query:
          allowed: true
          private_repositories: false
          fields:
            summary: [issue.id]
            standard: [issue.id]
            full: [issue.id]
`

func TestDisclosureConfigAppliesLayerCaps(t *testing.T) {
	global := fixture(t, disclosureGlobal)
	workspace := fixture(t, disclosureWorkspace)
	r := Load(Options{GlobalPath: global, WorkspacePath: workspace})
	if !r.Valid {
		t.Fatalf("valid rules rejected: %+v", r.Diagnostics)
	}
	p, err := disclosure.Compile(r.Disclosure, r.Disclosure, disclosure.Scope{WorkspaceID: strings.Repeat("a", 32), PrincipalID: "100", SourceScopeID: strings.Repeat("b", 64)}, disclosure.Request{Operation: disclosure.Query, Audience: "internal", Detail: "full", Destination: "local"})
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := p.AllowsField(disclosure.IssueID); err != nil || !ok {
		t.Fatal("configured field not granted")
	}
	if ok, err := p.AllowsField(disclosure.IssueTitle); err != nil || ok {
		t.Fatal("workspace field restriction bypassed")
	}
}
func TestDisclosureCannotBroadenGlobalOrWorkspace(t *testing.T) {
	global := fixture(t, disclosureGlobal)
	workspace := fixture(t, disclosureWorkspace)
	cases := []string{
		strings.Replace(disclosureWorkspace, "private_repositories: false", "private_repositories: true", 1),
		strings.Replace(disclosureWorkspace, "full: [issue.id]", "full: [issue.id, issue.body]", 1),
		disclosureWorkspace + "      public:\n        query: {allowed: true}\n",
		strings.Replace(disclosureWorkspace, "require_external_approval: true", "require_external_approval: false", 1),
	}
	for _, value := range cases {
		r := Load(Options{GlobalPath: global, WorkspacePath: fixture(t, value)})
		if !r.Valid {
			t.Fatalf("restriction intersection failed: %+v", r.Diagnostics)
		}
		g := r.Disclosure.Audiences["internal"].Operations[disclosure.Query]
		if g.PrivateRepositories || g.FieldsByDetail["full"][disclosure.IssueBody] || r.Disclosure.Audiences["public"].Operations[disclosure.Query].Allowed || !r.Disclosure.RequireExternalApproval {
			t.Fatal("global restriction was weakened")
		}
	}
	override := map[string]any{"security": map[string]any{"disclosure": map[string]any{"audiences": map[string]any{"internal": map[string]any{"query": map[string]any{"private_repositories": true}}}}}}
	r := Load(Options{WorkspacePath: workspace, Overrides: override})
	if !r.Valid || r.Disclosure.Audiences["internal"].Operations[disclosure.Query].PrivateRepositories {
		t.Fatal("workspace restriction was weakened")
	}
}
func TestPresentEmptyOrPartialLayerDeniesMissingGrants(t *testing.T) {
	global := fixture(t, disclosureGlobal)
	for _, layer := range []string{
		"schema_version: 1\nsecurity: {disclosure: {}}\n",
		"schema_version: 1\nsecurity: {disclosure: {audiences: {client: {query: {allowed: true}}}}}\n",
		"schema_version: 1\nsecurity: {disclosure: {audiences: {internal: {query: {allowed: true}}}}}\n",
	} {
		r := Load(Options{GlobalPath: global, WorkspacePath: fixture(t, layer)})
		if !r.Valid {
			t.Fatalf("partial cap rejected: %+v", r.Diagnostics)
		}
		g := r.Disclosure.Audiences["internal"].Operations[disclosure.Query]
		if len(g.FieldsByDetail["full"]) > 0 {
			for _, allowed := range g.FieldsByDetail["full"] {
				if allowed {
					t.Fatal("omitted fields inherited")
				}
			}
		}
		if r.Disclosure.Audiences["client"].Operations[disclosure.Query].Allowed {
			t.Fatal("omitted audience inherited")
		}
	}
}
func TestDisclosureMissingGrantsAndInvalidDetailsFailClosed(t *testing.T) {
	r := Load(Options{WorkspacePath: fixture(t, disclosureWorkspace)})
	if !r.Valid {
		t.Fatal(r.Diagnostics)
	}
	p, err := disclosure.Compile(r.Disclosure, r.Disclosure, disclosure.Scope{WorkspaceID: strings.Repeat("a", 32), PrincipalID: "100", SourceScopeID: strings.Repeat("b", 64)}, disclosure.Request{Operation: disclosure.AgentContext, Audience: "client", Detail: "full", Destination: "local"})
	if err != nil {
		t.Fatal(err)
	}
	if err = p.AuthorizeOperation(); err == nil {
		t.Fatal("missing grants became allowed")
	}
	invalid := strings.Replace(disclosureWorkspace, "summary: [issue.id]", "summary: [issue.id, issue.title]", 1)
	r = Load(Options{WorkspacePath: fixture(t, invalid)})
	if r.Valid || len(r.Diagnostics) == 0 || r.Diagnostics[0].Code != "CONFIG_INVALID" {
		t.Fatal("non-monotonic detail accepted")
	}
}

func TestDisclosureConfigRoundTripAndOverrideIsolation(t *testing.T) {
	opts := Options{GlobalPath: fixture(t, disclosureGlobal), WorkspacePath: fixture(t, disclosureWorkspace)}
	first := Load(opts)
	if !first.Valid {
		t.Fatal(first.Diagnostics)
	}
	encoded, err := json.Marshal(first.Config)
	if err != nil {
		t.Fatal(err)
	}
	restored := Load(Options{WorkspaceData: encoded, WorkspaceDataSet: true})
	if !restored.Valid || !reflect.DeepEqual(first.Disclosure, restored.Disclosure) {
		t.Fatal("effective disclosure changed on round trip")
	}
	overrides := map[string]any{"workspace": map[string]any{"name": "initial"}, "branding": map[string]any{"profiles": []any{"default", "second"}}}
	opts = Options{Overrides: overrides}
	first = Load(opts)
	if !first.Valid {
		t.Fatal(first.Diagnostics)
	}
	first.Config["workspace"].(map[string]any)["name"] = "changed"
	first.Config["branding"].(map[string]any)["profiles"].([]any)[0] = "changed"
	again := Load(opts)
	if !again.Valid || again.Config["workspace"].(map[string]any)["name"] != "initial" || again.Config["branding"].(map[string]any)["profiles"].([]any)[0] != "default" {
		t.Fatal("result aliases caller overrides")
	}
}
