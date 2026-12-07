//go:build !linux

package workspace

import (
	"context"
	"github.com/agentiswho/reportgen/internal/repositories"
	"time"
)

func RepositoryCollectionSettings(context.Context, Options, bool) (RepositorySettings, error) {
	return RepositorySettings{}, failure("WORKSPACE_PLATFORM_UNSUPPORTED")
}
func SaveRepositories(context.Context, Options, repositories.Snapshot, time.Time) (RepositoryCollectionInfo, error) {
	return RepositoryCollectionInfo{}, failure("WORKSPACE_PLATFORM_UNSUPPORTED")
}
func ListRepositories(context.Context, Options, int) (RepositoryDataset, error) {
	return RepositoryDataset{}, failure("WORKSPACE_PLATFORM_UNSUPPORTED")
}

func QueryRepositories(context.Context, Options, string, int) (RepositoryDataset, error) {
	return RepositoryDataset{}, failure("WORKSPACE_PLATFORM_UNSUPPORTED")
}

func WithRepositoryPreviewScope(context.Context, Options, string, func() error) error {
	return failure("WORKSPACE_PLATFORM_UNSUPPORTED")
}
