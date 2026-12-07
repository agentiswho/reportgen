//go:build !linux

package workspace

import "context"

func Backup(context.Context, Options) (string, error) {
	return "", failure("WORKSPACE_PLATFORM_UNSUPPORTED")
}
