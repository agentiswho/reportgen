//go:build linux

package branding

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func syntheticDir(t *testing.T) (string, *os.Root) {
	t.Helper()
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "assets"), 0700); err != nil {
		t.Fatal(err)
	}
	for name, data := range fixture() {
		if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(name)), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Close() })
	return dir, root
}
func TestReadDirectory(t *testing.T) {
	_, root := syntheticDir(t)
	p, err := ReadDirectory(root, ".")
	if err != nil {
		t.Fatal(err)
	}
	if p.Metadata.ID != "client-brand" || len(p.Files) != 3 {
		t.Fatal("incorrect package")
	}
}
func TestReadDirectoryRejectsSymlink(t *testing.T) {
	dir, root := syntheticDir(t)
	if err := os.Remove(filepath.Join(dir, "assets", "logo.svg")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../brand.yaml", filepath.Join(dir, "assets", "logo.svg")); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadDirectory(root, "."); !errors.Is(err, ErrInvalidPackage) {
		t.Fatalf("got %v", err)
	}
}
func TestReadDirectoryRejectsUnsafeRoots(t *testing.T) {
	dir, root := syntheticDir(t)
	if err := os.Symlink("assets", filepath.Join(dir, "alias")); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"../outside", "alias", "/"} {
		if _, err := ReadDirectory(root, name); !errors.Is(err, ErrInvalidPackage) {
			t.Fatalf("accepted %q: %v", name, err)
		}
	}
}
func TestReadDirectoryRejectsHardlinks(t *testing.T) {
	dir, root := syntheticDir(t)
	if err := os.Link(filepath.Join(dir, "brand.yaml"), filepath.Join(dir, "copy")); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadDirectory(root, "."); !errors.Is(err, ErrInvalidPackage) {
		t.Fatalf("got %v", err)
	}
}
func TestReadDirectoryRejectsLargeFile(t *testing.T) {
	dir, root := syntheticDir(t)
	if err := os.WriteFile(filepath.Join(dir, "tokens.json"), make([]byte, MaxFileBytes+1), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadDirectory(root, "."); !errors.Is(err, ErrLimit) {
		t.Fatalf("got %v", err)
	}
}

func TestReadDirectoryRejectsFIFO(t *testing.T) {
	dir, root := syntheticDir(t)
	if err := unix.Mkfifo(filepath.Join(dir, "pipe"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadDirectory(root, "."); !errors.Is(err, ErrInvalidPackage) {
		t.Fatalf("got %v", err)
	}
}
