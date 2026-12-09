package branding

import (
	"encoding/json"
	"testing"

	"go.yaml.in/yaml/v3"
)

func TestNeutralBrandVariants(t *testing.T) {
	for _, tc := range []struct {
		enabled bool
		id      string
	}{{false, "neutral"}, {true, "neutral-reportgen"}} {
		p, err := NeutralBrand(tc.enabled)
		if err != nil {
			t.Fatal(err)
		}
		if p.Metadata.ID != tc.id || p.Metadata.Version != "1.0.0" {
			t.Fatalf("unexpected metadata: %#v", p.Metadata)
		}
		if _, err = Validate(p.Files); err != nil {
			t.Fatalf("invalid neutral package: %v", err)
		}
		var m manifest
		if err = yaml.Unmarshal(p.Files["brand.yaml"], &m); err != nil {
			t.Fatal(err)
		}
		if m.Identity.Logo != "" || m.Identity.Publisher != "" || m.Geometry.BorderRadius == nil || *m.Geometry.BorderRadius != 0 || m.Document.ShowReportgenBranding == nil || *m.Document.ShowReportgenBranding != tc.enabled {
			t.Fatal("incorrect neutral settings")
		}
		if m.Typography.Latin.Body != "sans-serif" || m.Typography.Persian.Body != "sans-serif" || m.Charts.SemanticColors.Completed == "" || m.Charts.SemanticColors.Active == "" || m.Charts.SemanticColors.Blocked == "" || m.Charts.SemanticColors.Delayed == "" {
			t.Fatal("missing theme values")
		}
		var tokens struct {
			Layout struct {
				GridColumns int  `json:"grid_columns"`
				SpacingUnit int  `json:"spacing_unit"`
				Header      bool `json:"header"`
				Footer      bool `json:"footer"`
			} `json:"layout"`
		}
		if err = json.Unmarshal(p.Files["tokens.json"], &tokens); err != nil {
			t.Fatal(err)
		}
		if tokens.Layout.GridColumns != 12 || tokens.Layout.SpacingUnit <= 0 || !tokens.Layout.Header || !tokens.Layout.Footer {
			t.Fatal("missing layout suggestions")
		}
	}
}
func TestNeutralBrandReturnsIndependentSnapshots(t *testing.T) {
	first, err := NeutralBrand(false)
	if err != nil {
		t.Fatal(err)
	}
	first.Files["brand.yaml"][0] = 'X'
	second, err := NeutralBrand(false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = Validate(second.Files); err != nil {
		t.Fatalf("mutation affected a subsequent package: %v", err)
	}
}
