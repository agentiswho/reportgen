//go:build linux

package github

import (
	"bytes"
	"context"
	"debug/elf"
	"errors"
	"os"
	"os/exec"
	"syscall"

	"golang.org/x/sys/unix"
)

type pinnedGH struct{ file *os.File }

// pinGH verifies file metadata and keeps the same executable inode open for
// version detection and the subsequent request. Same-user processes and root
// remain trusted, as for the local workspace.
func pinGH(name string) (*pinnedGH, error) {
	return pinGHFile(name, false)
}

func pinGHFile(name string, allowScript bool) (*pinnedGH, error) {
	path, err := exec.LookPath(name)
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist) {
			return nil, &Error{Code: "GH_NOT_FOUND"}
		}
		return nil, &Error{Code: "GH_EXECUTABLE_UNTRUSTED"}
	}
	file, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, &Error{Code: "GH_NOT_FOUND"}
		}
		return nil, &Error{Code: "GH_EXECUTABLE_UNTRUSTED"}
	}
	reject := func() (*pinnedGH, error) { _ = file.Close(); return nil, &Error{Code: "GH_EXECUTABLE_UNTRUSTED"} }
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0 || info.Mode().Perm()&0o022 != 0 {
		return reject()
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != 0 && stat.Uid != uint32(os.Geteuid()) {
		return reject()
	}
	if !allowScript {
		var magic [4]byte
		if n, err := file.ReadAt(magic[:], 0); err != nil || n != len(magic) || !bytes.Equal(magic[:], []byte{0x7f, 'E', 'L', 'F'}) {
			return reject()
		}
		binary, err := elf.NewFile(file)
		if err != nil {
			return reject()
		}
		for _, program := range binary.Progs {
			if program.Type == elf.PT_INTERP || program.Type == elf.PT_DYNAMIC {
				return reject()
			}
		}
	}
	var fs unix.Statfs_t
	if err := unix.Statfs("/proc", &fs); err != nil || fs.Type != unix.PROC_SUPER_MAGIC {
		return reject()
	}
	return &pinnedGH{file: file}, nil
}

func (p *pinnedGH) command(ctx context.Context, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "/proc/self/fd/3", args...)
	cmd.ExtraFiles = []*os.File{p.file}
	return cmd
}
func (p *pinnedGH) close() { _ = p.file.Close() }
