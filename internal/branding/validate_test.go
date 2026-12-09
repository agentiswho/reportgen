package branding

import (
	"errors"
	"strings"
	"testing"

	"golang.org/x/image/font/gofont/goregular"
)

const sample = `schema_version: 1
brand:
  id: client-brand
  version: 1.0.0
  name: Example Client
identity:
  logo: assets/logo.svg
  publisher: Example Client
colors:
  primary: '#172A46'
  secondary: '#64748B'
  background: '#FFFFFF'
  text: '#111827'
typography:
  latin:
    heading: Inter
    body: Inter
  persian:
    heading: Vazirmatn
    body: Vazirmatn
geometry:
  border_radius: 0
  border_width: 1
charts:
  semantic_colors:
    completed: '#15803D'
    active: '#2563EB'
    blocked: '#B91C1C'
    delayed: '#B45309'
document:
  show_page_numbers: true
  show_document_id: true
  show_reportgen_branding: false
`

func fixture() map[string][]byte {
	return map[string][]byte{"brand.yaml": []byte(sample), "assets/logo.svg": []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10"><path d="M0 0L10 10" fill="#fff"/></svg>`), "tokens.json": []byte(`{"color":{"primary":"#172A46"}}`)}
}
func TestValidateSample(t *testing.T) {
	files := fixture()
	m, err := Validate(files)
	if err != nil {
		t.Fatal(err)
	}
	if m.ID != "client-brand" || m.Version != "1.0.0" || len(m.Files) != 3 || m.Files[0].Path != "assets/logo.svg" || len(m.Files[0].SHA256) != 64 {
		t.Fatalf("unexpected metadata: %#v", m)
	}
	again, err := Validate(files)
	if err != nil || again.Files[0].SHA256 != m.Files[0].SHA256 {
		t.Fatal("hash not deterministic")
	}
}
func TestRejectMalformedPackages(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(map[string][]byte)
		want   error
	}{
		{"missing manifest", func(f map[string][]byte) { delete(f, "brand.yaml") }, ErrInvalidManifest},
		{"traversal", func(f map[string][]byte) { f["assets/../../escape.svg"] = []byte("x") }, ErrInvalidPackage},
		{"bad schema", func(f map[string][]byte) {
			f["brand.yaml"] = []byte(strings.Replace(sample, "schema_version: 1", "schema_version: 2", 1))
		}, ErrInvalidManifest},
		{"duplicate yaml", func(f map[string][]byte) { f["brand.yaml"] = append(f["brand.yaml"], []byte("schema_version: 1\n")...) }, ErrInvalidManifest},
		{"yaml anchor", func(f map[string][]byte) {
			f["brand.yaml"] = []byte(strings.Replace(sample, "name: Example Client", "name: &x Example Client", 1))
		}, ErrInvalidManifest},
		{"missing asset", func(f map[string][]byte) { delete(f, "assets/logo.svg") }, ErrInvalidManifest},
		{"remote logo", func(f map[string][]byte) {
			f["brand.yaml"] = []byte(strings.Replace(sample, "assets/logo.svg", "https://example.test/logo.svg", 1))
		}, ErrInvalidManifest},
		{"bad color", func(f map[string][]byte) {
			f["brand.yaml"] = []byte(strings.Replace(sample, "#172A46", "red; background:url(x)", 1))
		}, ErrInvalidManifest},
		{"duplicate json", func(f map[string][]byte) { f["tokens.json"] = []byte(`{"a":1,"a":2}`) }, ErrInvalidPackage},
		{"missing license", func(f map[string][]byte) { f["fonts/test.ttf"] = goregular.TTF }, ErrInvalidManifest},
		{"svg script", func(f map[string][]byte) { f["assets/logo.svg"] = []byte(`<svg><script>alert(1)</script></svg>`) }, ErrInvalidAsset},
		{"svg external href", func(f map[string][]byte) {
			f["assets/logo.svg"] = []byte(`<svg><use href="https://example.test/a"/></svg>`)
		}, ErrInvalidAsset},
		{"svg css", func(f map[string][]byte) { f["assets/logo.svg"] = []byte(`<svg><path style="fill:red"/></svg>`) }, ErrInvalidAsset},
		{"svg entity", func(f map[string][]byte) {
			f["assets/logo.svg"] = []byte(`<!DOCTYPE svg [<!ENTITY x SYSTEM "file:///etc/passwd">]><svg>&x;</svg>`)
		}, ErrInvalidAsset},
		{"oversize", func(f map[string][]byte) { f["tokens.json"] = make([]byte, MaxFileBytes+1) }, ErrLimit},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := fixture()
			tt.mutate(f)
			_, err := Validate(f)
			if !errors.Is(err, tt.want) {
				t.Fatalf("got %v, want %v", err, tt.want)
			}
		})
	}
}

// The upstream Go font is a redistributable test fixture; package and license
// records below are synthetic and do not assert rights for arbitrary fonts.
func TestFontsWithLicense(t *testing.T) {
	f := fixture()
	f["fonts/example.ttf"] = goregular.TTF
	f["licenses/font.txt"] = []byte("Synthetic license")
	f["brand.yaml"] = append(f["brand.yaml"], []byte("font_licenses:\n  fonts/example.ttf: licenses/font.txt\n")...)
	if _, err := Validate(f); err != nil {
		t.Fatal(err)
	}
}
func TestFontValidation(t *testing.T) {
	cases := []struct {
		name     string
		fontName string
		font     []byte
		mapping  string
		license  []byte
		want     error
	}{
		{"random data", "fonts/example.ttf", []byte("not a font"), "fonts/example.ttf: licenses/font.txt", []byte("license"), ErrInvalidAsset},
		{"truncated font", "fonts/example.ttf", goregular.TTF[:100], "fonts/example.ttf: licenses/font.txt", []byte("license"), ErrInvalidAsset},
		{"extension mismatch", "fonts/example.otf", goregular.TTF, "fonts/example.otf: licenses/font.txt", []byte("license"), ErrInvalidAsset},
		{"unsupported woff", "fonts/example.woff2", goregular.TTF, "fonts/example.woff2: licenses/font.txt", []byte("license"), ErrInvalidAsset},
		{"missing association", "fonts/example.ttf", goregular.TTF, "", []byte("license"), ErrInvalidManifest},
		{"missing referenced license", "fonts/example.ttf", goregular.TTF, "fonts/example.ttf: licenses/missing.txt", []byte("license"), ErrInvalidManifest},
		{"unrelated license path", "fonts/example.ttf", goregular.TTF, "fonts/example.ttf: assets/logo.svg", []byte("license"), ErrInvalidManifest},
		{"nonexistent font", "fonts/example.ttf", goregular.TTF, "fonts/other.ttf: licenses/font.txt", []byte("license"), ErrInvalidManifest},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := fixture()
			f[tc.fontName] = tc.font
			f["licenses/font.txt"] = tc.license
			if tc.mapping != "" {
				f["brand.yaml"] = append(f["brand.yaml"], []byte("font_licenses:\n  "+tc.mapping+"\n")...)
			}
			if _, err := Validate(f); !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
		})
	}
}
func TestJSONDepthLimit(t *testing.T) {
	f := fixture()
	f["tokens.json"] = []byte(strings.Repeat("[", MaxDepth+1) + "0" + strings.Repeat("]", MaxDepth+1))
	if _, err := Validate(f); !errors.Is(err, ErrInvalidPackage) {
		t.Fatalf("got %v", err)
	}
}

func TestRejectSVGReferences(t *testing.T) {
	for _, svg := range []string{
		`<svg><use href="#a"/></svg>`,
		`<svg xmlns:xlink="http://www.w3.org/1999/xlink"><g id="a"><use xlink:href="#a"/></g></svg>`,
		`<svg><defs><g id="a"><use href="#b"/><use href="#b"/></g><g id="b"><use href="#a"/></g></defs></svg>`,
		`<svg><path fill="url(#gradient)"/></svg>`,
		`<svg><g clip-path="url(#clip)"/></svg>`,
		`<svg><linearGradient href="#other"/></svg>`,
	} {
		f := fixture()
		f["assets/logo.svg"] = []byte(svg)
		if _, err := Validate(f); !errors.Is(err, ErrInvalidAsset) {
			t.Fatalf("reference accepted: %s (%v)", svg, err)
		}
	}
}

func TestJSONUnicode(t *testing.T) {
	cases := []struct {
		name  string
		data  []byte
		valid bool
	}{
		{"valid pair", []byte(`{"text":"\uD83D\uDE00"}`), true},
		{"valid nonascii", []byte(`{"text":"فارسی"}`), true},
		{"escaped slash", []byte(`{"text":"\\uD800"}`), true},
		{"invalid utf8", []byte{'{', '"', 'a', '"', ':', '"', 0xff, '"', '}'}, false},
		{"unpaired high", []byte(`{"text":"\uD800"}`), false},
		{"unpaired low", []byte(`{"text":"\uDC00"}`), false},
		{"bad second surrogate", []byte(`{"text":"\uD800\u0041"}`), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := fixture()
			f["tokens.json"] = tc.data
			_, err := Validate(f)
			if (err == nil) != tc.valid {
				t.Fatalf("got %v, valid %v", err, tc.valid)
			}
		})
	}
}
func TestRejectControlCharactersInPaths(t *testing.T) {
	for _, r := range []rune{'\t', '\x1b', '\u0085', '\u202e'} {
		f := fixture()
		f["licenses/bad"+string(r)+"name.txt"] = []byte("synthetic")
		if _, err := Validate(f); !errors.Is(err, ErrInvalidPackage) {
			t.Fatalf("accepted control U+%04X: %v", r, err)
		}
	}
}

func TestRejectWhitespaceOnlyFontLicense(t *testing.T) {
	f := fixture()
	f["fonts/example.ttf"] = goregular.TTF
	f["licenses/font.txt"] = []byte(" \t\n\u00a0")
	f["brand.yaml"] = append(f["brand.yaml"], []byte("font_licenses:\n  fonts/example.ttf: licenses/font.txt\n")...)
	if _, err := Validate(f); !errors.Is(err, ErrInvalidAsset) {
		t.Fatalf("got %v", err)
	}
}
