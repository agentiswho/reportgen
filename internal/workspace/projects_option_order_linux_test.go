//go:build linux

package workspace

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/agentiswho/reportgen/internal/projects"
)

func TestProjectOptionOrderPersistsAcrossReopen(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	if _, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "user", Projects: []int{7}}); err != nil {
		t.Fatal(err)
	}
	opts := Options{Path: dir, Principal: &Principal{Host: "github.com", ID: "100"}}
	scope, snapshot := projectFixture()
	snapshot.Fields[0].Options = append(snapshot.Fields[0].Options, projects.Option{ID: "optionB", Name: "Done", Color: "GREEN"})
	snapshot.Fields[0].OptionOrder = &projects.OptionOrder{Source: "graphql_response", IDs: []string{"optionB", "optionA"}}
	now := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	first, err := SaveProjectSchema(ctx, opts, scope, snapshot, now)
	if err != nil {
		t.Fatal(err)
	}
	duplicate, err := SaveProjectSchema(ctx, opts, scope, snapshot, now.Add(time.Minute))
	if err != nil || !duplicate.Reused || duplicate.SnapshotID != first.SnapshotID {
		t.Fatalf("identical snapshot not reused: %v", err)
	}
	snapshot.Fields[0].OptionOrder.IDs = []string{"optionA", "optionB"}
	changed, err := SaveProjectSchema(ctx, opts, scope, snapshot, now.Add(2*time.Minute))
	if err != nil || changed.Reused || changed.SnapshotID == first.SnapshotID {
		t.Fatalf("reorder was not a new snapshot: %v", err)
	}
	store, err := openIssueStore(ctx, opts, false)
	if err != nil {
		t.Fatal(err)
	}
	defer store.close()
	for _, tc := range []struct {
		id   string
		want []string
	}{
		{first.SnapshotID, []string{"optionB", "optionA"}},
		{changed.SnapshotID, []string{"optionA", "optionB"}},
	} {
		var raw []byte
		if err := store.db.db.QueryRowContext(ctx, "SELECT content_json FROM project_snapshots WHERE id=?", tc.id).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		var retained projects.Snapshot
		if err := json.Unmarshal(raw, &retained); err != nil {
			t.Fatal(err)
		}
		order := retained.Fields[0].OptionOrder
		if order == nil || order.Source != "graphql_response" || !reflect.DeepEqual(order.IDs, tc.want) {
			t.Fatal("observed order was not retained")
		}
	}
}
