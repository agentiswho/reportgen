//go:build !linux

package branding

// ReadPath fails closed when safe path inspection is unavailable.
func ReadPath(string) (Package, error) { return Package{}, ErrPathUnsupported }
