//go:build !linux

package workspace

import "os"

func journalWriterBusy(*os.Root) (bool, error) {
	return false, failure("WORKSPACE_PLATFORM_UNSUPPORTED")
}

func openRoot(string, bool) (*os.Root, string, error) {
	return nil, "", failure("WORKSPACE_PLATFORM_UNSUPPORTED")
}
func openFileAt(*os.Root, string, int, uint32, bool) (*os.File, error) {
	return nil, failure("WORKSPACE_PLATFORM_UNSUPPORTED")
}
func childRoot(*os.Root, string) (*os.Root, error) {
	return nil, failure("WORKSPACE_PLATFORM_UNSUPPORTED")
}
func acquireInitLock(*os.Root) (*os.File, error) {
	return nil, failure("WORKSPACE_PLATFORM_UNSUPPORTED")
}
func randomID() (string, error)               { return "", failure("WORKSPACE_PLATFORM_UNSUPPORTED") }
func syncDir(*os.Root) error                  { return failure("WORKSPACE_PLATFORM_UNSUPPORTED") }
func installNoReplace(*os.Root, string) error { return failure("WORKSPACE_PLATFORM_UNSUPPORTED") }
func linkConfig(*os.Root, *os.File) error     { return failure("WORKSPACE_PLATFORM_UNSUPPORTED") }
func linkAnonymous(*os.Root, *os.File, string) error {
	return failure("WORKSPACE_PLATFORM_UNSUPPORTED")
}
func newConfigTemp(*os.Root) (*os.File, error) { return nil, failure("WORKSPACE_PLATFORM_UNSUPPORTED") }
