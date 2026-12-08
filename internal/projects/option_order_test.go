package projects

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/agentiswho/reportgen/internal/github"
)

func TestObservedOptionOrderAndLegacyUnknown(t *testing.T) {
	scope := Scope{Host: "github.com", Owner: "example", OwnerType: "user", Number: 7}
	single := strings.Replace(selectField, `"id":"optionA"`, `"id":"optionZ"`, 1)
	single = strings.Replace(single, `"id":"optionB"`, `"id":"optionA"`, 1)
	source := &fakeSource{pages: []github.Response{page("user", "example", "100", "projectA", "["+single+","+multiField+"]", false, "")}}
	got, err := Collect(context.Background(), source, scope, "100")
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range got.Fields {
		if field.OptionOrder == nil || field.OptionOrder.Source != "graphql_response" || !reflect.DeepEqual(field.OptionOrder.IDs, []string{"optionZ", "optionA"}) || field.Options[0].ID != "optionA" {
			t.Fatalf("observed order lost for %s", field.Type)
		}
	}
	normalized, err := Normalize(got, scope)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(normalized.Fields[0].OptionOrder.IDs, []string{"optionZ", "optionA"}) {
		t.Fatal("normalization lost order")
	}
	before, _ := json.Marshal(normalized)
	normalized.Fields[0].OptionOrder.IDs[0], normalized.Fields[0].OptionOrder.IDs[1] = normalized.Fields[0].OptionOrder.IDs[1], normalized.Fields[0].OptionOrder.IDs[0]
	reordered, err := Normalize(normalized, scope)
	if err != nil {
		t.Fatal(err)
	}
	after, _ := json.Marshal(reordered)
	if sha256.Sum256(before) == sha256.Sum256(after) {
		t.Fatal("reorder did not change digest")
	}
	if !reflect.DeepEqual(reordered.Fields[0].Options, normalized.Fields[0].Options) {
		t.Fatal("reorder changed canonical option values")
	}
	for _, order := range []*OptionOrder{
		{Source: "ui_order", IDs: []string{"optionZ", "optionA"}},
		{Source: "graphql_response", IDs: []string{"optionZ", "optionZ"}},
		{Source: "graphql_response", IDs: []string{"optionZ", "missing"}},
		{Source: "graphql_response", IDs: nil},
	} {
		bad := normalized
		bad.Fields = append([]Field(nil), normalized.Fields...)
		bad.Fields[0].OptionOrder = order
		if _, err := Normalize(bad, scope); err == nil {
			t.Fatal("invalid option order accepted")
		}
	}
	for i := range got.Fields {
		got.Fields[i].OptionOrder = nil
	}
	legacy, err := Normalize(got, scope)
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range legacy.Fields {
		if field.OptionOrder != nil {
			t.Fatal("legacy order invented")
		}
	}
}

func TestObservedEmptyOptionOrderIsKnown(t *testing.T) {
	raw := strings.Replace(selectField, `[{"id":"optionA","name":"Ready","color":"BLUE","description":""},{"id":"optionB","name":"Done","color":"GREEN","description":""}]`, `[]`, 1)
	field, unsupported, err := parseField([]byte(raw))
	if err != nil || unsupported || field.OptionOrder == nil || field.OptionOrder.Source != "graphql_response" || field.OptionOrder.IDs == nil || len(field.OptionOrder.IDs) != 0 {
		t.Fatal("observed empty order was not retained")
	}
}
