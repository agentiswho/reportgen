//go:build linux

package branding

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func TestReadPathDirectoryAndArchive(t *testing.T) {
	dir, _ := syntheticDir(t)
	got, err := ReadPath(dir)
	if err != nil || got.Metadata.ID != "client-brand" {
		t.Fatal("directory validation failed")
	}
	archive := filepath.Join(t.TempDir(), "brand.zip")
	if err := os.WriteFile(archive, syntheticZIP(t, zipFixture()), 0600); err != nil {
		t.Fatal(err)
	}
	got, err = ReadPath(archive)
	if err != nil || got.Metadata.ID != "client-brand" {
		t.Fatal("archive validation failed")
	}
}

func TestReadPathRejectsUnsafeInput(t *testing.T) {
	dir, _ := syntheticDir(t)
	base := t.TempDir()
	link := filepath.Join(base, "link")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(base, "brand.zip")
	if err := os.WriteFile(archive, syntheticZIP(t, zipFixture()), 0600); err != nil {
		t.Fatal(err)
	}
	hardlink := filepath.Join(base, "hardlink.zip")
	if err := os.Link(archive, hardlink); err != nil {
		t.Fatal(err)
	}
	pipe := filepath.Join(base, "pipe")
	if err := unix.Mkfifo(pipe, 0600); err != nil {
		t.Fatal(err)
	}
	traversal := dir + "/../" + filepath.Base(dir)
	for _, input := range []string{"", link, filepath.Join(link, "assets"), hardlink, pipe, traversal} {
		if _, err := ReadPath(input); !errors.Is(err, ErrInvalidPackage) {
			t.Fatal("unsafe path accepted")
		}
	}
	unsafeZIP := filepath.Join(base, "unsafe.zip")
	if err := os.WriteFile(unsafeZIP, syntheticZIP(t, append(zipFixture(), zipItem{name: "../outside", data: []byte("synthetic")})), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadPath(unsafeZIP); !errors.Is(err, ErrInvalidPackage) {
		t.Fatal("unsafe archive accepted")
	}
}
