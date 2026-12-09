//go:build linux

package branding

import (
	"fmt"
	"io"
	"os"
	"path"

	"golang.org/x/sys/unix"
)

// ReadDirectory reads a package relative to an already-authorized root. The
// root and its parent selection are the caller's responsibility. Components
// inside the root are opened without following symlinks or crossing mounts.
// A concurrently changing tree can fail validation; callers requiring an
// atomic cross-file snapshot must prevent concurrent mutation themselves.
func ReadDirectory(root *os.Root, name string) (Package, error) {
	if root == nil || (name != "." && !validPackagePath(name)) {
		return Package{}, ErrInvalidPackage
	}
	base, err := root.Open(".")
	if err != nil {
		return Package{}, ErrInvalidPackage
	}
	defer base.Close()
	how := &unix.OpenHow{Flags: unix.O_RDONLY | unix.O_DIRECTORY | unix.O_CLOEXEC | unix.O_NONBLOCK, Resolve: unix.RESOLVE_BENEATH | unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_NO_MAGICLINKS | unix.RESOLVE_NO_XDEV}
	fd, err := unix.Openat2(int(base.Fd()), name, how)
	if err != nil {
		return Package{}, ErrInvalidPackage
	}
	dir := os.NewFile(uintptr(fd), "brand-directory")
	defer dir.Close()
	files := make(map[string][]byte)
	count, total := 0, 0
	if err := readDirectoryFiles(dir, dir, "", files, &count, &total); err != nil {
		return Package{}, err
	}
	return validatedPackage(files)
}
func readDirectoryFiles(anchor, dir *os.File, prefix string, files map[string][]byte, count, total *int) error {
	entries, err := dir.ReadDir(MaxFiles - *count + 1)
	if err != nil && err != io.EOF {
		return ErrInvalidPackage
	}
	if len(entries) > MaxFiles-*count {
		return ErrLimit
	}
	*count += len(entries)
	for _, entry := range entries {
		name := entry.Name()
		rel := name
		if prefix != "" {
			rel = path.Join(prefix, name)
		}
		if !validPackagePath(rel) {
			return ErrInvalidPackage
		}
		file, info, err := openPackageEntry(anchor, rel)
		if err != nil {
			return ErrInvalidPackage
		}
		if info.IsDir() {
			err = readDirectoryFiles(anchor, file, rel, files, count, total)
			file.Close()
			if err != nil {
				return err
			}
			continue
		}
		if info.Size() > MaxFileBytes || info.Size() > int64(MaxPackageBytes-*total) {
			file.Close()
			return ErrLimit
		}
		data, err := io.ReadAll(io.LimitReader(file, MaxFileBytes+1))
		closeErr := file.Close()
		if err != nil || closeErr != nil {
			return ErrInvalidPackage
		}
		if len(data) > MaxFileBytes || len(data) > MaxPackageBytes-*total {
			return ErrLimit
		}
		*total += len(data)
		files[rel] = data
	}
	return nil
}

// Open each entry relative to the selected root, even if a previously opened
// child directory is moved. O_PATH avoids opening special devices or FIFOs
// for reading. Reopen only an already-pinned regular file or directory through
// the kernel descriptor path, then verify it refers to the same inode.
func openPackageEntry(dir *os.File, name string) (*os.File, os.FileInfo, error) {
	how := &unix.OpenHow{Flags: unix.O_PATH | unix.O_CLOEXEC, Resolve: unix.RESOLVE_BENEATH | unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_NO_MAGICLINKS | unix.RESOLVE_NO_XDEV}
	fd, err := unix.Openat2(int(dir.Fd()), name, how)
	if err != nil {
		return nil, nil, ErrInvalidPackage
	}
	pinned := os.NewFile(uintptr(fd), "brand-pinned-entry")
	defer pinned.Close()
	info, err := pinned.Stat()
	if err != nil {
		return nil, nil, ErrInvalidPackage
	}
	var st unix.Stat_t
	if unix.Fstat(fd, &st) != nil || (!info.IsDir() && (!info.Mode().IsRegular() || st.Nlink != 1)) {
		return nil, nil, ErrInvalidPackage
	}
	flags := unix.O_RDONLY | unix.O_CLOEXEC | unix.O_NONBLOCK
	if info.IsDir() {
		flags |= unix.O_DIRECTORY
	}
	reopened, err := unix.Open(fmt.Sprintf("/proc/self/fd/%d", fd), flags, 0)
	if err != nil {
		return nil, nil, ErrInvalidPackage
	}
	file := os.NewFile(uintptr(reopened), "brand-entry")
	current, err := file.Stat()
	if err != nil || !os.SameFile(info, current) {
		file.Close()
		return nil, nil, ErrInvalidPackage
	}
	return file, current, nil
}
