package projects

import (
	"encoding/json"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/agentiswho/reportgen/internal/github"
)

// Normalize validates a source snapshot at the persistence boundary and
// returns a detached, deterministically ordered copy. The caller supplies the
// trusted workspace scope; a snapshot cannot grant itself access.
func Normalize(input Snapshot, scope Scope) (Snapshot, error) {
	if _, err := github.New(github.Config{Host: scope.Host, Owner: scope.Owner, OwnerType: scope.OwnerType, Projects: []int{scope.Number}}); err != nil || scope.Number < 1 || scope.OwnerType != "user" && scope.OwnerType != "organization" {
		return Snapshot{}, fail("SCOPE_INVALID")
	}
	if !strings.EqualFold(input.Owner, scope.Owner) || input.OwnerType != scope.OwnerType || input.Number != scope.Number || !opaque(input.ID) || !validProjectURL(input.URL, scope) || !textOK(input.Title, 1024, false) || input.Description != nil && !textOK(*input.Description, 4096, true) || !dateTime(input.CreatedAt) || !dateTime(input.UpdatedAt) || input.Fields == nil || input.UnsupportedFieldTypes == nil || len(input.Fields)+len(input.UnsupportedFieldTypes) > 10000 {
		return Snapshot{}, fail("SOURCE_INVALID")
	}
	created, _ := time.Parse(time.RFC3339Nano, input.CreatedAt)
	updated, _ := time.Parse(time.RFC3339Nano, input.UpdatedAt)
	if updated.Before(created) {
		return Snapshot{}, fail("SOURCE_INCONSISTENT")
	}
	if len(input.UnsupportedFieldTypes) == 0 && input.Status != "complete" || len(input.UnsupportedFieldTypes) > 0 && input.Status != "partial" {
		return Snapshot{}, fail("SOURCE_INCONSISTENT")
	}
	if input.ObservationConsistency != "" && input.ObservationConsistency != "unknown" && input.ObservationConsistency != ObservationNonAtomic {
		return Snapshot{}, fail("SOURCE_INVALID")
	}
	for _, typ := range input.UnsupportedFieldTypes {
		if !textOK(typ, 100, false) {
			return Snapshot{}, fail("SOURCE_INVALID")
		}
		for _, c := range typ {
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_') {
				return Snapshot{}, fail("SOURCE_INVALID")
			}
		}
		switch typ {
		case "ProjectV2SingleSelectField", "ProjectV2IterationField":
			return Snapshot{}, fail("SOURCE_INVALID")
		}
	}
	if len(input.UnsupportedFields) > len(input.UnsupportedFieldTypes) {
		return Snapshot{}, fail("SOURCE_INCONSISTENT")
	}
	types := make(map[string]int, len(input.UnsupportedFieldTypes))
	for _, typ := range input.UnsupportedFieldTypes {
		types[typ]++
	}
	var size int64
	for _, field := range input.UnsupportedFields {
		if types[field.Type] == 0 || !opaque(field.ID) || !textOK(field.Name, 512, false) || !textOK(field.DataType, 100, false) || !dateTime(field.CreatedAt) || !dateTime(field.UpdatedAt) || field.Options != nil || field.OptionOrder != nil || field.Configuration != nil {
			return Snapshot{}, fail("SOURCE_INVALID")
		}
		created, _ := time.Parse(time.RFC3339Nano, field.CreatedAt)
		updated, _ := time.Parse(time.RFC3339Nano, field.UpdatedAt)
		if updated.Before(created) {
			return Snapshot{}, fail("SOURCE_INCONSISTENT")
		}
		if field.Type == "ProjectV2Field" && (!graphQLEnum(field.DataType) || scalarFieldDataType(field.DataType) || field.DataType == "SINGLE_SELECT" || field.DataType == "MULTI_SELECT" || field.DataType == "ITERATION") {
			return Snapshot{}, fail("SOURCE_INVALID")
		}
		types[field.Type]--
		size += int64(len(field.ID) + len(field.Name) + len(field.Type) + len(field.DataType) + 512)
		if size > 64<<20 {
			return Snapshot{}, fail("SOURCE_LIMIT")
		}
	}
	if types["ProjectV2Field"] != 0 {
		return Snapshot{}, fail("SOURCE_INCONSISTENT")
	}
	for _, field := range input.Fields {
		for _, value := range []string{field.ID, field.Name, field.Type, field.DataType, field.CreatedAt, field.UpdatedAt} {
			if !utf8.ValidString(value) {
				return Snapshot{}, fail("SOURCE_INVALID")
			}
		}
		if len(field.Options) > 10000 || field.Configuration != nil && len(field.Configuration.Iterations) > 10000 {
			return Snapshot{}, fail("SOURCE_LIMIT")
		}
		if field.OptionOrder != nil {
			if field.Type != "ProjectV2SingleSelectField" && field.Type != "ProjectV2MultiSelectField" || field.OptionOrder.Source != "graphql_response" || field.OptionOrder.IDs == nil || len(field.OptionOrder.IDs) != len(field.Options) {
				return Snapshot{}, fail("SOURCE_INVALID")
			}
			ids := make(map[string]bool, len(field.Options))
			for _, option := range field.Options {
				ids[option.ID] = true
			}
			for _, id := range field.OptionOrder.IDs {
				if !opaque(id) || !ids[id] {
					return Snapshot{}, fail("SOURCE_INVALID")
				}
				delete(ids, id)
				size += int64(len(id) + 32)
			}
			if len(ids) != 0 {
				return Snapshot{}, fail("SOURCE_INVALID")
			}
		}
		size += int64(len(field.ID) + len(field.Name) + len(field.Type) + len(field.DataType) + 512)
		for _, option := range field.Options {
			for _, value := range []string{option.ID, option.Name, option.Color, option.Description} {
				if !utf8.ValidString(value) {
					return Snapshot{}, fail("SOURCE_INVALID")
				}
			}
			size += int64(len(option.ID) + len(option.Name) + len(option.Color) + len(option.Description) + 128)
		}
		if field.Configuration != nil {
			for _, item := range field.Configuration.Iterations {
				for _, value := range []string{item.ID, item.Title, item.Start, item.EndExclusive} {
					if !utf8.ValidString(value) {
						return Snapshot{}, fail("SOURCE_INVALID")
					}
				}
				size += int64(len(item.ID) + len(item.Title) + len(item.Start) + len(item.EndExclusive) + 128)
			}
		}
		if size > 64<<20 {
			return Snapshot{}, fail("SOURCE_LIMIT")
		}
	}
	encoded, err := json.Marshal(input)
	if err != nil || len(encoded) > 64<<20 {
		return Snapshot{}, fail("SOURCE_LIMIT")
	}
	var out Snapshot
	if json.Unmarshal(encoded, &out) != nil {
		return Snapshot{}, fail("SOURCE_INVALID")
	}
	out.Owner = strings.ToLower(out.Owner)
	seen := map[string]bool{}
	for _, f := range out.UnsupportedFields {
		if seen[f.ID] {
			return Snapshot{}, fail("SOURCE_INCONSISTENT")
		}
		seen[f.ID] = true
	}
	for i, f := range out.Fields {
		if seen[f.ID] || f.Options == nil {
			return Snapshot{}, fail("SOURCE_INCONSISTENT")
		}
		seen[f.ID] = true
		node := map[string]any{"__typename": f.Type, "id": f.ID, "name": f.Name, "dataType": f.DataType, "createdAt": f.CreatedAt, "updatedAt": f.UpdatedAt}
		switch f.Type {
		case "ProjectV2SingleSelectField":
			if f.Configuration != nil {
				return Snapshot{}, fail("SOURCE_INCONSISTENT")
			}
			node["options"] = f.Options
		case "ProjectV2MultiSelectField":
			if f.Configuration != nil {
				return Snapshot{}, fail("SOURCE_INCONSISTENT")
			}
			node["multiSelectOptions"] = f.Options
		case "ProjectV2IterationField":
			if f.Configuration == nil || len(f.Options) != 0 || f.Configuration.Iterations == nil {
				return Snapshot{}, fail("SOURCE_INCONSISTENT")
			}
			current, completed := []any{}, []any{}
			for _, it := range f.Configuration.Iterations {
				end, ok := iterationEnd(it.Start, it.Duration)
				if !ok || end != it.EndExclusive {
					return Snapshot{}, fail("SOURCE_INCONSISTENT")
				}
				v := map[string]any{"id": it.ID, "title": it.Title, "startDate": it.Start, "duration": it.Duration}
				if it.Completed {
					completed = append(completed, v)
				} else {
					current = append(current, v)
				}
			}
			node["configuration"] = map[string]any{"duration": f.Configuration.Duration, "startDay": f.Configuration.StartDay, "iterations": current, "completedIterations": completed}
		case "ProjectV2Field":
			if f.Configuration != nil || len(f.Options) != 0 {
				return Snapshot{}, fail("SOURCE_INCONSISTENT")
			}
		default:
			return Snapshot{}, fail("SOURCE_INVALID")
		}
		raw, e := json.Marshal(node)
		if e != nil {
			return Snapshot{}, fail("SOURCE_INVALID")
		}
		normalized, unsupported, e := parseField(raw)
		if e != nil {
			return Snapshot{}, e
		}
		if unsupported {
			return Snapshot{}, fail("SOURCE_INVALID")
		}
		// Re-parsing validates options but cannot recover source order from a
		// legacy sorted snapshot. Retain only explicitly recorded provenance.
		normalized.OptionOrder = f.OptionOrder
		out.Fields[i] = normalized
	}
	sort.Slice(out.Fields, func(i, j int) bool { return out.Fields[i].ID < out.Fields[j].ID })
	sort.Slice(out.UnsupportedFields, func(i, j int) bool { return out.UnsupportedFields[i].ID < out.UnsupportedFields[j].ID })
	sort.Strings(out.UnsupportedFieldTypes)
	return out, nil
}
