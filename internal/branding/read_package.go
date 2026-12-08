package branding

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"io"
	"io/fs"
	"path"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Package is a validated snapshot. Callers must protect Files from mutation
// before storing or using them; Metadata describes precisely these bytes.
type Package struct {
	Files    map[string][]byte
	Metadata Metadata
}

const (
	// MaxZIPBytes bounds the entire compressed archive, including its metadata.
	MaxZIPBytes     = MaxPackageBytes + 1<<20
	maxZIPDirectory = 128 << 10
)

// ReadZIP validates an archive supplied by the caller without extracting it.
// The archive is copied to a bounded in-memory snapshot before validation. ZIP64 and
// multi-disk archives are intentionally unsupported. The returned snapshot
// contains only regular files; directory entries are never extracted.
func ReadZIP(src io.ReaderAt, size int64) (Package, error) {
	if src == nil || size < 22 {
		return Package{}, ErrInvalidPackage
	}
	if size > MaxZIPBytes {
		return Package{}, ErrLimit
	}
	// Parsing and validation operate on exactly the same bounded snapshot.
	archive := make([]byte, int(size))
	if n, err := src.ReadAt(archive, 0); n != len(archive) || (err != nil && err != io.EOF) {
		return Package{}, ErrInvalidPackage
	}
	// Check the directory bounds before archive/zip allocates per-entry objects.
	tailSize := size
	if tailSize > 65557 {
		tailSize = 65557
	}
	tail := archive[int(size-tailSize):]
	end := -1
	for i := len(tail) - 22; i >= 0; i-- {
		if bytes.Equal(tail[i:i+4], []byte{'P', 'K', 5, 6}) && i+22+int(binary.LittleEndian.Uint16(tail[i+20:i+22])) == len(tail) {
			end = i
			break
		}
	}
	if end < 0 {
		return Package{}, ErrInvalidPackage
	}
	e := tail[end:]
	disk := binary.LittleEndian.Uint16(e[4:6])
	cdDisk := binary.LittleEndian.Uint16(e[6:8])
	diskEntries := binary.LittleEndian.Uint16(e[8:10])
	entries := binary.LittleEndian.Uint16(e[10:12])
	cdSize := binary.LittleEndian.Uint32(e[12:16])
	cdOffset := binary.LittleEndian.Uint32(e[16:20])
	if disk != 0 || cdDisk != 0 || diskEntries != entries || entries == 0xffff || cdSize == 0xffffffff || cdOffset == 0xffffffff {
		return Package{}, ErrInvalidPackage
	}
	if int(entries) > MaxFiles || cdSize > maxZIPDirectory {
		return Package{}, ErrLimit
	}
	endOffset := uint64(size-tailSize) + uint64(end)
	if uint64(cdOffset)+uint64(cdSize) != endOffset {
		return Package{}, ErrInvalidPackage
	}
	// Count and bound the actual central headers, independently of the claimed
	// count, before handing anything to archive/zip. Each record has a 46-byte
	// fixed header followed by its name, extra fields, and comment.
	central := archive[int(cdOffset):int(endOffset)]
	count := 0
	for len(central) > 0 {
		if len(central) < 46 || !bytes.Equal(central[:4], []byte{'P', 'K', 1, 2}) {
			return Package{}, ErrInvalidPackage
		}
		recordSize := 46 + int(binary.LittleEndian.Uint16(central[28:30])) + int(binary.LittleEndian.Uint16(central[30:32])) + int(binary.LittleEndian.Uint16(central[32:34]))
		if recordSize > len(central) {
			return Package{}, ErrInvalidPackage
		}
		central = central[recordSize:]
		count++
		if count > MaxFiles {
			return Package{}, ErrLimit
		}
	}
	if count != int(entries) {
		return Package{}, ErrInvalidPackage
	}
	// Strip the archive comment from the parser's snapshot and set its length
	// to zero. This makes our selected EOCD unambiguously the final record that
	// archive/zip finds, regardless of fake signatures inside the real comment.
	binary.LittleEndian.PutUint16(archive[int(endOffset)+20:int(endOffset)+22], 0)
	archive = archive[:int(endOffset)+22]
	z, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		return Package{}, ErrInvalidPackage
	}
	if len(z.File) > MaxFiles || len(z.File) != int(entries) {
		return Package{}, ErrLimit
	}
	files := make(map[string][]byte)
	kinds := make(map[string]bool)
	explicit := make(map[string]bool)
	total := 0
	for _, entry := range z.File {
		raw := entry.Name
		isDir := strings.HasSuffix(raw, "/")
		name := strings.TrimSuffix(raw, "/")
		if !validPackagePath(name) || explicit[name] {
			return Package{}, ErrInvalidPackage
		}
		explicit[name] = true
		mode := entry.Mode()
		if isDir {
			if !mode.IsDir() || entry.UncompressedSize64 != 0 {
				return Package{}, ErrInvalidPackage
			}
		} else if !mode.IsRegular() {
			return Package{}, ErrInvalidPackage
		}
		if existing, isPresent := kinds[name]; isPresent && existing != isDir {
			return Package{}, ErrInvalidPackage
		}
		kinds[name] = isDir
		for parent := path.Dir(name); parent != "."; parent = path.Dir(parent) {
			if isDirectory, exists := kinds[parent]; exists && !isDirectory {
				return Package{}, ErrInvalidPackage
			}
			kinds[parent] = true
		}
		if isDir {
			continue
		}
		if entry.UncompressedSize64 > MaxFileBytes || entry.UncompressedSize64 > uint64(MaxPackageBytes-total) {
			return Package{}, ErrLimit
		}
		r, err := entry.Open()
		if err != nil {
			return Package{}, ErrInvalidPackage
		}
		b, readErr := io.ReadAll(io.LimitReader(r, MaxFileBytes+1))
		closeErr := r.Close()
		if readErr != nil || closeErr != nil {
			return Package{}, ErrInvalidPackage
		}
		if len(b) > MaxFileBytes || len(b) > MaxPackageBytes-total {
			return Package{}, ErrLimit
		}
		if uint64(len(b)) != entry.UncompressedSize64 {
			return Package{}, ErrInvalidPackage
		}
		total += len(b)
		files[name] = b
	}
	return validatedPackage(files)
}
func validPackagePath(name string) bool {
	return len(name) <= 240 && utf8.ValidString(name) && fs.ValidPath(name) && name != "." && !strings.ContainsRune(name, '\\') && strings.IndexFunc(name, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) < 0 && len(strings.Split(name, "/")) <= MaxDepth
}
func validatedPackage(files map[string][]byte) (Package, error) {
	m, err := Validate(files)
	if err != nil {
		return Package{}, err
	}
	return Package{Files: files, Metadata: m}, nil
}
