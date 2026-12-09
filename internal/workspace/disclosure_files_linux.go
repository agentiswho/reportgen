//go:build linux

package workspace

import (
	"io"
	"os"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/agentiswho/reportgen/internal/disclosure"
	"golang.org/x/sys/unix"
)

const localAssetLimit = 8 << 20

// localFileName permits one plain file name within a service-owned root. A
// caller needing subdirectories must first open an independently trusted root.
func localFileName(name string) bool {
	if name == "" || name == "." || name == ".." || len(name) > 255 || !utf8.ValidString(name) || strings.ContainsAny(name, "/\\:") {
		return false
	}
	for _, r := range name {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

// readLocalAsset and createLocalOutput are internal building blocks, not a
// caller-authentication or content-disclosure boundary. The service must bind
// root to the authenticated workspace and an approved dedicated directory,
// filter content, and keep that binding valid throughout the operation.
func readLocalAsset(policy disclosure.Policy, root *os.Root, name string) ([]byte, error) {
	if err := policy.AuthorizeLocalAsset(); err != nil {
		return nil, failure("POLICY_DENIED")
	}
	if root == nil || !localFileName(name) {
		return nil, failure("PATH_NOT_ALLOWED")
	}
	f, err := openFileAt(root, name, unix.O_RDONLY, 0, true)
	if err != nil {
		return nil, failure("PATH_NOT_ALLOWED")
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.Size() < 0 || info.Size() > localAssetLimit {
		return nil, failure("ASSET_INVALID")
	}
	data, err := io.ReadAll(io.LimitReader(f, localAssetLimit+1))
	if err != nil || len(data) > localAssetLimit {
		return nil, failure("ASSET_INVALID")
	}
	return data, nil
}

// createLocalOutput never overwrites an existing entry and does not create
// directories. The owner of the returned file controls its later contents.
func createLocalOutput(policy disclosure.Policy, root *os.Root, name string) (*os.File, error) {
	if err := policy.AuthorizeLocalOutput(); err != nil {
		return nil, failure("POLICY_DENIED")
	}
	if root == nil || !localFileName(name) {
		return nil, failure("PATH_NOT_ALLOWED")
	}
	f, err := openFileAt(root, name, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL, 0o600, true)
	if err != nil {
		return nil, failure("PATH_NOT_ALLOWED")
	}
	return f, nil
}
