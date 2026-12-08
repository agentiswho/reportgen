package branding

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"testing"
)

type zipItem struct {
	name string
	data []byte
	mode os.FileMode
}

func syntheticZIP(t *testing.T, items []zipItem) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for _, item := range items {
		h := &zip.FileHeader{Name: item.name, Method: zip.Deflate}
		if item.mode != 0 {
			h.SetMode(item.mode)
		}
		out, err := w.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = out.Write(item.data); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}
func zipFixture() []zipItem {
	return []zipItem{{name: "brand.yaml", data: []byte(sample)}, {name: "assets/logo.svg", data: fixture()["assets/logo.svg"]}}
}
func TestReadZIP(t *testing.T) {
	data := syntheticZIP(t, zipFixture())
	p, err := ReadZIP(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	if p.Metadata.ID != "client-brand" || len(p.Files) != 2 || !bytes.Equal(p.Files["brand.yaml"], []byte(sample)) {
		t.Fatal("incorrect package")
	}
}
func TestReadZIPRejectsUnsafeEntries(t *testing.T) {
	cases := []struct {
		name  string
		extra zipItem
		want  error
	}{
		{"traversal", zipItem{name: "../outside", data: []byte("x")}, ErrInvalidPackage},
		{"absolute", zipItem{name: "/absolute", data: []byte("x")}, ErrInvalidPackage},
		{"backslash", zipItem{name: `assets\escape.svg`, data: []byte("x")}, ErrInvalidPackage},
		{"duplicate", zipItem{name: "brand.yaml", data: []byte("other")}, ErrInvalidPackage},
		{"file directory collision", zipItem{name: "assets", data: []byte("x")}, ErrInvalidPackage},
		{"symlink", zipItem{name: "assets/link.svg", data: []byte("logo.svg"), mode: os.ModeSymlink | 0777}, ErrInvalidPackage},
		{"oversize", zipItem{name: "assets/huge.svg", data: bytes.Repeat([]byte("x"), MaxFileBytes+1)}, ErrLimit},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			data := syntheticZIP(t, append(zipFixture(), tc.extra))
			_, err := ReadZIP(bytes.NewReader(data), int64(len(data)))
			if !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
		})
	}
}
func TestReadZIPLimitsAndTruncation(t *testing.T) {
	data := syntheticZIP(t, zipFixture())
	for _, size := range []int64{0, int64(len(data) - 1), MaxZIPBytes + 1} {
		_, err := ReadZIP(bytes.NewReader(data), size)
		if err == nil {
			t.Fatalf("accepted size %d", size)
		}
	}
	items := make([]zipItem, MaxFiles+1)
	for i := range items {
		items[i] = zipItem{name: "a", data: []byte("x")}
	}
	data = syntheticZIP(t, items)
	if _, err := ReadZIP(bytes.NewReader(data), int64(len(data))); !errors.Is(err, ErrLimit) {
		t.Fatalf("got %v", err)
	}
}

func TestReadZIPBindsEOCDWhenCommentContainsFakeRecord(t *testing.T) {
	data := syntheticZIP(t, zipFixture())
	end := len(data) - 22
	// The fake record claims an empty comment followed by extra bytes. The real
	// record's comment includes it. archive/zip otherwise picks the fake record.
	fake := make([]byte, 22)
	copy(fake, []byte{'P', 'K', 5, 6})
	comment := append(fake, []byte("trailing bytes")...)
	binary.LittleEndian.PutUint16(data[end+20:end+22], uint16(len(comment)))
	data = append(data, comment...)
	p, err := ReadZIP(bytes.NewReader(data), int64(len(data)))
	if err != nil || p.Metadata.ID != "client-brand" {
		t.Fatalf("got %v", err)
	}
}

func TestReadZIPRejectsCentralDirectoryCountMismatch(t *testing.T) {
	data := syntheticZIP(t, zipFixture())
	end := len(data) - 22
	// Both headers remain present even though the directory declares only one.
	binary.LittleEndian.PutUint16(data[end+8:end+10], 1)
	binary.LittleEndian.PutUint16(data[end+10:end+12], 1)
	if _, err := ReadZIP(bytes.NewReader(data), int64(len(data))); !errors.Is(err, ErrInvalidPackage) {
		t.Fatalf("got %v", err)
	}
}

func TestReadZIPLimitsActualHeadersBeforeParser(t *testing.T) {
	items := make([]zipItem, MaxFiles+1)
	for i := range items {
		items[i] = zipItem{name: fmt.Sprintf("file-%03d", i), data: []byte("x")}
	}
	data := syntheticZIP(t, items)
	end := len(data) - 22
	binary.LittleEndian.PutUint16(data[end+8:end+10], 1)
	binary.LittleEndian.PutUint16(data[end+10:end+12], 1)
	if _, err := ReadZIP(bytes.NewReader(data), int64(len(data))); !errors.Is(err, ErrLimit) {
		t.Fatalf("got %v", err)
	}
}
func TestReadZIPRejectsCentralRecordOutsideDirectory(t *testing.T) {
	data := syntheticZIP(t, zipFixture())
	end := len(data) - 22
	offset := int(binary.LittleEndian.Uint32(data[end+16 : end+20]))
	binary.LittleEndian.PutUint16(data[offset+30:offset+32], 0xffff)
	if _, err := ReadZIP(bytes.NewReader(data), int64(len(data))); !errors.Is(err, ErrInvalidPackage) {
		t.Fatalf("got %v", err)
	}
}
