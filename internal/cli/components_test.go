package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestComponentDiscoveryCommands(t *testing.T) {
	for _, args := range [][]string{{"component", "list", "--format", "json"}, {"component", "describe", "text.heading", "--format", "json"}, {"component", "schema", "text.heading", "--format", "json"}} {
		var out, stderr bytes.Buffer
		if code := Execute(context.Background(), args, &out, &stderr); code != 0 || !json.Valid(out.Bytes()) || stderr.Len() != 0 {
			t.Fatalf("args=%v code=%d stdout=%q stderr=%q", args, code, out.String(), stderr.String())
		}
		if args[1] == "list" && strings.Contains(out.String(), "properties_schema") {
			t.Fatal("list returned full schemas")
		}
		if args[1] == "describe" && (!strings.Contains(out.String(), `"properties_schema"`) || !strings.Contains(out.String(), `"supported_renderers":[]`)) {
			t.Fatal("descriptor incomplete or renderer metadata inaccurate")
		}
	}
}

func TestComponentErrorsDoNotEchoInput(t *testing.T) {
	var out, stderr bytes.Buffer
	secret := "private-canary-value"
	code := Execute(context.Background(), []string{"component", "describe", secret, "--format", "json"}, &out, &stderr)
	if code != 2 || out.Len() != 0 || strings.Contains(stderr.String(), secret) || !strings.Contains(stderr.String(), "COMPONENT_NOT_FOUND") {
		t.Fatalf("unexpected failure: %d %q", code, stderr.String())
	}
	stderr.Reset()
	code = Execute(context.Background(), []string{"component", "list", "--format", "json"}, brokenWriter{}, &stderr)
	if code != 1 || !strings.Contains(stderr.String(), "OUTPUT_ERROR") || strings.Contains(stderr.String(), "secret") {
		t.Fatalf("writer error: %d %q", code, stderr.String())
	}
}
