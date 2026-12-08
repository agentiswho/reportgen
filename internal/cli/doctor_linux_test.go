//go:build linux

package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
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
	for _, tc := range []struct {
		feature string
		exit    int
	}{{"query", 0}, {"all", 1}} {
		t.Run(tc.feature, func(t *testing.T) {
			var out, stderr bytes.Buffer
			if code := Execute(context.Background(), []string{"doctor", "--feature", tc.feature, "--workspace", dir, "--format", "json"}, &out, &stderr); code != tc.exit {
				t.Fatalf("JSON exit=%d", code)
			}
			var report doctor.Report
			if err := json.Unmarshal(out.Bytes(), &report); err != nil {
				t.Fatal(err)
			}
			out.Reset()
			stderr.Reset()
			if code := Execute(context.Background(), []string{"doctor", "--feature", tc.feature, "--workspace", dir, "--format", "text"}, &out, &stderr); code != tc.exit {
				t.Fatalf("text exit=%d", code)
			}
			text := out.String()
			if !strings.Contains(text, "Feature: "+report.Feature+"\n") || !strings.Contains(text, "Status: "+report.Status+"\n") {
				t.Fatal("text omitted feature or overall status")
			}
			for _, c := range report.Checks {
				line := fmt.Sprintf("[%s] [%s] %s: %s\n", strings.ToUpper(c.Status), strings.ToUpper(c.Severity), c.ID, c.Message)
				if !strings.Contains(text, line) || c.Suggestion != "" && !strings.Contains(text, "  "+c.Suggestion+"\n") {
					t.Fatalf("text differs for check %s", c.ID)
				}
			}
		})
	}
}
