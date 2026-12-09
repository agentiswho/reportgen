//go:build linux

package branding

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	"golang.org/x/sys/unix"
)

var (
	ErrBrandConflict     = errors.New("brand version already exists")
	ErrBrandNotFound     = errors.New("brand version not found")
	ErrRegistry          = errors.New("brand registry error")
	ErrRegistryUncertain = errors.New("brand publication durability uncertain")
)

const maxRegistryEntries = 1024

// ImportBrand publishes a validated package under brands/<id>/<version> in an
// already-authorized root. It never replaces an existing version. The caller
// must not mutate files during this call. Registry permissions are private to the
// effective user; root selection and workspace authorization remain the caller's
// responsibility. An interrupted attempt may leave an ignored staging directory.
func ImportBrand(root *os.Root, files map[string][]byte) (Metadata, error) {
	if root == nil {
		return Metadata{}, ErrRegistry
	}
	if len(files) > MaxFiles {
		return Metadata{}, ErrLimit
	}
	total := 0
	snapshot := make(map[string][]byte, len(files))
	for name, b := range files {
		if !validPackagePath(name) {
			return Metadata{}, ErrInvalidPackage
		}
		if len(b) > MaxFileBytes || len(b) > MaxPackageBytes-total {
			return Metadata{}, ErrLimit
		}
		total += len(b)
		snapshot[name] = append([]byte(nil), b...)
	}
	meta, err := Validate(snapshot)
	if err != nil {
		return Metadata{}, err
	}
	base, err := root.Open(".")
	if err != nil {
		return Metadata{}, ErrRegistry
	}
	defer base.Close()
	brands, err := registryDir(int(base.Fd()), "brands", true)
	if err != nil {
		return Metadata{}, err
	}
	defer brands.Close()
	lock, err := lockRegistry(brands, true)
	if err != nil {
		return Metadata{}, err
	}
	defer unlockRegistry(lock)
	count, knownIDs, err := inspectRegistry(brands, true)
	if err != nil {
		return Metadata{}, err
	}
	if !knownIDs[meta.ID] && (count >= maxRegistryEntries || len(knownIDs) >= maxRegistryEntries) {
		return Metadata{}, ErrLimit
	}
	id, err := registryDir(int(brands.Fd()), meta.ID, true)
	if err != nil {
		return Metadata{}, err
	}
	defer id.Close()
	var existing unix.Stat_t
	if err := unix.Fstatat(int(id.Fd()), meta.Version, &existing, unix.AT_SYMLINK_NOFOLLOW); err == nil {
		return Metadata{}, ErrBrandConflict
	} else if !errors.Is(err, unix.ENOENT) {
		return Metadata{}, ErrRegistry
	}
	if count >= maxRegistryEntries {
		return Metadata{}, ErrLimit
	}
	random := make([]byte, 16)
	if _, err = rand.Read(random); err != nil {
		return Metadata{}, ErrRegistry
	}
	stageName := ".stage-" + hex.EncodeToString(random)
	if err = unix.Mkdirat(int(id.Fd()), stageName, 0700); err != nil {
		return Metadata{}, ErrRegistry
	}
	defer func() { _ = cleanupRegistryStage(int(id.Fd()), stageName) }()
	stage, err := registryDir(int(id.Fd()), stageName, false)
	if err != nil {
		return Metadata{}, err
	}
	defer stage.Close()
	names := make([]string, 0, len(snapshot))
	for name := range snapshot {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if err = writeRegistryFile(int(stage.Fd()), "package/"+name, snapshot[name]); err != nil {
			return Metadata{}, err
		}
	}
	if err = writeRegistryFile(int(stage.Fd()), "integrity.sha256", []byte(BrandDigest(meta)+"\n")); err != nil {
		return Metadata{}, err
	}
	if err = unix.Fsync(int(stage.Fd())); err != nil {
		return Metadata{}, ErrRegistry
	}
	err = unix.Renameat2(int(id.Fd()), stageName, int(id.Fd()), meta.Version, unix.RENAME_NOREPLACE)
	if errors.Is(err, unix.EEXIST) {
		return Metadata{}, ErrBrandConflict
	}
	if err != nil {
		return Metadata{}, ErrRegistry
	}
	if unix.Fsync(int(id.Fd())) != nil {
		return Metadata{}, ErrRegistryUncertain
	}
	return meta, nil
}

// ShowBrand revalidates the stored bytes; identity must match the requested key.
func ShowBrand(root *os.Root, id, version string) (Package, error) {
	if root == nil || !idPattern.MatchString(id) || !versionPattern.MatchString(version) {
		return Package{}, ErrBrandNotFound
	}
	base, err := root.Open(".")
	if err != nil {
		return Package{}, ErrRegistry
	}
	defer base.Close()
	brands, err := registryDir(int(base.Fd()), "brands", false)
	if err != nil {
		return Package{}, err
	}
	defer brands.Close()
	brand, err := registryDir(int(brands.Fd()), id, false)
	if err != nil {
		return Package{}, err
	}
	defer brand.Close()
	versionDir, err := registryDir(int(brand.Fd()), version, false)
	if err != nil {
		return Package{}, err
	}
	defer versionDir.Close()
	pinned, err := os.OpenRoot(fmt.Sprintf("/proc/self/fd/%d", versionDir.Fd()))
	if err != nil {
		return Package{}, ErrRegistry
	}
	defer pinned.Close()
	original, err1 := versionDir.Stat()
	reopened, err2 := pinned.Stat(".")
	if err1 != nil || err2 != nil || !os.SameFile(original, reopened) {
		return Package{}, ErrRegistry
	}
	entries, err := versionDir.ReadDir(3)
	if err != nil && err != io.EOF {
		return Package{}, ErrRegistry
	}
	if len(entries) != 2 {
		return Package{}, ErrRegistry
	}
	names := map[string]bool{}
	for _, entry := range entries {
		names[entry.Name()] = true
	}
	if !names["package"] || !names["integrity.sha256"] {
		return Package{}, ErrRegistry
	}
	marker, _, err := openPackageEntry(versionDir, "integrity.sha256")
	if err != nil {
		return Package{}, ErrRegistry
	}
	digest, readErr := io.ReadAll(io.LimitReader(marker, 66))
	closeErr := marker.Close()
	if readErr != nil || closeErr != nil || len(digest) != 65 {
		return Package{}, ErrRegistry
	}
	p, err := ReadDirectory(pinned, "package")
	if err != nil {
		return Package{}, ErrRegistry
	}
	if string(digest) != BrandDigest(p.Metadata)+"\n" {
		return Package{}, ErrRegistry
	}
	if p.Metadata.ID != id || p.Metadata.Version != version {
		return Package{}, ErrRegistry
	}
	return p, nil
}

// ListBrands returns validated versions sorted by ID and version. An invalid
// or unreadable entry fails the list rather than silently omitting data.
func ListBrands(root *os.Root) ([]Metadata, error) {
	if root == nil {
		return nil, ErrRegistry
	}
	base, err := root.Open(".")
	if err != nil {
		return nil, ErrRegistry
	}
	defer base.Close()
	brands, err := registryDir(int(base.Fd()), "brands", false)
	if errors.Is(err, ErrBrandNotFound) {
		return []Metadata{}, nil
	}
	if err != nil {
		return nil, err
	}
	defer brands.Close()
	lock, err := lockRegistry(brands, false)
	if errors.Is(err, ErrBrandNotFound) {
		// A crash can leave only the empty brands directory. Returning empty
		// is read-only and linearizes before any concurrent import publishes.
		entries, readErr := brands.ReadDir(1)
		if readErr != nil && readErr != io.EOF {
			return nil, ErrRegistry
		}
		if len(entries) == 0 {
			return []Metadata{}, nil
		}
		// Initialization may have created the lock after our first lookup.
		// Retry once and reset the directory cursor before listing under lock.
		lock, err = lockRegistry(brands, false)
		if err != nil {
			return nil, ErrRegistry
		}
		if _, err = brands.Seek(0, io.SeekStart); err != nil {
			unlockRegistry(lock)
			return nil, ErrRegistry
		}
	} else if err != nil {
		return nil, err
	}
	defer unlockRegistry(lock)
	ids, err := registryEntries(brands)
	if err != nil {
		return nil, err
	}
	result := []Metadata{}
	for _, id := range ids {
		if id == ".registry-lock" {
			continue
		}
		if !idPattern.MatchString(id) {
			return nil, ErrRegistry
		}
		dir, err := registryDir(int(brands.Fd()), id, false)
		if err != nil {
			return nil, ErrRegistry
		}
		versions, err := registryEntries(dir)
		dir.Close()
		if err != nil {
			return nil, err
		}
		for _, v := range versions {
			if strings.HasPrefix(v, ".stage-") {
				continue
			}
			if !versionPattern.MatchString(v) {
				return nil, ErrRegistry
			}
			if len(result) >= maxRegistryEntries {
				return nil, ErrRegistry
			}
			p, err := ShowBrand(root, id, v)
			if err != nil {
				return nil, ErrRegistry
			}
			result = append(result, p.Metadata)
		}
	}
	return result, nil
}
func registryEntries(dir *os.File) ([]string, error) {
	entries, err := dir.ReadDir(maxRegistryEntries + 2)
	if err != nil && err != io.EOF {
		return nil, ErrRegistry
	}
	if len(entries) > maxRegistryEntries+1 {
		return nil, ErrRegistry
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	return names, nil
}
func registryDir(parent int, name string, create bool) (*os.File, error) {
	if create {
		if err := unix.Mkdirat(parent, name, 0700); err != nil && !errors.Is(err, unix.EEXIST) {
			return nil, ErrRegistry
		}
		if err := unix.Fsync(parent); err != nil {
			return nil, ErrRegistry
		}
	}
	how := &unix.OpenHow{Flags: unix.O_RDONLY | unix.O_DIRECTORY | unix.O_CLOEXEC | unix.O_NONBLOCK, Resolve: unix.RESOLVE_BENEATH | unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_NO_MAGICLINKS | unix.RESOLVE_NO_XDEV}
	fd, err := unix.Openat2(parent, name, how)
	if errors.Is(err, unix.ENOENT) {
		return nil, ErrBrandNotFound
	}
	if err != nil {
		return nil, ErrRegistry
	}
	file := os.NewFile(uintptr(fd), "brand-registry-directory")
	var st unix.Stat_t
	if unix.Fstat(fd, &st) != nil || st.Uid != uint32(os.Geteuid()) || st.Mode&0077 != 0 {
		file.Close()
		return nil, ErrRegistry
	}
	return file, nil
}
func writeRegistryFile(dir int, name string, data []byte) error {
	parts := strings.Split(name, "/")
	current := dir
	var opened []*os.File
	defer func() {
		for i := len(opened) - 1; i >= 0; i-- {
			opened[i].Close()
		}
	}()
	for _, part := range parts[:len(parts)-1] {
		sub, err := registryDir(current, part, true)
		if err != nil {
			return err
		}
		opened = append(opened, sub)
		current = int(sub.Fd())
	}
	fd, err := unix.Openat(current, parts[len(parts)-1], unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_NONBLOCK, 0600)
	if err != nil {
		return ErrRegistry
	}
	file := os.NewFile(uintptr(fd), "brand-registry-file")
	_, err = file.Write(data)
	if err == nil {
		err = file.Sync()
	}
	closeErr := file.Close()
	if err != nil || closeErr != nil {
		return ErrRegistry
	}
	if unix.Fsync(current) != nil {
		return ErrRegistry
	}
	return nil
}

func lockRegistry(brands *os.File, exclusive bool) (*os.File, error) {
	flags := unix.O_RDONLY | unix.O_CLOEXEC | unix.O_NOFOLLOW | unix.O_NONBLOCK
	if exclusive {
		flags = unix.O_RDWR | unix.O_CREAT | unix.O_CLOEXEC | unix.O_NOFOLLOW | unix.O_NONBLOCK
	}
	fd, err := unix.Openat(int(brands.Fd()), ".registry-lock", flags, 0600)
	if errors.Is(err, unix.ENOENT) && !exclusive {
		return nil, ErrBrandNotFound
	}
	if err != nil {
		return nil, ErrRegistry
	}
	f := os.NewFile(uintptr(fd), "brand-registry-lock")
	var st unix.Stat_t
	if unix.Fstat(fd, &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFREG || st.Nlink != 1 || st.Uid != uint32(os.Geteuid()) || st.Mode&0077 != 0 {
		f.Close()
		return nil, ErrRegistry
	}
	op := unix.LOCK_SH
	if exclusive {
		op = unix.LOCK_EX
	}
	if unix.Flock(fd, op) != nil {
		f.Close()
		return nil, ErrRegistry
	}
	return f, nil
}
func unlockRegistry(f *os.File) { _ = unix.Flock(int(f.Fd()), unix.LOCK_UN); _ = f.Close() }

// inspectRegistry runs under the exclusive lock and removes bounded abandoned
// stages before enforcing the same global capacity that ListBrands supports.
func inspectRegistry(brands *os.File, recoverStages bool) (int, map[string]bool, error) {
	ids, err := registryEntries(brands)
	if err != nil {
		return 0, nil, err
	}
	known := make(map[string]bool)
	total := 0
	for _, id := range ids {
		if id == ".registry-lock" {
			continue
		}
		if !idPattern.MatchString(id) {
			return 0, nil, ErrRegistry
		}
		dir, err := registryDir(int(brands.Fd()), id, false)
		if err != nil {
			return 0, nil, ErrRegistry
		}
		entries, err := registryEntries(dir)
		if err != nil {
			dir.Close()
			return 0, nil, err
		}
		versions := 0
		for _, entry := range entries {
			if strings.HasPrefix(entry, ".stage-") {
				if !recoverStages || cleanupRegistryStage(int(dir.Fd()), entry) != nil {
					dir.Close()
					return 0, nil, ErrRegistry
				}
				continue
			}
			if !versionPattern.MatchString(entry) {
				dir.Close()
				return 0, nil, ErrRegistry
			}
			total++
			versions++
			if total > maxRegistryEntries {
				dir.Close()
				return 0, nil, ErrRegistry
			}
		}
		dir.Close()
		if versions == 0 {
			if unix.Unlinkat(int(brands.Fd()), id, unix.AT_REMOVEDIR) != nil || unix.Fsync(int(brands.Fd())) != nil {
				return 0, nil, ErrRegistry
			}
		} else {
			known[id] = true
		}
	}
	return total, known, nil
}
func cleanupRegistryStage(parent int, name string) error {
	if len(name) != len(".stage-")+32 || !strings.HasPrefix(name, ".stage-") {
		return ErrRegistry
	}
	if _, err := hex.DecodeString(strings.TrimPrefix(name, ".stage-")); err != nil {
		return ErrRegistry
	}
	dir, err := registryDir(parent, name, false)
	if errors.Is(err, ErrBrandNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	defer dir.Close()
	count := 0
	if err = removeStageContents(dir, 0, &count); err != nil {
		return err
	}
	if err = unix.Unlinkat(parent, name, unix.AT_REMOVEDIR); err != nil {
		return ErrRegistry
	}
	if unix.Fsync(parent) != nil {
		return ErrRegistry
	}
	return nil
}
func removeStageContents(dir *os.File, depth int, count *int) error {
	if depth > MaxDepth+1 {
		return ErrRegistry
	}
	entries, err := dir.ReadDir(MaxFiles + 3)
	if err != nil && err != io.EOF {
		return ErrRegistry
	}
	*count += len(entries)
	if *count > MaxFiles*(MaxDepth+1)+2 {
		return ErrRegistry
	}
	for _, entry := range entries {
		name := entry.Name()
		var st unix.Stat_t
		if unix.Fstatat(int(dir.Fd()), name, &st, unix.AT_SYMLINK_NOFOLLOW) != nil || st.Uid != uint32(os.Geteuid()) {
			return ErrRegistry
		}
		switch st.Mode & unix.S_IFMT {
		case unix.S_IFDIR:
			child, err := registryDir(int(dir.Fd()), name, false)
			if err != nil {
				return err
			}
			err = removeStageContents(child, depth+1, count)
			child.Close()
			if err != nil {
				return err
			}
			if unix.Unlinkat(int(dir.Fd()), name, unix.AT_REMOVEDIR) != nil {
				return ErrRegistry
			}
		case unix.S_IFREG:
			if st.Nlink != 1 || st.Mode&0077 != 0 || unix.Unlinkat(int(dir.Fd()), name, 0) != nil {
				return ErrRegistry
			}
		default:
			return ErrRegistry
		}
	}
	if unix.Fsync(int(dir.Fd())) != nil {
		return ErrRegistry
	}
	return nil
}
