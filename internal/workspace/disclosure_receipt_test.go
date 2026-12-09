package workspace

import (
	"encoding/json"
	"testing"
)

func TestCollectionReceiptPreservesLegacyZeroValues(t *testing.T) {
	reused := false
	count := 0
	for _, tc := range []struct {
		value    any
		key      string
		expected any
	}{{CollectionInfo{SnapshotID: "snapshot", Reused: &reused}, "reused", false}, {RepositoryCollectionInfo{RunID: "run", Count: &count}, "count", float64(0)}} {
		raw, err := json.Marshal(tc.value)
		if err != nil {
			t.Fatal(err)
		}
		var decoded map[string]any
		if json.Unmarshal(raw, &decoded) != nil || decoded[tc.key] != tc.expected {
			t.Fatal("legacy zero value disappeared")
		}
	}
	for _, value := range []any{CollectionInfo{Status: "complete"}, RepositoryCollectionInfo{Status: "complete"}} {
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		var decoded map[string]any
		if json.Unmarshal(raw, &decoded) != nil || len(decoded) != 1 || decoded["status"] != "complete" {
			t.Fatal("minimal receipt leaked metadata")
		}
	}
}
