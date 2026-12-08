package components

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestDiscoveryIsShortAndTruthful(t *testing.T) {
	items := List()
	if len(items) == 0 || len(items) > 30 {
		t.Fatalf("unexpected number of components: %d", len(items))
	}
	seen := map[string]bool{}
	for _, item := range items {
		if item.ID == "" || item.Category == "" || item.Description == "" || seen[item.ID] {
			t.Fatalf("invalid discovery entry: %#v", item)
		}
		seen[item.ID] = true
		d, err := Describe(item.ID)
		if err != nil || d.ID != item.ID || d.Version == "" || len(d.PropertiesSchema) == 0 {
			t.Fatalf("missing descriptor for %q: %#v %v", item.ID, d, err)
		}
		if len(d.SupportedRenderers) != 0 {
			t.Fatalf("renderer advertised before implementation: %#v", d.SupportedRenderers)
		}
		var schema map[string]any
		if err := json.Unmarshal(d.PropertiesSchema, &schema); err != nil || schema["type"] != "object" {
			t.Fatalf("invalid schema for %q", item.ID)
		}
		if err := Validate(item.ID, d.Example, References{Data: []string{"project.summary"}, Narrative: []string{"executive_summary"}}, ""); err != nil {
			t.Fatalf("example does not satisfy schema for %q: %v", item.ID, err)
		}
	}
	if _, err := Describe("unknown.secret"); !errors.Is(err, ErrUnknownComponent) {
		t.Fatalf("unknown component: %v", err)
	}
}

func TestPropertySchemasAndReferences(t *testing.T) {
	tests := []struct {
		name, id, props, renderer string
		refs                      []string
		want                      error
	}{
		{"valid heading", "text.heading", `{"text":"Overview","level":2}`, "", nil, nil},
		{"missing required property", "text.heading", `{"level":2}`, "", nil, ErrInvalidProperties},
		{"invalid heading level", "text.heading", `{"text":"x","level":7}`, "", nil, ErrInvalidProperties},
		{"extra property", "text.heading", `{"text":"x","html":"<script>"}`, "", nil, ErrInvalidProperties},
		{"duplicate key", "text.heading", `{"text":"x","text":"y"}`, "", nil, ErrInvalidProperties},
		{"known data reference", "document.metadata", `{"data_ref":"project.summary"}`, "", []string{"project.summary"}, nil},
		{"unknown data reference", "document.metadata", `{"data_ref":"project.summary"}`, "", []string{"other"}, ErrUnknownReference},
		{"unsafe data reference", "document.metadata", `{"data_ref":"../secret"}`, "", []string{"../secret"}, ErrInvalidProperties},
		{"remote data reference", "document.metadata", `{"data_ref":"https://example.test/x"}`, "", nil, ErrInvalidProperties},
		{"unpaired surrogate", "text.heading", `{"text":"\ud800"}`, "", nil, ErrInvalidProperties},
		{"valid surrogate pair", "text.heading", `{"text":"\ud83d\ude00"}`, "", nil, nil},
		{"valid Persian", "text.heading", `{"text":"گزارش"}`, "", nil, nil},
		{"trailing value", "text.heading", `{"text":"x"} {}`, "", nil, ErrInvalidProperties},
		{"extreme number", "text.heading", `{"text":"x","level":1e9999}`, "", nil, ErrInvalidProperties},
		{"unsupported renderer", "text.heading", `{"text":"x"}`, "html", nil, ErrUnsupportedRenderer},
		{"unknown component", "text.missing", `{}`, "", nil, ErrUnknownComponent},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := Validate(tt.id, []byte(tt.props), References{Data: tt.refs}, tt.renderer)
			if tt.want == nil && err != nil || tt.want != nil && !errors.Is(err, tt.want) {
				t.Fatalf("got %v, want %v", err, tt.want)
			}
		})
	}
}

func TestBoundedRequestsAndIndexedDiagnostics(t *testing.T) {
	result, err := DescribeMany([]string{"text.heading", "missing-one", "missing-two"})
	if err != nil || len(result.Components) != 1 || len(result.Diagnostics) != 2 || result.Diagnostics[0].Index != 1 || result.Diagnostics[1].Index != 2 {
		t.Fatalf("unexpected result: %#v %v", result, err)
	}
	if _, err := DescribeMany(make([]string, 31)); !errors.Is(err, ErrLimit) {
		t.Fatalf("unbounded description request: %v", err)
	}
	if err := Validate("text.heading", []byte(`{"text":"x"}`), References{Data: make([]string, 1025)}, ""); !errors.Is(err, ErrLimit) {
		t.Fatalf("unbounded references: %v", err)
	}
	if err := Validate("text.heading", []byte(`{"text":"x"}`), References{Data: []string{strings.Repeat("a", 129)}}, ""); !errors.Is(err, ErrLimit) {
		t.Fatalf("oversized reference: %v", err)
	}
}

func TestNarrativeAndDataReferencesAreDistinct(t *testing.T) {
	props := []byte(`{"slot":"executive_summary","on_missing_data":"hide"}`)
	if err := Validate("text.markdown", props, References{Narrative: []string{"executive_summary"}}, ""); err != nil {
		t.Fatal(err)
	}
	if err := Validate("text.markdown", props, References{Data: []string{"executive_summary"}}, ""); !errors.Is(err, ErrUnknownReference) {
		t.Fatalf("data reference accepted as narrative: %v", err)
	}
	if err := Validate("document.cover", []byte(`{}`), References{}, ""); err != nil {
		t.Fatalf("specification cover without properties: %v", err)
	}
}

func TestDescriptorCopiesAreIndependent(t *testing.T) {
	a, err := Describe("text.heading")
	if err != nil {
		t.Fatal(err)
	}
	a.PropertiesSchema[0] = 'x'
	b, err := Describe("text.heading")
	if err != nil || !json.Valid(b.PropertiesSchema) {
		t.Fatal("descriptor shares mutable state")
	}
	m, err := Describe("document.metadata")
	if err != nil {
		t.Fatal(err)
	}
	m.RequiredData[0].Kind = "changed"
	m.RequiredData[0].Schema[0] = 'x'
	m.Example[0] = 'x'
	n, err := Describe("document.metadata")
	if err != nil || n.RequiredData[0].Kind != "data" || !json.Valid(n.RequiredData[0].Schema) || !json.Valid(n.Example) {
		t.Fatal("descriptor fields share mutable state")
	}
}

func TestRequiredDataSchemas(t *testing.T) {
	for _, tt := range []struct {
		id, property, raw string
		want              error
	}{
		{"document.metadata", "data_ref", `{"name":"example"}`, nil},
		{"document.metadata", "data_ref", `"not an object"`, ErrInvalidData},
		{"text.markdown", "slot", `"متن نمونه"`, nil},
		{"text.markdown", "slot", `{}`, ErrInvalidData},
		{"text.markdown", "missing", `"x"`, ErrUnknownReference},
		{"not.registered", "slot", `"x"`, ErrUnknownComponent},
	} {
		err := ValidateData(tt.id, tt.property, []byte(tt.raw))
		if tt.want == nil && err != nil || tt.want != nil && !errors.Is(err, tt.want) {
			t.Fatalf("%s/%s: %v", tt.id, tt.property, err)
		}
	}
}

func TestMalformedAndOversizedInputs(t *testing.T) {
	cases := [][]byte{
		[]byte("{\"text\":\"\xff\"}"),
		[]byte(`{"text":"\udc00"}`),
		[]byte(`{"text":"\ud800x"}`),
		[]byte(`{"text":"x"}` + strings.Repeat(" ", 65536)),
		[]byte(`{"text":"x","extra":` + strings.Repeat("[", 34) + `0` + strings.Repeat("]", 34) + `}`),
	}
	for _, data := range cases {
		if err := Validate("text.heading", data, References{}, ""); !errors.Is(err, ErrInvalidProperties) {
			t.Fatalf("malformed properties accepted: %v", err)
		}
	}
}
