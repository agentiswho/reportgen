package workspace

import "github.com/agentiswho/reportgen/internal/issues"

type CollectionInfo struct {
	SnapshotID string `json:"snapshot_id,omitempty"`
	Reused     *bool  `json:"reused,omitempty"`
	Status     string `json:"status,omitempty"`
}
type IssueSource struct {
	Provider string `json:"provider"`
	Host     string `json:"host"`
}
type IssueDataset struct {
	SchemaVersion  int               `json:"schema_version"`
	Source         IssueSource       `json:"source"`
	Dataset        string            `json:"dataset"`
	WorkspaceID    string            `json:"workspace_id"`
	SnapshotID     string            `json:"snapshot_id"`
	Repository     issues.Repository `json:"repository"`
	TypeCapability string            `json:"issue_type_capability"`
	ObservedAt     string            `json:"observed_at"`
	Status         string            `json:"status"`
	Items          []issues.Issue    `json:"items"`
	Returned       int               `json:"returned"`
	HasMore        bool              `json:"has_more"`
}
type IssueSettings struct {
	WorkspaceID   string
	Host          string
	Owner         string
	OwnerType     string
	Include       []string
	Exclude       []string
	IncludeBodies bool
	TypeFallback  map[string]string
}
