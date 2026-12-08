//go:build !linux

package branding

import "os"

// ReadDirectory fails closed where the no-symlink descriptor walk is unavailable.
func ReadDirectory(root *os.Root, name string) (Package, error) { return Package{}, ErrInvalidPackage }
