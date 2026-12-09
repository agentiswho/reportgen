package projects

import (
	"strings"

	"github.com/agentiswho/reportgen/internal/config"
)

// Mapping records an explicit selector and its resolution within one Project.
// A missing or ambiguous selector never invents a field or falls back from an ID.
// An unsupported result identifies observed common metadata, not a usable field.
type Mapping struct {
	SelectorKind string  `json:"selector_kind"`
	Selector     string  `json:"selector"`
	FieldID      *string `json:"field_id"`
	Status       string  `json:"status"`
}

type Selector struct {
	Kind  string `json:"kind"`
	Value string `json:"value"`
}

// Selectors captures only the effective per-Project field selectors.
func Selectors(settings map[string]any, owner string, number int) map[string]Selector {
	result := map[string]Selector{}
	for _, name := range []string{"status", "priority", "story_points", "estimated_hours", "allocated_hours", "actual_hours", "remaining_hours", "start_date", "target_date", "actual_start", "actual_end", "iteration", "progress"} {
		kind, value, ok := config.FieldSelector(settings, owner, number, name)
		if ok {
			result[name] = Selector{Kind: kind, Value: value}
		}
	}
	return result
}

func ResolveMappings(settings map[string]any, project Snapshot) map[string]Mapping {
	result := map[string]Mapping{}
	for name, selector := range Selectors(settings, project.Owner, project.Number) {
		kind, value := selector.Kind, selector.Value
		result[name] = Mapping{SelectorKind: kind, Selector: value, Status: "unresolved"}
		if kind == "name" && project.Status != "complete" {
			mapping := result[name]
			mapping.Status = "incomplete"
			result[name] = mapping
			continue
		}
		type match struct {
			id          string
			unsupported bool
		}
		matches := []match{}
		for _, field := range project.Fields {
			if kind == "id" && field.ID == value || kind == "name" && strings.EqualFold(field.Name, value) {
				matches = append(matches, match{id: field.ID})
			}
		}
		if kind == "id" {
			for _, field := range project.UnsupportedFields {
				if field.ID == value {
					matches = append(matches, match{id: field.ID, unsupported: true})
				}
			}
		}
		mapping := result[name]
		if len(matches) == 1 {
			id := matches[0].id
			mapping.FieldID = &id
			mapping.Status = "resolved"
			if matches[0].unsupported {
				mapping.Status = "unsupported"
			}
		} else if len(matches) == 0 && project.Status != "complete" {
			mapping.Status = "incomplete"
		} else if len(matches) > 1 {
			mapping.Status = "ambiguous"
		}
		result[name] = mapping
	}
	return result
}
