package projects

import (
	"strings"

	"github.com/agentiswho/reportgen/internal/config"
)

// Mapping records an explicit selector and its resolution within one Project.
// A missing or ambiguous selector never invents a field or falls back from an ID.
type Mapping struct {
	SelectorKind string  `json:"selector_kind"`
	Selector     string  `json:"selector"`
	FieldID      *string `json:"field_id"`
	Status       string  `json:"status"`
}

func ResolveMappings(settings map[string]any, project Snapshot) map[string]Mapping {
	result := map[string]Mapping{}
	for _, name := range []string{"status", "priority", "story_points", "estimated_hours", "allocated_hours", "actual_hours", "remaining_hours", "start_date", "target_date", "actual_start", "actual_end", "iteration", "progress"} {
		kind, value, ok := config.FieldSelector(settings, project.Owner, project.Number, name)
		if !ok {
			continue
		}
		result[name] = Mapping{SelectorKind: kind, Selector: value, Status: "unresolved"}
		if kind == "name" && project.Status != "complete" {
			mapping := result[name]
			mapping.Status = "incomplete"
			result[name] = mapping
			continue
		}
		matches := []string{}
		for _, field := range project.Fields {
			if kind == "id" && field.ID == value || kind == "name" && strings.EqualFold(field.Name, value) {
				matches = append(matches, field.ID)
			}
		}
		mapping := result[name]
		if len(matches) == 1 {
			id := matches[0]
			mapping.FieldID = &id
			mapping.Status = "resolved"
		} else if len(matches) == 0 && project.Status != "complete" {
			mapping.Status = "incomplete"
		} else if len(matches) > 1 {
			mapping.Status = "ambiguous"
		}
		result[name] = mapping
	}
	return result
}
