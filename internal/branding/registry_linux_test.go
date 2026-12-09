//go:build linux

package branding

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func registryFixture(t *testing.T) (string, *os.Root) {
	t.Helper()
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Close() })
	return dir, root
}
func TestRegistryImportShowList(t *testing.T) {
	_, root := registryFixture(t)
	list, err := ListBrands(root)
	if err != nil || len(list) != 0 {
		t.Fatalf("empty: %v", err)
	}
	files := fixture()
	meta, err := ImportBrand(root, files)
	if err != nil {
		t.Fatal(err)
	}
	if meta.ID != "client-brand" {
		t.Fatal("incorrect ID")
	}
	pkg, err := ShowBrand(root, meta.ID, meta.Version)
	if err != nil || string(pkg.Files["brand.yaml"]) != sample {
		t.Fatalf("show: %v", err)
	}
	files["brand.yaml"] = []byte("changed")
	pkg, err = ShowBrand(root, meta.ID, meta.Version)
	if err != nil || string(pkg.Files["brand.yaml"]) != sample {
		t.Fatalf("snapshot changed: %v", err)
	}
	list, err = ListBrands(root)
	if err != nil || len(list) != 1 || list[0].Version != "1.0.0" {
		t.Fatalf("list: %v", err)
	}
}
func TestRegistryConflictDoesNotReplace(t *testing.T) {
	_, root := registryFixture(t)
	if _, err := ImportBrand(root, fixture()); err != nil {
		t.Fatal(err)
	}
	changed := fixture()
	changed["brand.yaml"] = []byte(strings.Replace(sample, "Example Client", "Different Name", 1))
	if _, err := ImportBrand(root, changed); !errors.Is(err, ErrBrandConflict) {
		t.Fatalf("got %v", err)
	}
	pkg, err := ShowBrand(root, "client-brand", "1.0.0")
	if err != nil || pkg.Metadata.Name != "Example Client" {
		t.Fatalf("replaced: %v", err)
	}
}
func TestRegistryConcurrentImportNoOverwrite(t *testing.T) {
	dir, root := registryFixture(t)
	files := fixture()
	var wg sync.WaitGroup
	results := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); _, err := ImportBrand(root, files); results <- err }()
	}
	wg.Wait()
	close(results)
	success := 0
	for err := range results {
		if err == nil {
			success++
		} else if !errors.Is(err, ErrBrandConflict) {
			t.Fatalf("unexpected: %v", err)
		}
	}
	if success != 1 {
		t.Fatalf("successes %d", success)
	}
	if _, err := ShowBrand(root, "client-brand", "1.0.0"); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(filepath.Join(dir, "brands", "client-brand"))
	if err != nil || len(entries) != 1 {
		t.Fatalf("unexpected stages: %v", err)
	}
}
func TestRegistryRejectsInvalidAndTamperedPackage(t *testing.T) {
	dir, root := registryFixture(t)
	bad := fixture()
	bad["brand.yaml"] = []byte("bad")
	if _, err := ImportBrand(root, bad); err == nil {
		t.Fatal("invalid accepted")
	}
	if _, err := ImportBrand(root, fixture()); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "brands", "client-brand", "1.0.0", "package", "brand.yaml"), []byte("bad"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := ShowBrand(root, "client-brand", "1.0.0"); !errors.Is(err, ErrRegistry) {
		t.Fatalf("got %v", err)
	}
	if _, err := ListBrands(root); !errors.Is(err, ErrRegistry) {
		t.Fatalf("got %v", err)
	}
}
func TestRegistryRejectsSymlinkAndTraversal(t *testing.T) {
	dir, root := registryFixture(t)
	other := t.TempDir()
	if err := os.Symlink(other, filepath.Join(dir, "brands")); err != nil {
		t.Fatal(err)
	}
	if _, err := ImportBrand(root, fixture()); !errors.Is(err, ErrRegistry) {
		t.Fatalf("got %v", err)
	}
	if _, err := ShowBrand(root, "../outside", "1.0.0"); !errors.Is(err, ErrBrandNotFound) {
		t.Fatalf("got %v", err)
	}
	if entries, err := os.ReadDir(other); err != nil || len(entries) != 0 {
		t.Fatal("unexpected external write")
	}
}

func TestRegistryDetectsValidChangedContents(t *testing.T) {
	dir, root := registryFixture(t)
	if _, err := ImportBrand(root, fixture()); err != nil {
		t.Fatal(err)
	}
	changed := strings.Replace(sample, "Example Client", "Different Name", 1)
	if err := os.WriteFile(filepath.Join(dir, "brands", "client-brand", "1.0.0", "package", "brand.yaml"), []byte(changed), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := ShowBrand(root, "client-brand", "1.0.0"); !errors.Is(err, ErrRegistry) {
		t.Fatalf("tamper accepted: %v", err)
	}
}
func TestRegistryRecoversAbandonedStage(t *testing.T) {
	dir, root := registryFixture(t)
	if _, err := ImportBrand(root, fixture()); err != nil {
		t.Fatal(err)
	}
	stage := filepath.Join(dir, "brands", "client-brand", ".stage-0123456789abcdef0123456789abcdef")
	if err := os.MkdirAll(filepath.Join(stage, "package", "assets"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stage, "package", "assets", "incomplete.svg"), []byte("synthetic"), 0600); err != nil {
		t.Fatal(err)
	}
	f := fixture()
	f["brand.yaml"] = []byte(strings.Replace(sample, "version: 1.0.0", "version: 1.0.1", 1))
	if _, err := ImportBrand(root, f); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(stage); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("stage not removed: %v", err)
	}
	list, err := ListBrands(root)
	if err != nil || len(list) != 2 {
		t.Fatalf("list: %v", err)
	}
}
func TestRegistryRecoveryRejectsSymlink(t *testing.T) {
	dir, root := registryFixture(t)
	if _, err := ImportBrand(root, fixture()); err != nil {
		t.Fatal(err)
	}
	stage := filepath.Join(dir, "brands", "client-brand", ".stage-0123456789abcdef0123456789abcdef")
	if err := os.Mkdir(stage, 0700); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(stage, "link")); err != nil {
		t.Fatal(err)
	}
	f := fixture()
	f["brand.yaml"] = []byte(strings.Replace(sample, "version: 1.0.0", "version: 1.0.1", 1))
	if _, err := ImportBrand(root, f); !errors.Is(err, ErrRegistry) {
		t.Fatalf("got %v", err)
	}
	if entries, err := os.ReadDir(outside); err != nil || len(entries) != 0 {
		t.Fatal("outside was touched")
	}
}
func TestRegistryCapacityIsGlobal(t *testing.T) {
	dir, root := registryFixture(t)
	if _, err := ImportBrand(root, fixture()); err != nil {
		t.Fatal(err)
	}
	for i := 1; i < maxRegistryEntries; i++ {
		if err := os.Mkdir(filepath.Join(dir, "brands", "client-brand", fmt.Sprintf("1.0.%d", i)), 0700); err != nil {
			t.Fatal(err)
		}
	}
	f := fixture()
	f["brand.yaml"] = []byte(strings.Replace(sample, "version: 1.0.0", "version: 2.0.0", 1))
	if _, err := ImportBrand(root, f); !errors.Is(err, ErrLimit) {
		t.Fatalf("got %v", err)
	}
	if _, err := os.Lstat(filepath.Join(dir, "brands", "client-brand", "2.0.0")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("published beyond capacity")
	}
}

func TestRegistryConcurrentCapacity(t *testing.T) {
	dir, root := registryFixture(t)
	if _, err := ImportBrand(root, fixture()); err != nil {
		t.Fatal(err)
	}
	for i := 1; i < maxRegistryEntries-1; i++ {
		if err := os.Mkdir(filepath.Join(dir, "brands", "client-brand", fmt.Sprintf("1.0.%d", i)), 0700); err != nil {
			t.Fatal(err)
		}
	}
	results := make(chan error, 2)
	var wg sync.WaitGroup
	for _, version := range []string{"2.0.0", "3.0.0"} {
		f := fixture()
		f["brand.yaml"] = []byte(strings.Replace(sample, "version: 1.0.0", "version: "+version, 1))
		wg.Add(1)
		go func() { defer wg.Done(); _, err := ImportBrand(root, f); results <- err }()
	}
	wg.Wait()
	close(results)
	successes, limits := 0, 0
	for err := range results {
		if err == nil {
			successes++
		} else if errors.Is(err, ErrLimit) {
			limits++
		} else {
			t.Fatalf("unexpected %v", err)
		}
	}
	if successes != 1 || limits != 1 {
		t.Fatalf("success %d limit %d", successes, limits)
	}
}

func TestRegistryDigestDeterministicAndContentBound(t *testing.T) {
	_, root := registryFixture(t)
	meta, err := ImportBrand(root, fixture())
	if err != nil {
		t.Fatal(err)
	}
	p, err := ShowBrand(root, meta.ID, meta.Version)
	if err != nil {
		t.Fatal(err)
	}
	if BrandDigest(meta) != BrandDigest(p.Metadata) {
		t.Fatal("digest changed")
	}
	f := fixture()
	f["brand.yaml"] = []byte(strings.Replace(sample, "Example Client", "Different Name", 1))
	changed, err := Validate(f)
	if err != nil {
		t.Fatal(err)
	}
	if BrandDigest(meta) == BrandDigest(changed) {
		t.Fatal("digest did not bind content")
	}
}

func TestListBrandsHandlesEmptyUninitializedDirectoryWithoutWriting(t *testing.T) {
	dir, root := registryFixture(t)
	if err := os.Mkdir(filepath.Join(dir, "brands"), 0700); err != nil {
		t.Fatal(err)
	}
	list, err := ListBrands(root)
	if err != nil || len(list) != 0 {
		t.Fatalf("got %d entries and %v", len(list), err)
	}
	entries, err := os.ReadDir(filepath.Join(dir, "brands"))
	if err != nil || len(entries) != 0 {
		t.Fatal("listing changed empty registry")
	}
}
func TestInterruptedRegistryInitializationCanResume(t *testing.T) {
	dir, root := registryFixture(t)
	if err := os.Mkdir(filepath.Join(dir, "brands"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := ListBrands(root); err != nil {
		t.Fatalf("interrupted list: %v", err)
	}
	if _, err := ImportBrand(root, fixture()); err != nil {
		t.Fatalf("resume import: %v", err)
	}
	list, err := ListBrands(root)
	if err != nil || len(list) != 1 {
		t.Fatalf("resumed list: %v", err)
	}
}
func TestListBrandsRejectsUninitializedNonemptyDirectory(t *testing.T) {
	dir, root := registryFixture(t)
	if err := os.MkdirAll(filepath.Join(dir, "brands", "client-brand"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := ListBrands(root); !errors.Is(err, ErrRegistry) {
		t.Fatalf("got %v", err)
	}
}

func TestListConcurrentWithRegistryInitialization(t *testing.T) {
	for i := 0; i < 20; i++ {
		dir, root := registryFixture(t)
		if err := os.Mkdir(filepath.Join(dir, "brands"), 0700); err != nil {
			t.Fatal(err)
		}
		start := make(chan struct{})
		done := make(chan error, 2)
		go func() { <-start; _, err := ImportBrand(root, fixture()); done <- err }()
		go func() { <-start; _, err := ListBrands(root); done <- err }()
		close(start)
		for j := 0; j < 2; j++ {
			if err := <-done; err != nil {
				t.Fatalf("initialization race: %v", err)
			}
		}
		list, err := ListBrands(root)
		if err != nil || len(list) != 1 {
			t.Fatalf("after initialization: %v", err)
		}
	}
}
