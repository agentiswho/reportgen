//go:build linux

package cli

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/agentiswho/reportgen/internal/branding"
)

func makeBrandInputs(t *testing.T) (string, string) {
	t.Helper()
	pkg, err := branding.NeutralBrand(false)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	archive := filepath.Join(t.TempDir(), "brand.zip")
	file, err := os.Create(archive)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(file)
	for name, data := range pkg.Files {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
			t.Fatal(err)
		}
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	return dir, archive
}

func TestBrandValidateDirectoryAndZIP(t *testing.T) {
	dir, archive := makeBrandInputs(t)
	for _, input := range []string{dir, archive} {
		var out, stderr bytes.Buffer
		if code := Execute(context.Background(), []string{"brand", "validate", input, "--format", "json"}, &out, &stderr); code != 0 || stderr.Len() != 0 {
			t.Fatalf("validation failed: %d", code)
		}
		var result struct {
			ID      string `json:"id"`
			Version string `json:"version"`
			Status  string `json:"status"`
		}
		if json.Unmarshal(out.Bytes(), &result) != nil || result.ID != "neutral" || result.Version != "1.0.0" || result.Status != "valid" {
			t.Fatal("invalid validation result")
		}
	}
}

func TestBrandValidateRejectsLinksAndDoesNotEchoPath(t *testing.T) {
	dir, _ := makeBrandInputs(t)
	link := filepath.Join(t.TempDir(), "synthetic-private-canary")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	var out, stderr bytes.Buffer
	code := Execute(context.Background(), []string{"brand", "validate", link, "--format", "json"}, &out, &stderr)
	if code == 0 || out.Len() != 0 || strings.Contains(stderr.String(), link) {
		t.Fatal("unsafe input accepted or disclosed")
	}
}

func TestBrandValidateRespectsCancellationAndOutputFailure(t *testing.T) {
	dir, _ := makeBrandInputs(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var out, stderr bytes.Buffer
	if code := Execute(ctx, []string{"brand", "validate", dir}, &out, &stderr); code != 130 || out.Len() != 0 {
		t.Fatal("cancellation ignored")
	}
	stderr.Reset()
	if code := Execute(context.Background(), []string{"brand", "validate", dir, "--format", "json"}, brokenWriter{}, &stderr); code != 1 || !strings.Contains(stderr.String(), "OUTPUT_ERROR") {
		t.Fatal("output failure ignored")
	}
}

func TestBrandValidateReportsSpecificErrorsWithoutInput(t *testing.T) {
	for _, tc := range []struct{ file, contents, code string }{
		{"brand.yaml", "not a manifest", "BRAND_INVALID_MANIFEST"},
		{"assets/logo.svg", "<svg><script>synthetic</script></svg>", "BRAND_INVALID_ASSET"},
	} {
		dir, _ := makeBrandInputs(t)
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, tc.file)), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, tc.file), []byte(tc.contents), 0600); err != nil {
			t.Fatal(err)
		}
		var out, stderr bytes.Buffer
		code := Execute(context.Background(), []string{"brand", "validate", dir, "--format", "json"}, &out, &stderr)
		if code != 2 || out.Len() != 0 || !strings.Contains(stderr.String(), tc.code) || strings.Contains(stderr.String(), dir) || strings.Contains(stderr.String(), tc.contents) {
			t.Fatal("incorrect or disclosing diagnostic")
		}
	}
}
