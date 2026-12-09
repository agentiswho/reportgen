//go:build !linux

package workspace

import (
	"context"
	"time"

	"github.com/agentiswho/reportgen/internal/projects"
)

func SaveProjectSchema(context.Context, Options, projects.Scope, projects.Snapshot, time.Time) (ProjectCollectionInfo, error) {
	return ProjectCollectionInfo{}, failure("WORKSPACE_PLATFORM_UNSUPPORTED")
}

func SaveProjectSchemaWithMappings(context.Context, Options, ProjectSettings, projects.Snapshot, time.Time) (ProjectCollectionInfo, error) {
	return ProjectCollectionInfo{}, failure("WORKSPACE_PLATFORM_UNSUPPORTED")
}

func ProjectCollectionSettings(context.Context, Options, string, string, int) (ProjectSettings, error) {
	return ProjectSettings{}, failure("WORKSPACE_PLATFORM_UNSUPPORTED")
}
