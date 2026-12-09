//go:build linux

package branding

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

// ReadPath validates a user-selected package directory or ZIP without following
// symlinks. It keeps file contents in memory and never extracts an archive.
// Parent traversal is rejected; callers can instead supply an absolute path.
func ReadPath(name string) (Package, error) {
	if name == "" || strings.IndexByte(name, 0) >= 0 {
		return Package{}, ErrInvalidPackage
	}
	for _, part := range strings.Split(name, "/") {
		if part == ".." {
			return Package{}, ErrInvalidPackage
		}
	}
	abs, err := filepath.Abs(name)
	if err != nil {
		return Package{}, ErrInvalidPackage
	}
	base, err := unix.Open("/", unix.O_PATH|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return Package{}, ErrInvalidPackage
	}
	defer unix.Close(base)
	path := strings.TrimPrefix(abs, "/")
	if path == "" {
		path = "."
	}
	how := &unix.OpenHow{Flags: unix.O_PATH | unix.O_CLOEXEC, Resolve: unix.RESOLVE_BENEATH | unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_NO_MAGICLINKS}
	fd, err := unix.Openat2(base, path, how)
	if errors.Is(err, unix.ENOSYS) {
		return Package{}, ErrPathUnsupported
	}
	if err != nil {
		return Package{}, ErrInvalidPackage
	}
	pinned := os.NewFile(uintptr(fd), "brand-selected-path")
	defer pinned.Close()
	info, err := pinned.Stat()
	if err != nil {
		return Package{}, ErrInvalidPackage
	}
	if info.IsDir() {
		root, err := os.OpenRoot(fmt.Sprintf("/proc/self/fd/%d", fd))
		if err != nil {
			return Package{}, ErrPathUnsupported
		}
		defer root.Close()
		current, err := root.Stat(".")
		if err != nil || !os.SameFile(info, current) {
			return Package{}, ErrInvalidPackage
		}
		return ReadDirectory(root, ".")
	}
	var st unix.Stat_t
	if !info.Mode().IsRegular() || unix.Fstat(fd, &st) != nil || st.Nlink != 1 {
		return Package{}, ErrInvalidPackage
	}
	reopened, err := unix.Open(fmt.Sprintf("/proc/self/fd/%d", fd), unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NONBLOCK, 0)
	if err != nil {
		return Package{}, ErrPathUnsupported
	}
	file := os.NewFile(uintptr(reopened), "brand-selected-archive")
	defer file.Close()
	current, err := file.Stat()
	if err != nil || !os.SameFile(info, current) {
		return Package{}, ErrInvalidPackage
	}
	return ReadZIP(file, current.Size())
}
