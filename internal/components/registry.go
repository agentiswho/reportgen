// Package components provides versioned contracts for report components.
// Descriptor availability does not imply a renderer is implemented.
package components

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

var (
	ErrUnknownComponent    = errors.New("unknown component")
	ErrInvalidProperties   = errors.New("invalid component properties")
	ErrInvalidData         = errors.New("invalid component data")
	ErrUnknownReference    = errors.New("unknown data reference")
	ErrUnsupportedRenderer = errors.New("unsupported component renderer")
	ErrSchemaUnavailable   = errors.New("component schema unavailable")
	ErrLimit               = errors.New("component request limit exceeded")
)

// Summary is intentionally small enough for discovery without loading schemas.
type Summary struct {
	ID          string `json:"id"`
	Category    string `json:"category"`
	Description string `json:"description"`
}

type DataRequirement struct {
	Property    string          `json:"property"`
	Kind        string          `json:"kind"`
	Description string          `json:"description"`
	Schema      json.RawMessage `json:"schema"`
}

// References keeps data inputs and narrative slots in separate namespaces.
type References struct {
	Data      []string
	Narrative []string
}

type LayoutConstraints struct {
	PreferredWidth    string `json:"preferred_width"`
	CanSplit          bool   `json:"can_split"`
	SupportsLandscape bool   `json:"supports_landscape"`
}

type Descriptor struct {
	ID                 string            `json:"id"`
	Version            string            `json:"version"`
	Category           string            `json:"category"`
	Description        string            `json:"description"`
	PropertiesSchema   json.RawMessage   `json:"properties_schema"`
	RequiredData       []DataRequirement `json:"required_data"`
	SupportedRenderers []string          `json:"supported_renderers"`
	Layout             LayoutConstraints `json:"layout_constraints"`
	Example            json.RawMessage   `json:"example"`
}

type Diagnostic struct {
	Index int    `json:"index"`
	Code  string `json:"code"`
}

type Descriptions struct {
	Components  []Descriptor `json:"components"`
	Diagnostics []Diagnostic `json:"diagnostics"`
}

type definition struct {
	Descriptor
	compiled     *jsonschema.Schema
	compiledData map[string]*jsonschema.Schema
}

const schemaPrefix = `{"$schema":"https://json-schema.org/draft/2020-12/schema","type":"object","additionalProperties":false,`

var definitions = []definition{
	{Descriptor: Descriptor{ID: "document.cover", Version: "1.0.0", Category: "document", Description: "Report cover text.", PropertiesSchema: json.RawMessage(schemaPrefix + `"properties":{"title":{"type":"string","minLength":1,"maxLength":500},"subtitle":{"type":"string","maxLength":1000}}}`), Example: json.RawMessage(`{}`)}},
	{Descriptor: Descriptor{ID: "document.metadata", Version: "1.0.0", Category: "document", Description: "Metadata from a declared data reference.", PropertiesSchema: json.RawMessage(schemaPrefix + `"properties":{"data_ref":{"type":"string","pattern":"^[a-z][a-z0-9._-]{0,127}$"}},"required":["data_ref"]}`), RequiredData: []DataRequirement{{Property: "data_ref", Kind: "data", Description: "Declared metadata object.", Schema: json.RawMessage(`{"$schema":"https://json-schema.org/draft/2020-12/schema","type":"object","maxProperties":100}`)}}, Example: json.RawMessage(`{"data_ref":"project.summary"}`)}},
	{Descriptor: Descriptor{ID: "layout.divider", Version: "1.0.0", Category: "layout", Description: "Visual separation between sections.", PropertiesSchema: json.RawMessage(schemaPrefix + `"properties":{}}`), Example: json.RawMessage(`{}`)}},
	{Descriptor: Descriptor{ID: "layout.grid", Version: "1.0.0", Category: "layout", Description: "Grid layout for nested components.", PropertiesSchema: json.RawMessage(schemaPrefix + `"properties":{"columns":{"type":"integer","minimum":1,"maximum":6},"gap":{"type":"number","minimum":0,"maximum":100}},"required":["columns"]}`), Example: json.RawMessage(`{"columns":2,"gap":8}`)}},
	{Descriptor: Descriptor{ID: "layout.page_break", Version: "1.0.0", Category: "layout", Description: "Explicit page break.", PropertiesSchema: json.RawMessage(schemaPrefix + `"properties":{}}`), Example: json.RawMessage(`{}`)}},
	{Descriptor: Descriptor{ID: "layout.stack", Version: "1.0.0", Category: "layout", Description: "Stack nested components vertically.", PropertiesSchema: json.RawMessage(schemaPrefix + `"properties":{"gap":{"type":"number","minimum":0,"maximum":100}}}`), Example: json.RawMessage(`{"gap":8}`)}},
	{Descriptor: Descriptor{ID: "text.callout", Version: "1.0.0", Category: "text", Description: "A plain-text highlighted note.", PropertiesSchema: json.RawMessage(schemaPrefix + `"properties":{"text":{"type":"string","minLength":1,"maxLength":10000},"kind":{"enum":["info","warning","success"]}},"required":["text"]}`), Example: json.RawMessage(`{"text":"Check scope","kind":"info"}`)}},
	{Descriptor: Descriptor{ID: "text.heading", Version: "1.0.0", Category: "text", Description: "A plain-text section heading.", PropertiesSchema: json.RawMessage(schemaPrefix + `"properties":{"text":{"type":"string","minLength":1,"maxLength":500},"level":{"type":"integer","minimum":1,"maximum":6}},"required":["text"]}`), Example: json.RawMessage(`{"text":"Overview","level":2}`)}},
	{Descriptor: Descriptor{ID: "text.markdown", Version: "1.0.0", Category: "text", Description: "Markdown from a declared narrative slot.", PropertiesSchema: json.RawMessage(schemaPrefix + `"properties":{"slot":{"type":"string","pattern":"^[a-z][a-z0-9._-]{0,127}$"},"on_missing_data":{"enum":["error","show_notice","hide"]}},"required":["slot"]}`), RequiredData: []DataRequirement{{Property: "slot", Kind: "narrative", Description: "Declared narrative slot text.", Schema: json.RawMessage(`{"$schema":"https://json-schema.org/draft/2020-12/schema","type":"string","maxLength":50000}`)}}, Example: json.RawMessage(`{"slot":"executive_summary"}`)}},
	{Descriptor: Descriptor{ID: "text.paragraph", Version: "1.0.0", Category: "text", Description: "A plain-text paragraph.", PropertiesSchema: json.RawMessage(schemaPrefix + `"properties":{"text":{"type":"string","minLength":1,"maxLength":10000}},"required":["text"]}`), Example: json.RawMessage(`{"text":"Summary"}`)}},
}

type noNetwork struct{}

func (noNetwork) Load(string) (any, error) {
	return nil, errors.New("external schema references disabled")
}

var compileOnce sync.Once
var compileErr error

func compile() {
	for i := range definitions {
		item := &definitions[i]
		doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(item.PropertiesSchema))
		if err != nil {
			compileErr = err
			return
		}
		item.compiledData = make(map[string]*jsonschema.Schema, len(item.RequiredData))
		for _, req := range item.RequiredData {
			dataDoc, err := jsonschema.UnmarshalJSON(bytes.NewReader(req.Schema))
			if err != nil {
				compileErr = err
				return
			}
			dataCompiler := jsonschema.NewCompiler()
			dataCompiler.UseLoader(noNetwork{})
			dataURI := "https://reportgen.invalid/schema/components/" + item.ID + "/" + req.Property + ".json"
			if err = dataCompiler.AddResource(dataURI, dataDoc); err != nil {
				compileErr = err
				return
			}
			compiledData, err := dataCompiler.Compile(dataURI)
			if err != nil {
				compileErr = err
				return
			}
			item.compiledData[req.Property] = compiledData
		}
		compiler := jsonschema.NewCompiler()
		compiler.UseLoader(noNetwork{})
		uri := "https://reportgen.invalid/schema/components/" + item.ID + ".json"
		if err = compiler.AddResource(uri, doc); err == nil {
			item.compiled, err = compiler.Compile(uri)
		}
		if err != nil {
			compileErr = err
			return
		}
	}
}

// List returns deterministic summaries and no schemas or unimplemented IDs.
func List() []Summary {
	out := make([]Summary, 0, len(definitions))
	for _, d := range definitions {
		out = append(out, Summary{d.ID, d.Category, d.Description})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func lookup(id string) *definition {
	for i := range definitions {
		if definitions[i].ID == id {
			return &definitions[i]
		}
	}
	return nil
}

// Describe returns a detached descriptor. Unknown IDs never echo user input.
func Describe(id string) (Descriptor, error) {
	d := lookup(id)
	if d == nil {
		return Descriptor{}, ErrUnknownComponent
	}
	out := d.Descriptor
	out.PropertiesSchema = append(json.RawMessage(nil), d.PropertiesSchema...)
	out.Example = append(json.RawMessage(nil), d.Example...)
	out.RequiredData = append([]DataRequirement{}, d.RequiredData...)
	for i := range out.RequiredData {
		out.RequiredData[i].Schema = append(json.RawMessage(nil), out.RequiredData[i].Schema...)
	}
	out.SupportedRenderers = append([]string{}, d.SupportedRenderers...)
	out.Layout = LayoutConstraints{PreferredWidth: "full", CanSplit: false, SupportsLandscape: false}
	return out, nil
}

// ValidateData validates one resolved value against a selected requirement's
// schema. It does not retrieve the value or grant access to its source.
func ValidateData(id, property string, raw []byte) error {
	d := lookup(id)
	if d == nil {
		return ErrUnknownComponent
	}
	if len(raw) == 0 || len(raw) > 65536 || !validJSONUnicode(raw) {
		return ErrInvalidData
	}
	value, err := parseJSON(raw)
	if err != nil {
		return ErrInvalidData
	}
	compileOnce.Do(compile)
	if compileErr != nil {
		return ErrSchemaUnavailable
	}
	schema, ok := d.compiledData[property]
	if !ok {
		return ErrUnknownReference
	}
	if err := schema.Validate(value); err != nil {
		return ErrInvalidData
	}
	return nil
}

// DescribeMany returns one indexed diagnostic for each missing ID without
// exposing the caller's potentially sensitive input in diagnostics.
func DescribeMany(ids []string) (Descriptions, error) {
	result := Descriptions{Components: []Descriptor{}, Diagnostics: []Diagnostic{}}
	if len(ids) > 30 {
		return result, ErrLimit
	}
	for i, id := range ids {
		d, err := Describe(id)
		if err != nil {
			result.Diagnostics = append(result.Diagnostics, Diagnostic{Index: i, Code: "UNKNOWN_COMPONENT"})
			continue
		}
		result.Components = append(result.Components, d)
	}
	return result, nil
}

// Validate checks properties and verifies required references against the
// caller's declared inputs. It does not evaluate templates or render content.
func Validate(id string, properties []byte, references References, renderer string) error {
	d := lookup(id)
	if d == nil {
		return ErrUnknownComponent
	}
	if renderer != "" {
		return ErrUnsupportedRenderer
	}
	if len(references.Data) > 1024 || len(references.Narrative) > 1024 || len(references.Data)+len(references.Narrative) > 1024 {
		return ErrLimit
	}
	for _, group := range [][]string{references.Data, references.Narrative} {
		for _, ref := range group {
			if len(ref) > 128 {
				return ErrLimit
			}
		}
	}
	if len(properties) == 0 || len(properties) > 65536 || !validJSONUnicode(properties) {
		return ErrInvalidProperties
	}
	value, err := parseJSON(properties)
	if err != nil {
		return ErrInvalidProperties
	}
	compileOnce.Do(compile)
	if compileErr != nil {
		return ErrSchemaUnavailable
	}
	if err = d.compiled.Validate(value); err != nil {
		return ErrInvalidProperties
	}
	obj, ok := value.(map[string]any)
	if !ok {
		return ErrInvalidProperties
	}
	for _, req := range d.RequiredData {
		ref, ok := obj[req.Property].(string)
		if !ok {
			return ErrInvalidProperties
		}
		found := false
		var group []string
		switch req.Kind {
		case "data":
			group = references.Data
		case "narrative":
			group = references.Narrative
		default:
			return ErrSchemaUnavailable
		}
		for _, allowed := range group {
			if allowed == ref {
				found = true
				break
			}
		}
		if !found {
			return ErrUnknownReference
		}
	}
	return nil
}

// parseJSON rejects duplicate keys, trailing content and excessive nesting.
func parseJSON(raw []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	value, err := readJSON(dec, 0)
	if err != nil {
		return nil, err
	}
	if _, err = dec.Token(); err != io.EOF {
		return nil, ErrInvalidProperties
	}
	return value, nil
}

func readJSON(dec *json.Decoder, depth int) (any, error) {
	if depth > 32 {
		return nil, ErrInvalidProperties
	}
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	delim, isDelim := tok.(json.Delim)
	if !isDelim {
		if number, ok := tok.(json.Number); ok {
			if len(number) > 128 {
				return nil, ErrInvalidProperties
			}
			v, err := strconv.ParseFloat(string(number), 64)
			if err != nil || math.IsInf(v, 0) || math.IsNaN(v) {
				return nil, ErrInvalidProperties
			}
		}
		return tok, nil
	}
	switch delim {
	case '{':
		obj := make(map[string]any)
		for dec.More() {
			key, err := dec.Token()
			if err != nil {
				return nil, err
			}
			name, ok := key.(string)
			if !ok || strings.ContainsRune(name, '\x00') {
				return nil, ErrInvalidProperties
			}
			if _, ok := obj[name]; ok {
				return nil, ErrInvalidProperties
			}
			obj[name], err = readJSON(dec, depth+1)
			if err != nil {
				return nil, err
			}
		}
		end, err := dec.Token()
		if err != nil || end != json.Delim('}') {
			return nil, ErrInvalidProperties
		}
		return obj, nil
	case '[':
		arr := []any{}
		for dec.More() {
			v, err := readJSON(dec, depth+1)
			if err != nil {
				return nil, err
			}
			arr = append(arr, v)
		}
		end, err := dec.Token()
		if err != nil || end != json.Delim(']') {
			return nil, ErrInvalidProperties
		}
		return arr, nil
	default:
		return nil, ErrInvalidProperties
	}
}

// encoding/json replaces isolated UTF-16 surrogate escapes, so reject them
// before decoding to preserve the input's identity.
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
		code, ok := hex4(data[i+1 : i+5])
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
			low, ok := hex4(data[i+3 : i+7])
			if !ok || low < 0xdc00 || low > 0xdfff {
				return false
			}
			i += 6
		}
	}
	return true
}

func hex4(b []byte) (uint16, bool) {
	var n uint16
	for _, c := range b {
		n <<= 4
		switch {
		case c >= '0' && c <= '9':
			n += uint16(c - '0')
		case c >= 'a' && c <= 'f':
			n += uint16(c - 'a' + 10)
		case c >= 'A' && c <= 'F':
			n += uint16(c - 'A' + 10)
		default:
			return 0, false
		}
	}
	return n, true
}
