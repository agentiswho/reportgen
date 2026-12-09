//go:build !linux

package branding

import (
	"errors"
	"os"
)

var (
	ErrBrandConflict     = errors.New("brand version already exists")
	ErrBrandNotFound     = errors.New("brand version not found")
	ErrRegistry          = errors.New("brand registry error")
	ErrRegistryUncertain = errors.New("brand publication durability uncertain")
)

func ImportBrand(root *os.Root, files map[string][]byte) (Metadata, error) {
	return Metadata{}, ErrRegistry
}
func ShowBrand(root *os.Root, id, version string) (Package, error) { return Package{}, ErrRegistry }
func ListBrands(root *os.Root) ([]Metadata, error)                 { return nil, ErrRegistry }
