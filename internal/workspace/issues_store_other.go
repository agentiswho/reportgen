//go:build !linux

package workspace

import (
	"context"
	"github.com/agentiswho/reportgen/internal/issues"
	"time"
)

func SaveIssues(context.Context, Options, issues.Snapshot, time.Time) (CollectionInfo, error) {
	return CollectionInfo{}, failure("WORKSPACE_PLATFORM_UNSUPPORTED")
}
func QueryIssues(context.Context, Options, string, string, int) (IssueDataset, error) {
	return IssueDataset{}, failure("WORKSPACE_PLATFORM_UNSUPPORTED")
}
func IssueCollectionSettings(context.Context, Options, string) (IssueSettings, error) {
	return IssueSettings{}, failure("WORKSPACE_PLATFORM_UNSUPPORTED")
}
