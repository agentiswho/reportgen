// Package branding validates untrusted, in-memory brand packages.
package branding

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"io"
	"path"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
	"golang.org/x/image/font/sfnt"
)

// Limits apply to the uncompressed package and include all files.
const (
	MaxFiles         = 128
	MaxFileBytes     = 4 << 20
	MaxPackageBytes  = 16 << 20
	MaxDocumentBytes = 1 << 20
	MaxDepth         = 32
)

// Validation errors never include package content or paths.
var (
	ErrInvalidPackage  = errors.New("invalid brand package")
	ErrInvalidManifest = errors.New("invalid brand manifest")
	ErrInvalidAsset    = errors.New("invalid brand asset")
	ErrLimit           = errors.New("brand package limit exceeded")
	ErrPathUnsupported = errors.New("brand path validation unsupported on this platform")
)

type FileMetadata struct {
	Path   string
	Size   int
	SHA256 string
}
type Metadata struct {
	SchemaVersion     int
	ID, Version, Name string
	Files             []FileMetadata
}

type fontPair struct {
	Heading string `yaml:"heading"`
	Body    string `yaml:"body"`
}
type manifest struct {
	SchemaVersion int               `yaml:"schema_version"`
	FontLicenses  map[string]string `yaml:"font_licenses"`
	Brand         struct {
		ID      string `yaml:"id"`
		Version string `yaml:"version"`
		Name    string `yaml:"name"`
	} `yaml:"brand"`
	Identity struct {
		Logo      string `yaml:"logo"`
		Publisher string `yaml:"publisher"`
	} `yaml:"identity"`
	Colors struct {
		Primary    string `yaml:"primary"`
		Secondary  string `yaml:"secondary"`
		Background string `yaml:"background"`
		Text       string `yaml:"text"`
	} `yaml:"colors"`
	Typography struct {
		Latin   fontPair `yaml:"latin"`
		Persian fontPair `yaml:"persian"`
	} `yaml:"typography"`
	Geometry struct {
		BorderRadius *float64 `yaml:"border_radius"`
		BorderWidth  *float64 `yaml:"border_width"`
	} `yaml:"geometry"`
	Charts struct {
		SemanticColors struct {
			Completed string `yaml:"completed"`
			Active    string `yaml:"active"`
			Blocked   string `yaml:"blocked"`
			Delayed   string `yaml:"delayed"`
		} `yaml:"semantic_colors"`
	} `yaml:"charts"`
	Document struct {
		ShowPageNumbers       *bool `yaml:"show_page_numbers"`
		ShowDocumentID        *bool `yaml:"show_document_id"`
		ShowReportgenBranding *bool `yaml:"show_reportgen_branding"`
	} `yaml:"document"`
}

var idPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,99}$`)
var versionPattern = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*)?(\+[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*)?$`)
var colorPattern = regexp.MustCompile(`^#[0-9A-Fa-f]{6}$`)

// Validate checks a package after its caller has safely read bounded regular files.
// This function does not access the filesystem or network. Returned metadata must
// not be treated as permission to execute or render package contents as code.
// SVG references (including use, href and url()) are temporarily unsupported;
// this avoids cyclic or exponentially expanding reference graphs.
func Validate(files map[string][]byte) (Metadata, error) {
	var result Metadata
	if len(files) == 0 {
		return result, ErrInvalidPackage
	}
	if len(files) > MaxFiles {
		return result, ErrLimit
	}
	total := 0
	names := make([]string, 0, len(files))
	fontNames := make([]string, 0)
	for name, data := range files {
		if len(data) > MaxFileBytes {
			return result, ErrLimit
		}
		total += len(data)
		if total > MaxPackageBytes {
			return result, ErrLimit
		}
		if len(name) > 240 || !utf8.ValidString(name) || strings.IndexFunc(name, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) >= 0 || name == "." || strings.ContainsAny(name, "\\\x00\r\n") || strings.HasPrefix(name, "/") || path.Clean(name) != name {
			return result, ErrInvalidPackage
		}
		switch {
		case name == "brand.yaml", name == "tokens.json":
		case strings.HasPrefix(name, "assets/"):
			if !strings.HasSuffix(strings.ToLower(name), ".svg") {
				return result, ErrInvalidAsset
			}
			if err := validateSVG(data); err != nil {
				return result, err
			}
		case strings.HasPrefix(name, "fonts/"):
			if !validFont(name, data) {
				return result, ErrInvalidAsset
			}
			fontNames = append(fontNames, name)
		case strings.HasPrefix(name, "licenses/"):
			if len(data) == 0 || !utf8.Valid(data) || strings.TrimSpace(string(data)) == "" || bytes.IndexByte(data, 0) >= 0 {
				return result, ErrInvalidAsset
			}
		default:
			return result, ErrInvalidPackage
		}
		names = append(names, name)
	}
	data, ok := files["brand.yaml"]
	if !ok || len(data) == 0 {
		return result, ErrInvalidManifest
	}
	if len(data) > MaxDocumentBytes {
		return result, ErrLimit
	}
	var root yaml.Node
	dec := yaml.NewDecoder(bytes.NewReader(data))
	if dec.Decode(&root) != nil {
		return result, ErrInvalidManifest
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); err != io.EOF {
		return result, ErrInvalidManifest
	}
	count := 0
	if !safeYAML(&root, 0, &count) {
		return result, ErrInvalidManifest
	}
	dec = yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var m manifest
	if dec.Decode(&m) != nil {
		return result, ErrInvalidManifest
	}
	if m.SchemaVersion != 1 || !idPattern.MatchString(m.Brand.ID) || !versionPattern.MatchString(m.Brand.Version) || !validText(m.Brand.Name, 200) {
		return result, ErrInvalidManifest
	}
	// Every packaged font must explicitly identify an existing local license.
	// This establishes association only, not legal validity or distribution rights.
	if len(m.FontLicenses) != len(fontNames) {
		return result, ErrInvalidManifest
	}
	for _, font := range fontNames {
		license, ok := m.FontLicenses[font]
		if !ok || !strings.HasPrefix(license, "licenses/") {
			return result, ErrInvalidManifest
		}
		if _, ok = files[license]; !ok {
			return result, ErrInvalidManifest
		}
	}
	if m.Identity.Logo != "" {
		if !strings.HasPrefix(m.Identity.Logo, "assets/") {
			return result, ErrInvalidManifest
		}
		if _, ok := files[m.Identity.Logo]; !ok {
			return result, ErrInvalidManifest
		}
	}
	if m.Identity.Publisher != "" && !validText(m.Identity.Publisher, 200) {
		return result, ErrInvalidManifest
	}
	for _, c := range []string{m.Colors.Primary, m.Colors.Secondary, m.Colors.Background, m.Colors.Text, m.Charts.SemanticColors.Completed, m.Charts.SemanticColors.Active, m.Charts.SemanticColors.Blocked, m.Charts.SemanticColors.Delayed} {
		if c != "" && !colorPattern.MatchString(c) {
			return result, ErrInvalidManifest
		}
	}
	for _, s := range []string{m.Typography.Latin.Heading, m.Typography.Latin.Body, m.Typography.Persian.Heading, m.Typography.Persian.Body} {
		if s != "" && !validText(s, 200) {
			return result, ErrInvalidManifest
		}
	}
	for _, v := range []*float64{m.Geometry.BorderRadius, m.Geometry.BorderWidth} {
		if v != nil && (*v < 0 || *v > 1000 || *v != *v) {
			return result, ErrInvalidManifest
		}
	}
	if b, ok := files["tokens.json"]; ok {
		if len(b) > MaxDocumentBytes {
			return result, ErrLimit
		}
		if !safeJSON(b) {
			return result, ErrInvalidPackage
		}
	}
	sort.Strings(names)
	result = Metadata{SchemaVersion: m.SchemaVersion, ID: m.Brand.ID, Version: m.Brand.Version, Name: m.Brand.Name}
	for _, name := range names {
		sum := sha256.Sum256(files[name])
		result.Files = append(result.Files, FileMetadata{Path: name, Size: len(files[name]), SHA256: hex.EncodeToString(sum[:])})
	}
	return result, nil
}
func validText(s string, max int) bool {
	if len(s) == 0 || len(s) > max || !utf8.ValidString(s) || strings.TrimSpace(s) != s {
		return false
	}
	for _, r := range s {
		if r < 32 || r == 127 {
			return false
		}
	}
	return true
}
func safeYAML(n *yaml.Node, depth int, count *int) bool {
	*count++
	if depth > MaxDepth || *count > 20000 || n.Anchor != "" || n.Kind == yaml.AliasNode || (n.Tag != "" && n.Tag != "!!map" && n.Tag != "!!seq" && n.Tag != "!!str" && n.Tag != "!!int" && n.Tag != "!!float" && n.Tag != "!!bool" && n.Tag != "!!null") {
		return false
	}
	if n.Kind == yaml.MappingNode {
		seen := map[string]bool{}
		for i := 0; i < len(n.Content); i += 2 {
			k := n.Content[i]
			if k.Kind != yaml.ScalarNode || k.Tag != "!!str" || seen[k.Value] {
				return false
			}
			seen[k.Value] = true
		}
	}
	for _, child := range n.Content {
		if !safeYAML(child, depth+1, count) {
			return false
		}
	}
	return true
}
func safeJSON(data []byte) bool {
	if !validJSONUnicode(data) {
		return false
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	count := 0
	if !jsonValue(d, 0, &count) {
		return false
	}
	_, err := d.Token()
	return err == io.EOF
}
func jsonValue(d *json.Decoder, depth int, count *int) bool {
	*count++
	if depth > MaxDepth || *count > 20000 {
		return false
	}
	t, err := d.Token()
	if err != nil {
		return false
	}
	switch t {
	case json.Delim('{'):
		seen := map[string]bool{}
		for d.More() {
			k, e := d.Token()
			if e != nil {
				return false
			}
			s, ok := k.(string)
			if !ok || seen[s] {
				return false
			}
			seen[s] = true
			if !jsonValue(d, depth+1, count) {
				return false
			}
		}
		end, e := d.Token()
		return e == nil && end == json.Delim('}')
	case json.Delim('['):
		for d.More() {
			if !jsonValue(d, depth+1, count) {
				return false
			}
		}
		end, e := d.Token()
		return e == nil && end == json.Delim(']')
	case json.Delim('}'), json.Delim(']'):
		return false
	}
	return true
}

var svgElements = map[string]bool{"svg": true, "g": true, "path": true, "rect": true, "circle": true, "ellipse": true, "line": true, "polyline": true, "polygon": true, "defs": true, "linearGradient": true, "radialGradient": true, "stop": true, "clipPath": true, "mask": true, "title": true, "desc": true}
var svgAttrs = map[string]bool{"id": true, "viewBox": true, "width": true, "height": true, "x": true, "y": true, "x1": true, "y1": true, "x2": true, "y2": true, "cx": true, "cy": true, "r": true, "rx": true, "ry": true, "d": true, "points": true, "transform": true, "fill": true, "fill-rule": true, "fill-opacity": true, "stroke": true, "stroke-width": true, "stroke-linecap": true, "stroke-linejoin": true, "stroke-miterlimit": true, "stroke-dasharray": true, "stroke-dashoffset": true, "stroke-opacity": true, "opacity": true, "offset": true, "stop-color": true, "stop-opacity": true, "gradientUnits": true, "gradientTransform": true, "spreadMethod": true, "clip-path": true, "clip-rule": true, "mask": true, "maskUnits": true, "maskContentUnits": true, "preserveAspectRatio": true, "version": true, "role": true, "aria-label": true, "aria-labelledby": true}
var svgURLFunction = regexp.MustCompile(`(?i)url\s*\(`)

func validateSVG(data []byte) error {
	if len(data) == 0 || len(data) > MaxDocumentBytes {
		if len(data) > MaxDocumentBytes {
			return ErrLimit
		}
		return ErrInvalidAsset
	}
	d := xml.NewDecoder(bytes.NewReader(data))
	depth, count, roots := 0, 0, 0
	for {
		t, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return ErrInvalidAsset
		}
		count++
		if count > 20000 {
			return ErrLimit
		}
		switch v := t.(type) {
		case xml.Directive:
			return ErrInvalidAsset
		case xml.ProcInst:
			if v.Target != "xml" || roots != 0 {
				return ErrInvalidAsset
			}
		case xml.StartElement:
			depth++
			if depth > MaxDepth {
				return ErrLimit
			}
			if depth == 1 {
				roots++
				if roots != 1 || v.Name.Local != "svg" {
					return ErrInvalidAsset
				}
			}
			if (v.Name.Space != "" && v.Name.Space != "http://www.w3.org/2000/svg") || !svgElements[v.Name.Local] {
				return ErrInvalidAsset
			}
			for _, a := range v.Attr {
				if a.Name.Space == "xmlns" || (a.Name.Space == "" && a.Name.Local == "xmlns") {
					if a.Value != "http://www.w3.org/2000/svg" && a.Value != "http://www.w3.org/1999/xlink" {
						return ErrInvalidAsset
					}
					continue
				}
				if a.Name.Space != "" && a.Name.Space != "http://www.w3.org/1999/xlink" {
					return ErrInvalidAsset
				}
				if !svgAttrs[a.Name.Local] || strings.ContainsAny(a.Value, "\\\x00\r\n") {
					return ErrInvalidAsset
				}
				lower := strings.ToLower(a.Value)
				if svgURLFunction.MatchString(a.Value) || strings.Contains(a.Value, "/*") || strings.Contains(a.Value, "*/") {
					return ErrInvalidAsset
				}
				if strings.Contains(lower, "javascript:") || strings.Contains(lower, "data:") || strings.Contains(lower, "http:") || strings.Contains(lower, "https:") {
					return ErrInvalidAsset
				}
			}
		case xml.EndElement:
			depth--
		case xml.CharData:
			if depth == 0 && len(bytes.TrimSpace(v)) != 0 {
				return ErrInvalidAsset
			}
		}
	}
	if roots != 1 || depth != 0 {
		return ErrInvalidAsset
	}
	return nil
}

// encoding/json replaces invalid UTF-8 and unpaired surrogate escapes with the
// replacement character. Reject those inputs instead of changing token values.
func validJSONUnicode(data []byte) bool {
	if !utf8.Valid(data) {
		return false
	}
	inString := false
	for i := 0; i < len(data); i++ {
		if !inString {
			if data[i] == '"' {
				inString = true
			}
			continue
		}
		if data[i] == '"' {
			inString = false
			continue
		}
		if data[i] != '\\' {
			continue
		}
		i++
		if i >= len(data) {
			return false
		}
		if data[i] != 'u' {
			continue
		}
		if i+4 >= len(data) {
			return false
		}
		code, ok := jsonHex4(data[i+1 : i+5])
		if !ok {
			return false
		}
		i += 4
		if code >= 0xdc00 && code <= 0xdfff {
			return false
		}
		if code >= 0xd800 && code <= 0xdbff {
			if i+6 >= len(data) || data[i+1] != '\\' || data[i+2] != 'u' {
				return false
			}
			low, ok := jsonHex4(data[i+3 : i+7])
			if !ok || low < 0xdc00 || low > 0xdfff {
				return false
			}
			i += 6
		}
	}
	return true
}
func jsonHex4(b []byte) (uint16, bool) {
	var v uint16
	for _, c := range b {
		v <<= 4
		switch {
		case c >= '0' && c <= '9':
			v += uint16(c - '0')
		case c >= 'a' && c <= 'f':
			v += uint16(c - 'a' + 10)
		case c >= 'A' && c <= 'F':
			v += uint16(c - 'A' + 10)
		default:
			return 0, false
		}
	}
	return v, true
}

// validFont accepts single-font SFNT TrueType or CFF OpenType files. sfnt.Parse
// verifies its supported directory and required tables; it is not a full font
// sanitizer, and does not validate all optional tables or every glyph program.
// WOFF, WOFF2, collections, and unsupported SFNT variants fail closed.
func validFont(name string, data []byte) bool {
	if len(data) < 12 {
		return false
	}
	ext := strings.ToLower(path.Ext(name))
	if ext == ".ttf" {
		if !bytes.Equal(data[:4], []byte{0, 1, 0, 0}) && !bytes.Equal(data[:4], []byte("true")) {
			return false
		}
	} else if ext == ".otf" {
		if !bytes.Equal(data[:4], []byte("OTTO")) {
			return false
		}
	} else {
		return false
	}
	_, err := sfnt.Parse(data)
	return err == nil
}
