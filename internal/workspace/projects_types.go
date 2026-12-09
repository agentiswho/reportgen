package workspace

import "github.com/agentiswho/reportgen/internal/projects"

// ProjectSettings selects one configured source scope for schema collection.
type ProjectSettings struct {
	WorkspaceID string
	Scope       projects.Scope
	selectors   string
}

// ProjectCollectionInfo reports completeness without presenting a partial schema as complete.
type ProjectCollectionInfo struct {
	SnapshotID             string `json:"snapshot_id"`
	Reused                 bool   `json:"reused"`
	Status                 string `json:"status"`
	ObservationConsistency string `json:"observation_consistency"`
}
