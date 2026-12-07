package workspace

// TimelineCollectionInfo identifies one retained observation. Coverage is
// explicit because the collector requests only selected timeline event types.
type TimelineCollectionInfo struct {
	RunID    string `json:"run_id"`
	Count    int    `json:"count"`
	Coverage string `json:"coverage"`
}
