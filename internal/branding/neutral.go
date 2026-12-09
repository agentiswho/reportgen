package branding

import "strings"

// NeutralBrand returns a validated, non-official fallback theme. It ships no
// logo or font files; font family names are generic system fallbacks. Setting
// productBranding requests ReportGen branding from a future renderer, but this
// package does not provide a product logo or implement a renderer. The two
// options have distinct brand IDs so a version always identifies one snapshot.
// Layout tokens are suggestions; their application depends on renderer support.
func NeutralBrand(productBranding bool) (Package, error) {
	id, name, show := "neutral", "Neutral Theme", "false"
	if productBranding {
		id, name, show = "neutral-reportgen", "Neutral Theme with ReportGen Branding", "true"
	}
	manifest := strings.NewReplacer("{{ID}}", id, "{{NAME}}", name, "{{SHOW_BRANDING}}", show).Replace(neutralManifest)
	files := map[string][]byte{"brand.yaml": []byte(manifest), "tokens.json": []byte(neutralTokens)}
	return validatedPackage(files)
}

const neutralManifest = `schema_version: 1
brand:
  id: {{ID}}
  version: 1.0.0
  name: {{NAME}}
colors:
  primary: "#172A46"
  secondary: "#475569"
  background: "#FFFFFF"
  text: "#111827"
typography:
  latin:
    heading: sans-serif
    body: sans-serif
  persian:
    heading: sans-serif
    body: sans-serif
geometry:
  border_radius: 0
  border_width: 1
charts:
  semantic_colors:
    completed: "#15803D"
    active: "#2563EB"
    blocked: "#B91C1C"
    delayed: "#92400E"
document:
  show_page_numbers: true
  show_document_id: true
  show_reportgen_branding: {{SHOW_BRANDING}}
`

// A reusable, neutral layout suggestion; the token format is not yet a
// renderer contract, and consuming applications may choose other dimensions.
const neutralTokens = `{"layout":{"grid_columns":12,"spacing_unit":8,"page_margin":24,"header":true,"footer":true}}`
