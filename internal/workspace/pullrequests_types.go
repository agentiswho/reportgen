package workspace

import (
	"github.com/agentiswho/reportgen/internal/issues"
	"github.com/agentiswho/reportgen/internal/pullrequests"
)

type PullRequestCollectionInfo struct {
	SnapshotID string `json:"snapshot_id"`
	Reused     bool   `json:"reused"`
	Status     string `json:"status"`
}
type PullRequestDataset struct {
	SchemaVersion int                        `json:"schema_version"`
	Dataset       string                     `json:"dataset"`
	Source        IssueSource                `json:"source"`
	WorkspaceID   string                     `json:"workspace_id"`
	SnapshotID    string                     `json:"snapshot_id"`
	Repository    issues.Repository          `json:"repository"`
	ObservedAt    string                     `json:"observed_at"`
	Status        string                     `json:"status"`
	Items         []pullrequests.PullRequest `json:"items"`
	Returned      int                        `json:"returned"`
	HasMore       bool                       `json:"has_more"`
}
