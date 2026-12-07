//go:build !linux

package workspace

import "context"

func Upgrade(context.Context, Options) (Info, error) {
	return Info{}, failure("WORKSPACE_PLATFORM_UNSUPPORTED")
}
