//go:build linux

package workspace

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

// journalWriterBusy checks the SQLite reserved lock without acquiring it.
func journalWriterBusy(store *os.Root) (bool, error) {
	f, err := openFileAt(store, databaseName, os.O_RDONLY, 0, true)
	if err != nil {
		return false, failure("DATABASE_ERROR")
	}
	defer f.Close()
	lock := unix.Flock_t{Type: unix.F_WRLCK, Whence: io.SeekStart, Start: reservedByte, Len: 1}
	if err := unix.FcntlFlock(f.Fd(), unix.F_OFD_GETLK, &lock); err != nil {
		return false, failure("DATABASE_ERROR")
	}
	return lock.Type != unix.F_UNLCK, nil
}

// openRoot uses openat2 without following symlinks. The returned descriptor
// continues to refer to the selected directory even if an ancestor is moved.
func openRoot(name string, create bool) (*os.Root, string, error) {
	if name == "" {
		name = "."
	}
	for _, part := range strings.Split(name, "/") {
		if part == ".." {
			return nil, "", failure("PATH_NOT_ALLOWED")
		}
	}
	abs, err := filepath.Abs(name)
	if err != nil {
		return nil, "", failure("PATH_NOT_ALLOWED")
	}
	base, err := unix.Open("/", unix.O_PATH|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, "", failure("WORKSPACE_ERROR")
	}
	defer unix.Close(base)
	how := &unix.OpenHow{Flags: unix.O_RDONLY | unix.O_DIRECTORY | unix.O_CLOEXEC, Resolve: unix.RESOLVE_BENEATH | unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_NO_MAGICLINKS}
	openPath := strings.TrimPrefix(abs, "/")
	if openPath == "" {
		openPath = "."
	}
	fd, err := unix.Openat2(base, openPath, how)
	if errors.Is(err, unix.ENOENT) && create && abs != "/" {
		parent := strings.TrimPrefix(filepath.Dir(abs), "/")
		if parent == "" {
			parent = "."
		}
		parentFD, perr := unix.Openat2(base, parent, how)
		if perr != nil {
			return nil, "", failure("PATH_NOT_ALLOWED")
		}
		defer unix.Close(parentFD)
		if err = unix.Mkdirat(parentFD, filepath.Base(abs), 0o700); err != nil {
			return nil, "", failure("WORKSPACE_ERROR")
		}
		fd, err = unix.Openat2(parentFD, filepath.Base(abs), how)
	}
	if err != nil {
		return nil, "", failure("PATH_NOT_ALLOWED")
	}
	f := os.NewFile(uintptr(fd), "workspace-root")
	defer f.Close()
	var stat unix.Stat_t
	if err := unix.Fstat(fd, &stat); err != nil || stat.Uid != uint32(os.Geteuid()) || stat.Mode&0o022 != 0 {
		return nil, "", failure("WORKSPACE_PERMISSIONS")
	}
	root, err := os.OpenRoot(fmt.Sprintf("/proc/self/fd/%d", fd))
	if err != nil {
		return nil, "", failure("WORKSPACE_PLATFORM_UNSUPPORTED")
	}
	opened, err1 := root.Stat(".")
	original, err2 := f.Stat()
	if err1 != nil || err2 != nil || !os.SameFile(opened, original) {
		root.Close()
		return nil, "", failure("PATH_NOT_ALLOWED")
	}
	return root, abs, nil
}

func openFileAt(root *os.Root, name string, flags int, mode uint32, private bool) (*os.File, error) {
	if name == "" || name == "." || name == ".." || strings.Contains(name, "/") {
		return nil, failure("PATH_NOT_ALLOWED")
	}
	dir, err := root.Open(".")
	if err != nil {
		return nil, failure("WORKSPACE_ERROR")
	}
	defer dir.Close()
	fd, err := unix.Openat(int(dir.Fd()), name, flags|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_NONBLOCK, mode)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), "workspace-file")
	info, err := f.Stat()
	var st unix.Stat_t
	if err != nil || unix.Fstat(fd, &st) != nil || !info.Mode().IsRegular() || st.Nlink != 1 || st.Uid != uint32(os.Geteuid()) || info.Mode().Perm()&0o022 != 0 || (private && info.Mode().Perm()&0o077 != 0) {
		f.Close()
		return nil, failure("PATH_NOT_ALLOWED")
	}
	return f, nil
}

func childRoot(parent *os.Root, name string) (*os.Root, error) {
	if name == "" || name == "." || name == ".." || strings.Contains(name, "/") {
		return nil, failure("PATH_NOT_ALLOWED")
	}
	dir, err := parent.Open(".")
	if err != nil {
		return nil, failure("WORKSPACE_ERROR")
	}
	defer dir.Close()
	fd, err := unix.Openat(int(dir.Fd()), name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, failure("PATH_NOT_ALLOWED")
	}
	f := os.NewFile(uintptr(fd), "workspace-directory")
	defer f.Close()
	var st unix.Stat_t
	if unix.Fstat(fd, &st) != nil || st.Uid != uint32(os.Geteuid()) || st.Mode&0o077 != 0 {
		return nil, failure("WORKSPACE_PERMISSIONS")
	}
	root, err := os.OpenRoot(fmt.Sprintf("/proc/self/fd/%d", fd))
	if err != nil {
		return nil, failure("WORKSPACE_PLATFORM_UNSUPPORTED")
	}
	a, e1 := f.Stat()
	b, e2 := root.Stat(".")
	if e1 != nil || e2 != nil || !os.SameFile(a, b) {
		root.Close()
		return nil, failure("PATH_NOT_ALLOWED")
	}
	return root, nil
}

func acquireInitLock(root *os.Root) (*os.File, error) {
	f, err := openFileAt(root, ".reportgen.lock", unix.O_CREAT|unix.O_RDWR, 0o600, true)
	if err != nil {
		return nil, failure("PATH_NOT_ALLOWED")
	}
	if err := lockFile(f); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

func randomID() (string, error) {
	var data [16]byte
	if _, err := rand.Read(data[:]); err != nil {
		return "", failure("WORKSPACE_ERROR")
	}
	return hex.EncodeToString(data[:]), nil
}

func syncDir(root *os.Root) error {
	f, err := root.Open(".")
	if err != nil {
		return failure("WORKSPACE_ERROR")
	}
	defer f.Close()
	if err := f.Sync(); err != nil {
		return failure("WORKSPACE_ERROR")
	}
	return nil
}

func installNoReplace(root *os.Root, stage string) error {
	dir, err := root.Open(".")
	if err != nil {
		return failure("WORKSPACE_ERROR")
	}
	defer dir.Close()
	if err := unix.Renameat2(int(dir.Fd()), stage, int(dir.Fd()), ".reportgen", unix.RENAME_NOREPLACE); err != nil {
		if errors.Is(err, unix.EEXIST) {
			return failure("WORKSPACE_EXISTS")
		}
		return failure("WORKSPACE_ERROR")
	}
	return syncDir(root)
}

func linkConfig(root *os.Root, staged *os.File) error {
	return linkAnonymous(root, staged, "reportgen.yaml")
}

func linkAnonymous(root *os.Root, staged *os.File, name string) error {
	if name == "" || name == "." || name == ".." || strings.Contains(name, "/") {
		return failure("PATH_NOT_ALLOWED")
	}
	dir, err := root.Open(".")
	if err != nil {
		return failure("WORKSPACE_ERROR")
	}
	defer dir.Close()
	if err := unix.Linkat(unix.AT_FDCWD, fmt.Sprintf("/proc/self/fd/%d", staged.Fd()), int(dir.Fd()), name, unix.AT_SYMLINK_FOLLOW); err != nil {
		if errors.Is(err, unix.EEXIST) {
			return failure("WORKSPACE_CONFIG_CONFLICT")
		}
		return failure("WORKSPACE_ERROR")
	}
	info, err1 := staged.Stat()
	linked, err2 := root.Lstat(name)
	if err1 != nil || err2 != nil || !os.SameFile(info, linked) {
		return failure("WORKSPACE_CONFIG_CONFLICT")
	}
	return syncDir(root)
}

func newConfigTemp(stage *os.Root) (*os.File, error) {
	dir, err := stage.Open(".")
	if err != nil {
		return nil, failure("WORKSPACE_ERROR")
	}
	defer dir.Close()
	fd, err := unix.Openat(int(dir.Fd()), ".", unix.O_TMPFILE|unix.O_RDWR|unix.O_CLOEXEC, 0o600)
	if err != nil {
		return nil, failure("WORKSPACE_PLATFORM_UNSUPPORTED")
	}
	return os.NewFile(uintptr(fd), "workspace-config"), nil
}
