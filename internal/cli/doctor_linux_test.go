//go:build linux

package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/agentiswho/reportgen/internal/doctor"
	"github.com/agentiswho/reportgen/internal/workspace"
)

func TestDoctorTextAndJSONAgree(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := workspace.Initialize(context.Background(), workspace.Options{Path: dir, Owner: "example", OwnerType: "organization"}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", t.TempDir())
	var out, stderr bytes.Buffer
	if code := Execute(context.Background(), []string{"doctor", "--feature", "query", "--workspace", dir, "--format", "json"}, &out, &stderr); code != 1 {
		t.Fatalf("exit=%d", code)
	}
	var report doctor.Report
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	stderr.Reset()
	if code := Execute(context.Background(), []string{"doctor", "--feature", "query", "--workspace", dir, "--format", "text"}, &out, &stderr); code != 1 {
		t.Fatalf("exit=%d", code)
	}
	for _, c := range report.Checks {
		if !strings.Contains(out.String(), c.ID) || !strings.Contains(out.String(), "["+strings.ToUpper(c.Status)+"]") {
			t.Fatalf("text omitted check %s", c.ID)
		}
	}
	if !strings.Contains(out.String(), report.Status) {
		t.Fatal("text omitted overall status")
	}
}
