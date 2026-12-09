package projects

import (
	"encoding/json"
	"testing"
)

func TestMappingsUseProjectOverrideAndPreferID(t *testing.T) {
	cfg := map[string]any{"mapping": map[string]any{"default_project_fields": map[string]any{"status": map[string]any{"name": "Stage"}}, "project_overrides": []any{map[string]any{"owner": "example", "number": json.Number("8"), "fields": map[string]any{"status": map[string]any{"id": "fieldB", "name": "Stage"}}}}}}
	first := Snapshot{Status: "complete", Owner: "example", Number: 7, Fields: []Field{{ID: "fieldA", Name: "Stage"}}}
	second := Snapshot{Status: "complete", Owner: "example", Number: 8, Fields: []Field{{ID: "fieldA", Name: "Stage"}, {ID: "fieldB", Name: "Workflow"}}}
	a, b := ResolveMappings(cfg, first)["status"], ResolveMappings(cfg, second)["status"]
	if a.FieldID == nil || *a.FieldID != "fieldA" || b.FieldID == nil || *b.FieldID != "fieldB" || b.SelectorKind != "id" {
		t.Fatal("per-project field identity was not preserved")
	}
	second.Status = "partial"
	b = ResolveMappings(cfg, second)["status"]
	if b.Status != "resolved" {
		t.Fatal("known ID not resolved")
	}
	second.Fields = second.Fields[:1]
	b = ResolveMappings(cfg, second)["status"]
	if b.Status != "incomplete" || b.FieldID != nil {
		t.Fatal("missing ID in partial snapshot reported absent")
	}
	second.Status = "complete"
	second.Fields = second.Fields[:1]
	b = ResolveMappings(cfg, second)["status"]
	if b.Status != "unresolved" || b.FieldID != nil {
		t.Fatal("missing ID fell back to name")
	}
	first.Status = "partial"
	a = ResolveMappings(cfg, first)["status"]
	if a.Status != "incomplete" || a.FieldID != nil {
		t.Fatal("name resolved with incomplete fields")
	}
	first.Status = "complete"
	first.Fields = append(first.Fields, Field{ID: "fieldC", Name: "stage"})
	a = ResolveMappings(cfg, first)["status"]
	if a.Status != "ambiguous" || a.FieldID != nil {
		t.Fatal("ambiguous name was resolved")
	}
}

func TestMappingReportsKnownUnsupportedFieldByID(t *testing.T) {
	cfg := map[string]any{"mapping": map[string]any{"default_project_fields": map[string]any{"status": map[string]any{"id": "fieldFuture", "name": "Stage"}}}}
	project := Snapshot{Status: "partial", Owner: "example", Number: 7, Fields: []Field{{ID: "fieldA", Name: "Stage"}}, UnsupportedFields: []Field{{ID: "fieldFuture", Name: "Future", Type: "ProjectV2Field", DataType: "FUTURE_KIND"}}}
	mapping := ResolveMappings(cfg, project)["status"]
	if mapping.Status != "unsupported" || mapping.FieldID == nil || *mapping.FieldID != "fieldFuture" || mapping.SelectorKind != "id" {
		t.Fatal("known unsupported field was not distinguished from missing evidence")
	}
	project.UnsupportedFields = nil
	mapping = ResolveMappings(cfg, project)["status"]
	if mapping.Status != "incomplete" || mapping.FieldID != nil {
		t.Fatal("unobserved ID was inferred from another field")
	}
}
