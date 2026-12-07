package workspace

import (
	"bytes"
	_ "embed"
	"github.com/agentiswho/reportgen/internal/issues"
)

// PolicyIssueDataset omits fields that the configured local query policy denies.
type PolicyIssueDataset struct {
	SchemaVersion    int              `json:"schema_version"`
	Dataset          string           `json:"dataset"`
	WorkspaceID      string           `json:"workspace_id"`
	SnapshotID       string           `json:"snapshot_id"`
	ObservedAt       string           `json:"observed_at"`
	LastObservedAt   string           `json:"last_observed_at"`
	SourceProvider   string           `json:"source_provider"`
	SourceHostStatus string           `json:"source_host_status"`
	Repository       PolicyRepository `json:"repository"`
	Status           string           `json:"status"`
	Items            []PolicyIssue    `json:"items"`
	Returned         int              `json:"returned"`
	HasMore          bool             `json:"has_more"`
}
type PolicyRepository struct {
	ID               *string `json:"id,omitempty"`
	Name             *string `json:"name,omitempty"`
	Owner            *string `json:"owner,omitempty"`
	VisibilityStatus string  `json:"visibility_status"`
}
type PolicyIssue struct {
	ID        *string            `json:"id,omitempty"`
	Number    *int               `json:"number,omitempty"`
	State     *string            `json:"state,omitempty"`
	CreatedAt *string            `json:"created_at,omitempty"`
	UpdatedAt *string            `json:"updated_at,omitempty"`
	Title     *string            `json:"title,omitempty"`
	Labels    *[]issues.Label    `json:"labels,omitempty"`
	Assignees *[]issues.Assignee `json:"assignees,omitempty"`
	Body      *string            `json:"body,omitempty"`
}

//go:embed policy_issues.schema.json
var policyIssuesSchema []byte

func PolicyIssuesSchema() []byte { return bytes.Clone(policyIssuesSchema) }

type PolicyRepositoryDataset struct {
	SchemaVersion    int                    `json:"schema_version"`
	Dataset          string                 `json:"dataset"`
	WorkspaceID      string                 `json:"workspace_id"`
	RunID            *string                `json:"run_id,omitempty"`
	RunIDStatus      string                 `json:"run_id_status"`
	ObservedAt       *string                `json:"observed_at,omitempty"`
	ObservedAtStatus string                 `json:"observed_at_status"`
	SourceProvider   string                 `json:"source_provider"`
	SourceHostStatus string                 `json:"source_host_status"`
	Status           string                 `json:"status"`
	Items            []PolicyRepositoryItem `json:"items"`
	Returned         int                    `json:"returned"`
	HasMore          bool                   `json:"has_more"`
}
type PolicyRepositoryItem struct {
	ID         *string `json:"id,omitempty"`
	Name       *string `json:"name,omitempty"`
	Owner      *string `json:"owner,omitempty"`
	URL        *string `json:"url,omitempty"`
	Visibility *string `json:"visibility,omitempty"`
	Archived   *bool   `json:"archived,omitempty"`
}

//go:embed policy_repositories.schema.json
var policyRepositoriesSchema []byte

func PolicyRepositoriesSchema() []byte { return bytes.Clone(policyRepositoriesSchema) }
