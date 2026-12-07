package config

import (
	"errors"
	"github.com/agentiswho/reportgen/internal/disclosure"
	"sort"
)

func object(value any) map[string]any { m, _ := value.(map[string]any); return m }

func disclosureFromConfig(value map[string]any) (disclosure.Rules, error) {
	settings := object(object(value["security"])["disclosure"])
	result := disclosure.Rules{Audiences: map[string]disclosure.AudienceGrant{}}
	result.RequireExternalApproval, _ = settings["require_external_approval"].(bool)
	for audience, audienceValue := range object(settings["audiences"]) {
		a := disclosure.AudienceGrant{Operations: map[disclosure.Operation]disclosure.OperationGrant{}}
		for operation, operationValue := range object(audienceValue) {
			raw := object(operationValue)
			g := disclosure.OperationGrant{FieldsByDetail: map[string]map[disclosure.Field]bool{}}
			g.Allowed, _ = raw["allowed"].(bool)
			g.PrivateRepositories, _ = raw["private_repositories"].(bool)
			for detail, values := range object(raw["fields"]) {
				fieldMap := map[disclosure.Field]bool{}
				items, ok := values.([]any)
				if !ok {
					return disclosure.Rules{}, errors.New("invalid disclosure fields")
				}
				for _, value := range items {
					field, ok := value.(string)
					if !ok {
						return disclosure.Rules{}, errors.New("invalid disclosure fields")
					}
					fieldMap[disclosure.Field(field)] = true
				}
				g.FieldsByDetail[detail] = fieldMap
			}
			a.Operations[disclosure.Operation(operation)] = g
		}
		result.Audiences[audience] = a
	}
	return result, nil
}

// An absent layer imposes no restriction. An explicitly present layer is
// closed-world, including an empty map, and can only reduce other layers.
func intersectDisclosureLayers(layers ...map[string]any) (disclosure.Rules, bool, error) {
	var result disclosure.Rules
	present := false
	for _, layer := range layers {
		security := object(layer["security"])
		_, ok := security["disclosure"]
		if !ok {
			continue
		}
		rules, err := disclosureFromConfig(layer)
		if err != nil {
			return disclosure.Rules{}, false, err
		}
		if err = disclosure.ValidateRules(rules); err != nil {
			return disclosure.Rules{}, false, err
		}
		if !present {
			result, err = disclosure.Intersect(rules, rules)
			present = true
		} else {
			result, err = disclosure.Intersect(result, rules)
		}
		if err != nil {
			return disclosure.Rules{}, false, err
		}
	}
	return result, present, nil
}
func disclosureAsConfig(r disclosure.Rules) map[string]any {
	audienceMap := map[string]any{}
	for audience, a := range r.Audiences {
		ops := map[string]any{}
		for operation, g := range a.Operations {
			detailMap := map[string]any{}
			for detail, fields := range g.FieldsByDetail {
				values := []any{}
				for field, allowed := range fields {
					if allowed {
						values = append(values, string(field))
					}
				}
				sort.Slice(values, func(i, j int) bool { return values[i].(string) < values[j].(string) })
				detailMap[detail] = values
			}
			ops[string(operation)] = map[string]any{"allowed": g.Allowed, "private_repositories": g.PrivateRepositories, "fields": detailMap}
		}
		audienceMap[audience] = ops
	}
	return map[string]any{"require_external_approval": r.RequireExternalApproval, "audiences": audienceMap}
}
