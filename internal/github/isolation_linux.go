//go:build linux

package github

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

func trustedDirectory(st unix.Stat_t, privateAncestor bool) bool {
	if st.Mode&unix.S_IFMT != unix.S_IFDIR || st.Uid != 0 && st.Uid != uint32(os.Geteuid()) {
		return false
	}
	return privateAncestor || st.Mode&0o022 == 0 || st.Mode&unix.S_ISVTX != 0
}

// trustedHostsPath checks metadata only. It never opens credential contents.
// Other OS users must not be able to replace any path component or the file.
func trustedHostsPath(dir string) (string, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return "", &Error{Code: "GH_ISOLATION_UNAVAILABLE"}
	}
	fd, err := unix.Open("/", unix.O_PATH|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return "", &Error{Code: "GH_ISOLATION_UNAVAILABLE"}
	}
	defer func() { _ = unix.Close(fd) }()
	var stat unix.Stat_t
	if unix.Fstat(fd, &stat) != nil || !trustedDirectory(stat, false) {
		return "", &Error{Code: "GH_ISOLATION_UNAVAILABLE"}
	}
	privateAncestor := stat.Uid == uint32(os.Geteuid()) && stat.Mode&0o077 == 0
	for _, part := range strings.Split(strings.TrimPrefix(dir, "/"), "/") {
		if part == "" {
			continue
		}
		next, openErr := unix.Openat(fd, part, unix.O_PATH|unix.O_NOFOLLOW|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
		if errors.Is(openErr, unix.ENOENT) {
			return "", nil
		}
		if openErr != nil {
			return "", &Error{Code: "GH_ISOLATION_UNAVAILABLE"}
		}
		_ = unix.Close(fd)
		fd = next
		if unix.Fstat(fd, &stat) != nil || !trustedDirectory(stat, privateAncestor) {
			return "", &Error{Code: "GH_ISOLATION_UNAVAILABLE"}
		}
		if stat.Uid == uint32(os.Geteuid()) && stat.Mode&0o077 == 0 {
			privateAncestor = true
		}
	}
	hostFD, err := unix.Openat(fd, "hosts.yml", unix.O_PATH|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if errors.Is(err, unix.ENOENT) {
		return "", nil
	}
	if err != nil {
		return "", &Error{Code: "GH_ISOLATION_UNAVAILABLE"}
	}
	defer unix.Close(hostFD)
	if unix.Fstat(hostFD, &stat) != nil || stat.Mode&unix.S_IFMT != unix.S_IFREG || stat.Uid != 0 && stat.Uid != uint32(os.Geteuid()) || stat.Mode&0o022 != 0 {
		return "", &Error{Code: "GH_ISOLATION_UNAVAILABLE"}
	}
	return filepath.Join(dir, "hosts.yml"), nil
}

func validateTempParent(parent string) error {
	info, err := os.Lstat(parent)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return &Error{Code: "GH_ISOLATION_UNAVAILABLE"}
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != 0 && stat.Uid != uint32(os.Geteuid()) {
		return &Error{Code: "GH_ISOLATION_UNAVAILABLE"}
	}
	if info.Mode().Perm()&0o022 != 0 && info.Mode()&os.ModeSticky == 0 {
		return &Error{Code: "GH_ISOLATION_UNAVAILABLE"}
	}
	return nil
}

// isolatedGHConfig masks gh's global configuration while leaving gh itself
// responsible for its existing host credentials and any token refresh.
func isolatedGHConfig() (string, func(), error) {
	original := os.Getenv("GH_CONFIG_DIR")
	if original == "" {
		if xdg := os.Getenv("XDG_CONFIG_HOME"); xdg != "" {
			original = filepath.Join(xdg, "gh")
		} else {
			homeDir, err := os.UserHomeDir()
			if err != nil {
				return "", nil, &Error{Code: "GH_ISOLATION_UNAVAILABLE"}
			}
			original = filepath.Join(homeDir, ".config", "gh")
		}
	}
	hosts, err := trustedHostsPath(original)
	if err != nil {
		return "", nil, err
	}
	const parent = "/tmp"
	if err := validateTempParent(parent); err != nil {
		return "", nil, err
	}
	dir, err := os.MkdirTemp(parent, "reportgen-gh-")
	if err != nil {
		return "", nil, &Error{Code: "GH_ISOLATION_UNAVAILABLE"}
	}
	cleanup := func() { _ = os.Chmod(dir, 0o700); _ = os.RemoveAll(dir) }
	file, err := os.OpenFile(filepath.Join(dir, "config.yml"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o400)
	if err != nil {
		cleanup()
		return "", nil, &Error{Code: "GH_ISOLATION_UNAVAILABLE"}
	}
	_, writeErr := file.WriteString("{}\n")
	closeErr := file.Close()
	if writeErr != nil || closeErr != nil {
		cleanup()
		return "", nil, &Error{Code: "GH_ISOLATION_UNAVAILABLE"}
	}
	if hosts != "" {
		if err := os.Symlink(hosts, filepath.Join(dir, "hosts.yml")); err != nil {
			cleanup()
			return "", nil, &Error{Code: "GH_ISOLATION_UNAVAILABLE"}
		}
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		cleanup()
		return "", nil, &Error{Code: "GH_ISOLATION_UNAVAILABLE"}
	}
	return dir, cleanup, nil
}
