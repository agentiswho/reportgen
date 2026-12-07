package workspace

type CatalogCollectionInfo struct {
	SnapshotID  string `json:"snapshot_id"`
	Reused      bool   `json:"reused"`
	Count       int    `json:"count"`
	Status      string `json:"status"`
	Consistency string `json:"consistency"`
}
