package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestConfigValidateMinimal(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	path := filepath.Join(t.TempDir(), "reportgen.yaml")
	if err := os.WriteFile(path, []byte("schema_version: 1\nworkspace:\n  name: Example\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	code := Execute(context.Background(), []string{"config", "validate", "--file", path, "--format", "json"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("validate returned %d; stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	var result struct {
		Valid         bool `json:"valid"`
		SchemaVersion int  `json:"schema_version"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil || !result.Valid || result.SchemaVersion != 1 || stderr.Len() != 0 {
		t.Fatalf("invalid result: %q, stderr=%q, err=%v", stdout.String(), stderr.String(), err)
	}
}

func TestConfigCommandsAndRedaction(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("REPORTGEN_WORKSPACE_NAME", "Environment")
	path := filepath.Join(t.TempDir(), "reportgen.yaml")
	if err := os.WriteFile(path, []byte("schema_version: 1\nworkspace: {name: Workspace}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) (int, string, string) {
		t.Helper()
		var stdout, stderr bytes.Buffer
		code := Execute(context.Background(), args, &stdout, &stderr)
		return code, stdout.String(), stderr.String()
	}
	code, stdout, stderr := run("config", "show", "--file", path, "--workspace-name", "CLI", "--format", "json")
	var shown map[string]any
	if err := json.Unmarshal([]byte(stdout), &shown); code != 0 || stderr != "" || err != nil || shown["workspace"].(map[string]any)["name"] != "[REDACTED]" {
		t.Fatalf("show failed: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	code, stdout, stderr = run("config", "schema", "--format", "json")
	var schema map[string]any
	if err := json.Unmarshal([]byte(stdout), &schema); code != 0 || stderr != "" || err != nil || schema["$schema"] == "" {
		t.Fatalf("schema failed: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	secret := "ghp_" + strings.Repeat("a", 36)
	if err := os.WriteFile(path, []byte("schema_version: 1\nworkspace: {name: "+secret+"}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, stdout, stderr = run("config", "show", "--file", path, "--format", "json")
	var invalid map[string]any
	if err := json.Unmarshal([]byte(stdout), &invalid); code == 0 || err != nil || invalid["valid"] != false || strings.Contains(stdout+stderr, secret) {
		t.Fatalf("sensitive value accepted or exposed: code=%d err=%v", code, err)
	}
	for _, value := range []string{"sk-" + "proj-" + strings.Repeat("a", 32), "unknown-credential-canary"} {
		if err := os.WriteFile(path, []byte("schema_version: 1\nworkspace: {name: "+value+"}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		_, stdout, stderr := run("config", "show", "--file", path, "--format", "json")
		if strings.Contains(stdout+stderr, value) {
			t.Fatal("credential canary appeared in output")
		}
	}
	if err := os.WriteFile(path, []byte("schema_version: 2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, jsonResult, _ := run("config", "validate", "--file", path, "--format", "json")
	_, textResult, _ := run("config", "validate", "--file", path, "--format", "text")
	var jsonValue, textValue any
	if json.Unmarshal([]byte(jsonResult), &jsonValue) != nil || json.Unmarshal([]byte(textResult), &textValue) != nil {
		t.Fatal("validation output is not valid JSON")
	}
	jsonBytes, _ := json.Marshal(jsonValue)
	textBytes, _ := json.Marshal(textValue)
	if !bytes.Equal(jsonBytes, textBytes) {
		t.Fatal("text and JSON validation results differ")
	}
}
