//go:build !linux && !darwin && !freebsd && !netbsd && !openbsd && !dragonfly && !windows

package workspace

import "os"

func lockFile(*os.File) error { return failure("WORKSPACE_LOCK_UNSUPPORTED") }
func unlockFile(*os.File)     {}
