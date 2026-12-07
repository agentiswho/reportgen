//go:build !linux

package workspace

import (
	"context"
	"time"

	"github.com/agentiswho/reportgen/internal/projects"
)

func SaveProjectSchema(context.Context, Options, projects.Scope, projects.Snapshot, time.Time) (CollectionInfo, error) {
	return CollectionInfo{}, failure("WORKSPACE_PLATFORM_UNSUPPORTED")
}
