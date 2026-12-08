package cli

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

type brokenWriter struct{}

func (brokenWriter) Write([]byte) (int, error) { return 0, errors.New("secret in underlying error") }

func TestFailureHandling(t *testing.T) {
	t.Run("deadline", func(t *testing.T) {
		ctx, cancel := context.WithDeadline(context.Background(), time.Unix(1, 0))
		defer cancel()
		var stdout, stderr bytes.Buffer
		if code := Execute(ctx, []string{"version"}, &stdout, &stderr); code != 1 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "DEADLINE_EXCEEDED") {
			t.Fatal("deadline misreported", code, stderr.String())
		}
	})
	t.Run("canceled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		var stdout, stderr bytes.Buffer
		if code := Execute(ctx, []string{"version"}, &stdout, &stderr); code != 130 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "CANCELED") {
			t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
		}
	})
	t.Run("write error", func(t *testing.T) {
		var stderr bytes.Buffer
		if code := Execute(context.Background(), []string{"version", "--format", "json"}, brokenWriter{}, &stderr); code != 1 || !strings.Contains(stderr.String(), "OUTPUT_ERROR") || strings.Contains(stderr.String(), "secret") {
			t.Fatalf("code=%d stderr=%q", code, stderr.String())
		}
	})
	t.Run("generated output write errors", func(t *testing.T) {
		for _, args := range [][]string{{"--help"}, {"completion", "bash"}} {
			var stderr bytes.Buffer
			code := Execute(context.Background(), args, brokenWriter{}, &stderr)
			if code != 1 || !strings.Contains(stderr.String(), "OUTPUT_ERROR") || strings.Contains(stderr.String(), "secret") {
				t.Errorf("args=%v code=%d stderr=%q", args, code, stderr.String())
			}
		}
	})
}
