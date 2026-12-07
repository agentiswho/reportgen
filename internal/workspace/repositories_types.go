package workspace

import "github.com/agentiswho/reportgen/internal/repositories"

type RepositorySettings struct {
	WorkspaceID, Host, Owner, OwnerType, OwnerID string
	Include, Exclude                             []string
}
type RepositoryCollectionInfo struct {
	RunID  string `json:"run_id,omitempty"`
	Count  *int   `json:"count,omitempty"`
	Status string `json:"status,omitempty"`
}
type RepositoryDataset struct {
	SchemaVersion int                       `json:"schema_version"`
	Dataset       string                    `json:"dataset"`
	Owner         string                    `json:"owner"`
	OwnerType     string                    `json:"owner_type"`
	OwnerID       string                    `json:"owner_id"`
	Source        IssueSource               `json:"source"`
	WorkspaceID   string                    `json:"workspace_id"`
	RunID         string                    `json:"run_id"`
	ObservedAt    string                    `json:"observed_at"`
	Status        string                    `json:"status"`
	Repositories  []repositories.Repository `json:"repositories"`
	HasMore       bool                      `json:"has_more"`
}
