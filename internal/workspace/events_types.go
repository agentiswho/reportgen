package workspace

import "github.com/agentiswho/reportgen/internal/events"

// TimelineCollectionInfo identifies one retained observation. Coverage is
// explicit because the collector requests only selected timeline event types.
type TimelineCollectionInfo struct {
	RunID    string `json:"run_id"`
	Count    int    `json:"count"`
	Coverage string `json:"coverage"`
}

// TimelineSettings is the selected retained Issue and its verified workspace.
type TimelineSettings struct {
	WorkspaceID string
	Scope       events.Scope
}
