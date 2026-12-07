package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestProcess(t *testing.T) {
	binary := filepath.Join(t.TempDir(), "reportgen")
	build := exec.Command("go", "build", "-o", binary, ".")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, output)
	}
	run := func(args ...string) (string, string, error) {
		t.Helper()
		cmd := exec.Command(binary, args...)
		cmd.Dir = t.TempDir()
		cmd.Env = []string{"PATH=" + t.TempDir()}
		var stdout, stderr strings.Builder
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		err := cmd.Run()
		return stdout.String(), stderr.String(), err
	}
	t.Run("help", func(t *testing.T) {
		out, errout, err := run("--help")
		if err != nil || !strings.Contains(out, "version") || errout != "" {
			t.Fatalf("stdout=%q stderr=%q err=%v", out, errout, err)
		}
	})
	t.Run("version json", func(t *testing.T) {
		out, errout, err := run("version", "--format", "json")
		if err != nil || errout != "" {
			t.Fatalf("stdout=%q stderr=%q err=%v", out, errout, err)
		}
		var result struct {
			Version         string `json:"version"`
			GoVersion       string `json:"go_version"`
			DatabaseSchema  *int   `json:"database_schema_version"`
			TemplateSchemas []int  `json:"template_schema_versions"`
		}
		if err := json.Unmarshal([]byte(out), &result); err != nil {
			t.Fatalf("invalid JSON %q: %v", out, err)
		}
		if result.Version == "" || result.GoVersion == "" || result.DatabaseSchema != nil || result.TemplateSchemas == nil || len(result.TemplateSchemas) != 0 {
			t.Fatalf("unexpected metadata: %+v", result)
		}
	})
	t.Run("invalid flag does not echo secret", func(t *testing.T) {
		out, errout, err := run("version", "--not-a-flag=secret-value")
		if err == nil || out != "" || !strings.Contains(errout, "INVALID_ARGUMENT") || strings.Contains(errout, "secret-value") {
			t.Fatalf("stdout=%q stderr=%q err=%v", out, errout, err)
		}
	})
	t.Run("completion does not log input", func(t *testing.T) {
		dir := t.TempDir()
		debugFile := filepath.Join(dir, "completion-debug.log")
		cmd := exec.Command(binary, "__complete", "version", "--unknown=secret-sentinel", "")
		cmd.Dir = dir
		cmd.Env = []string{"PATH=" + dir, "BASH_COMP_DEBUG_FILE=" + debugFile}
		output, err := cmd.CombinedOutput()
		if err != nil || strings.Contains(string(output), "secret-sentinel") {
			t.Fatalf("output=%q err=%v", output, err)
		}
		if data, err := os.ReadFile(debugFile); err == nil && strings.Contains(string(data), "secret-sentinel") {
			t.Fatalf("completion debug file exposes input: %q", data)
		} else if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
	})
	t.Run("completion does not log prefixed input", func(t *testing.T) {
		out, errout, _ := run("--format", "text", "__complete", "version", "--unknown=secret-sentinel", "")
		if strings.Contains(out, "secret-sentinel") || strings.Contains(errout, "secret-sentinel") {
			t.Fatalf("stdout=%q stderr=%q", out, errout)
		}
	})
	t.Run("completion suggests commands and flags", func(t *testing.T) {
		out, _, err := run("__complete", "ver")
		if err != nil || !strings.Contains(out, "version") {
			t.Fatalf("stdout=%q err=%v", out, err)
		}
		out, _, err = run("__complete", "version", "--for")
		if err != nil || !strings.Contains(out, "--format") {
			t.Fatalf("stdout=%q err=%v", out, err)
		}
	})
	t.Run("bash completion treats input as data", func(t *testing.T) {
		bash, err := exec.LookPath("bash")
		if err != nil {
			t.Skip("bash unavailable")
		}
		dir := t.TempDir()
		marker := filepath.Join(dir, "unexpected")
		cmd := exec.Command(bash, "--noprofile", "--norc", "-c", `
set -e
source <("$REPORTGEN_BIN" completion bash)
words=("$REPORTGEN_BIN" "$REPORTGEN_INPUT")
cur="$REPORTGEN_INPUT"
__reportgen_get_completion_results
[[ "$directive" == 4 ]]
words=("$REPORTGEN_BIN" ver)
cur=ver
__reportgen_get_completion_results
[[ "$out" == *version* && "$directive" == 4 ]]
`)
		cmd.Env = append(os.Environ(), "REPORTGEN_BIN="+binary, "REPORTGEN_MARKER="+marker, `REPORTGEN_INPUT=$(printf unsafe > "$REPORTGEN_MARKER")`)
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("bash: %v: %s", err, output)
		}
		if _, err := os.Stat(marker); !os.IsNotExist(err) {
			t.Fatalf("completion executed untrusted input, stat: %v", err)
		}
	})
	t.Run("completion scripts do not log command lines", func(t *testing.T) {
		for _, shell := range []string{"bash"} {
			out, errout, err := run("completion", shell)
			if err != nil || errout != "" || strings.Contains(out, "BASH_COMP_DEBUG_FILE") {
				t.Errorf("shell=%s stderr=%q err=%v debug-variable-present=%t", shell, errout, err, strings.Contains(out, "BASH_COMP_DEBUG_FILE"))
			}
		}
	})
	t.Run("unsupported completion shells fail", func(t *testing.T) {
		for _, shell := range []string{"zsh", "fish", "powershell"} {
			out, _, err := run("completion", shell)
			if err == nil || out != "" {
				t.Errorf("shell=%s stdout=%q err=%v", shell, out, err)
			}
		}
	})
	t.Run("completion", func(t *testing.T) {
		out, _, err := run("completion", "bash")
		if err != nil || !strings.Contains(out, "__start_reportgen") {
			t.Fatalf("stdout=%q err=%v", out, err)
		}
	})
}

func TestWorkspaceProcessReopen(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("secure workspace storage is currently Linux-only")
	}
	binary := filepath.Join(t.TempDir(), "reportgen")
	if output, err := exec.Command("go", "build", "-o", binary, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, output)
	}
	dir := t.TempDir()
	run := func(args ...string) (map[string]any, error) {
		t.Helper()
		cmd := exec.Command(binary, args...)
		cmd.Dir = dir
		cmd.Env = []string{"PATH=" + t.TempDir(), "XDG_CONFIG_HOME=" + t.TempDir()}
		out, err := cmd.Output()
		if err != nil {
			return nil, err
		}
		var result map[string]any
		if err := json.Unmarshal(out, &result); err != nil {
			return nil, err
		}
		return result, nil
	}
	created, err := run("init", "--workspace", "project", "--owner", "example", "--owner-type", "organization", "--format", "json")
	if err != nil {
		t.Fatalf("init: %v", err)
	}
	reopened, err := run("workspace", "show", "--workspace", "project", "--format", "json")
	if err != nil {
		t.Fatalf("show: %v", err)
	}
	createdID, createdOK := created["workspace_id"].(string)
	reopenedID, reopenedOK := reopened["workspace_id"].(string)
	if !createdOK || !reopenedOK || createdID == "" || createdID != reopenedID {
		t.Fatalf("identity not persisted")
	}
	if _, err := run("init", "--workspace", "project", "--owner", "example", "--owner-type", "organization", "--format", "json"); err == nil {
		t.Fatal("reinitialization silently succeeded")
	}
}
