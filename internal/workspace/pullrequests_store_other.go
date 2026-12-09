//go:build !linux

package workspace

import (
	"context"
	"github.com/agentiswho/reportgen/internal/pullrequests"
	"time"
)

func SavePullRequests(context.Context, Options, pullrequests.Snapshot, time.Time) (PullRequestCollectionInfo, error) {
	return PullRequestCollectionInfo{}, failure("WORKSPACE_PLATFORM_UNSUPPORTED")
}
func QueryPullRequests(context.Context, Options, string, string, int) (PullRequestDataset, error) {
	return PullRequestDataset{}, failure("WORKSPACE_PLATFORM_UNSUPPORTED")
}
