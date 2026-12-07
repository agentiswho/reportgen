//go:build linux

package workspace

import (
	"errors"
	"io"
	"os"
	"sync"

	"golang.org/x/sys/unix"
	"modernc.org/sqlite/vfs"
)

// confinedVFS uses one already-open directory descriptor. It allows only the
// database and its rollback journal; WAL and super-journal paths fail closed.
type confinedVFS struct {
	dir           *os.File
	readOnly      bool
	mu            sync.Mutex
	dev, ino      uint64
	bound         bool
	syncDirectory func() error
}

func validVFSName(name string) bool { return name == databaseName || name == databaseName+"-journal" }

func (v *confinedVFS) check(name string, f *os.File) error {
	if !validVFSName(name) {
		return os.ErrPermission
	}
	var file, entry unix.Stat_t
	if err := unix.Fstat(int(f.Fd()), &file); err != nil {
		return err
	}
	if err := unix.Fstatat(int(v.dir.Fd()), name, &entry, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return err
	}
	if file.Mode&unix.S_IFMT != unix.S_IFREG || entry.Mode&unix.S_IFMT != unix.S_IFREG || file.Nlink != 1 || entry.Nlink != 1 || file.Uid != uint32(os.Geteuid()) || file.Mode&0o077 != 0 || file.Dev != entry.Dev || file.Ino != entry.Ino {
		return os.ErrPermission
	}
	if name == databaseName {
		v.mu.Lock()
		defer v.mu.Unlock()
		if v.bound && (v.dev != uint64(file.Dev) || v.ino != file.Ino) {
			return os.ErrPermission
		}
		v.dev, v.ino, v.bound = uint64(file.Dev), file.Ino, true
	}
	return nil
}

func (v *confinedVFS) open(name string, flags int, perm uint32) (*os.File, error) {
	if !validVFSName(name) {
		return nil, os.ErrPermission
	}
	fd, err := unix.Openat(int(v.dir.Fd()), name, flags|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_NONBLOCK, perm)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), "sqlite-file")
	if err := v.check(name, f); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

func (v *confinedVFS) Open(name string, flags vfs.OpenFlag) (vfs.File, vfs.OpenFlag, error) {
	if v.readOnly && flags&(vfs.OpenReadWrite|vfs.OpenCreate|vfs.OpenExclusive) != 0 {
		return nil, 0, os.ErrPermission
	}
	if !validVFSName(name) || flags&vfs.OpenDeleteOnClose != 0 || flags&vfs.OpenWAL != 0 || flags&vfs.OpenSuperJournal != 0 {
		return nil, 0, os.ErrPermission
	}
	mode := unix.O_RDONLY
	if flags&vfs.OpenReadWrite != 0 {
		mode = unix.O_RDWR
	}
	if flags&vfs.OpenCreate != 0 {
		mode |= unix.O_CREAT
	}
	if flags&vfs.OpenExclusive != 0 {
		mode |= unix.O_EXCL
	}
	f, err := v.open(name, mode, 0o600)
	if err != nil {
		return nil, 0, err
	}
	return &confinedFile{owner: v, name: name, file: f, syncDirectory: name == databaseName+"-journal"}, flags, nil
}

func (v *confinedVFS) Delete(name string, syncDir bool) error {
	if v.readOnly {
		return os.ErrPermission
	}
	if name != databaseName+"-journal" {
		return os.ErrPermission
	}
	var st unix.Stat_t
	if err := unix.Fstatat(int(v.dir.Fd()), name, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFREG || st.Nlink != 1 || st.Uid != uint32(os.Geteuid()) || st.Mode&0o077 != 0 {
		return os.ErrPermission
	}
	if err := unix.Unlinkat(int(v.dir.Fd()), name, 0); err != nil {
		return err
	}
	if syncDir {
		return v.dir.Sync()
	}
	return nil
}

func (v *confinedVFS) Access(name string, _ vfs.AccessFlag) (bool, error) {
	if name == databaseName+"-wal" || name == databaseName+"-shm" {
		var st unix.Stat_t
		err := unix.Fstatat(int(v.dir.Fd()), name, &st, unix.AT_SYMLINK_NOFOLLOW)
		if errors.Is(err, unix.ENOENT) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		return false, os.ErrPermission
	}
	if !validVFSName(name) {
		return false, os.ErrPermission
	}
	var st unix.Stat_t
	err := unix.Fstatat(int(v.dir.Fd()), name, &st, unix.AT_SYMLINK_NOFOLLOW)
	if errors.Is(err, unix.ENOENT) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFREG || st.Nlink != 1 || st.Uid != uint32(os.Geteuid()) || st.Mode&0o077 != 0 {
		return false, os.ErrPermission
	}
	return true, nil
}

func (v *confinedVFS) FullPathname(name string) (string, error) {
	if name != databaseName {
		return "", os.ErrPermission
	}
	return name, nil
}

func (v *confinedVFS) OpenLock(name string) (vfs.Locker, error) {
	if name != databaseName {
		return nil, os.ErrPermission
	}
	f, err := v.open(name, unix.O_RDWR, 0)
	if err != nil {
		return nil, err
	}
	return &confinedLock{owner: v, file: f}, nil
}

type confinedFile struct {
	owner         *confinedVFS
	name          string
	file          *os.File
	mu            sync.Mutex
	syncDirectory bool
}

func (f *confinedFile) ReadAt(p []byte, off int64) (int, error) {
	if err := f.owner.check(f.name, f.file); err != nil {
		return 0, err
	}
	return f.file.ReadAt(p, off)
}
func (f *confinedFile) WriteAt(p []byte, off int64) (int, error) {
	if f.owner.readOnly {
		return 0, os.ErrPermission
	}
	if err := f.owner.check(f.name, f.file); err != nil {
		return 0, err
	}
	n, err := f.file.WriteAt(p, off)
	if err == nil && n != len(p) {
		err = io.ErrShortWrite
	}
	return n, err
}
func (f *confinedFile) Close() error { return f.file.Close() }
func (f *confinedFile) Truncate(size int64) error {
	if f.owner.readOnly {
		return os.ErrPermission
	}
	if err := f.owner.check(f.name, f.file); err != nil {
		return err
	}
	return f.file.Truncate(size)
}
func (f *confinedFile) Sync(vfs.SyncFlag) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.owner.check(f.name, f.file); err != nil {
		return err
	}
	if err := f.file.Sync(); err != nil {
		return err
	}
	if f.syncDirectory {
		sync := f.owner.dir.Sync
		if f.owner.syncDirectory != nil {
			sync = f.owner.syncDirectory
		}
		if err := sync(); err != nil {
			return err
		}
		f.syncDirectory = false
	}
	return nil
}
func (f *confinedFile) Size() (int64, error) {
	if err := f.owner.check(f.name, f.file); err != nil {
		return 0, err
	}
	info, err := f.file.Stat()
	if err != nil {
		return 0, err
	}
	return info.Size(), nil
}

const (
	pendingByte  = 0x40000000
	reservedByte = pendingByte + 1
	sharedFirst  = pendingByte + 2
	sharedSize   = 510
)

type confinedLock struct {
	owner *confinedVFS
	file  *os.File
}

func (l *confinedLock) set(kind int16, start, length int64) error {
	if err := l.owner.check(databaseName, l.file); err != nil {
		return err
	}
	lock := unix.Flock_t{Type: kind, Whence: io.SeekStart, Start: start, Len: length}
	err := unix.FcntlFlock(l.file.Fd(), unix.F_OFD_SETLK, &lock)
	if errors.Is(err, unix.EAGAIN) || errors.Is(err, unix.EACCES) {
		return vfs.ErrBusy
	}
	return err
}

func (l *confinedLock) Lock(level vfs.LockLevel) error {
	switch level {
	case vfs.LockShared:
		if err := l.set(unix.F_RDLCK, pendingByte, 1); err != nil {
			return err
		}
		err := l.set(unix.F_RDLCK, sharedFirst, sharedSize)
		if unlock := l.set(unix.F_UNLCK, pendingByte, 1); unlock != nil {
			return unlock
		}
		return err
	case vfs.LockReserved:
		return l.set(unix.F_WRLCK, reservedByte, 1)
	case vfs.LockPending:
		return l.set(unix.F_WRLCK, pendingByte, 1)
	case vfs.LockExclusive:
		return l.set(unix.F_WRLCK, sharedFirst, sharedSize)
	default:
		return os.ErrInvalid
	}
}

func (l *confinedLock) Unlock(level vfs.LockLevel) error {
	if level == vfs.LockNone {
		return l.set(unix.F_UNLCK, 0, 0)
	}
	if level != vfs.LockShared {
		return os.ErrInvalid
	}
	if err := l.set(unix.F_RDLCK, sharedFirst, sharedSize); err != nil {
		return err
	}
	return l.set(unix.F_UNLCK, pendingByte, 2)
}

func (l *confinedLock) CheckReserved() (bool, error) {
	if err := l.owner.check(databaseName, l.file); err != nil {
		return false, err
	}
	lock := unix.Flock_t{Type: unix.F_WRLCK, Whence: io.SeekStart, Start: reservedByte, Len: 1}
	if err := unix.FcntlFlock(l.file.Fd(), unix.F_OFD_GETLK, &lock); err != nil {
		return false, err
	}
	return lock.Type != unix.F_UNLCK, nil
}

func (l *confinedLock) Close() error { return l.file.Close() }
