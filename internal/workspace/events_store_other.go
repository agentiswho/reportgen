//go:build !linux

package workspace

import (
	"context"
	"time"

	"github.com/agentiswho/reportgen/internal/events"
)

func SaveTimeline(context.Context, Options, events.Scope, events.Snapshot, time.Time) (TimelineCollectionInfo, error) {
	return TimelineCollectionInfo{}, failure("WORKSPACE_PLATFORM_UNSUPPORTED")
}

func TimelineCollectionSettings(context.Context, Options, string, int) (TimelineSettings, error) {
	return TimelineSettings{}, failure("WORKSPACE_PLATFORM_UNSUPPORTED")
}
