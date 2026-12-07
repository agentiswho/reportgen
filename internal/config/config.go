// Package config loads and validates the versioned project configuration.
package config

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/agentiswho/reportgen/internal/disclosure"
	"github.com/santhosh-tekuri/jsonschema/v6"
	"go.yaml.in/yaml/v3"
)

//go:embed schema.json
var schemaJSON []byte

const maxBytes = 1 << 20
const maxDepth = 32
const maxNodes = 20000

type Diagnostic struct {
	Code    string `json:"code"`
	Path    string `json:"path"`
	Message string `json:"message"`
}

type Options struct {
	GlobalPath, WorkspacePath         string
	GlobalRequired, WorkspaceRequired bool
	WorkspaceData                     []byte
	WorkspaceDataSet                  bool
	Environment                       map[string]string
	Overrides                         map[string]any
}

type Result struct {
	Valid         bool             `json:"valid"`
	SchemaVersion int              `json:"schema_version"`
	Warnings      []Diagnostic     `json:"warnings"`
	Diagnostics   []Diagnostic     `json:"diagnostics,omitempty"`
	Config        map[string]any   `json:"config,omitempty"`
	Disclosure    disclosure.Rules `json:"-"`
}

func Schema() []byte { return bytes.Clone(schemaJSON) }

// Redacted returns a display-only copy. User-supplied strings may be secrets
// in arbitrary formats, so only schema-constrained enum values are shown.
func Redacted(value map[string]any) map[string]any {
	return redact(value, "").(map[string]any)
}

func redact(value any, path string) any {
	switch v := value.(type) {
	case map[string]any:
		result := make(map[string]any, len(v))
		for key, child := range v {
			next := key
			if path != "" {
				next = path + "." + key
			}
			result[key] = redact(child, next)
		}
		return result
	case []any:
		result := make([]any, len(v))
		for i, child := range v {
			result[i] = redact(child, path)
		}
		return result
	case string:
		switch path {
		case "source.provider":
			if v == "github" {
				return v
			}
		case "source.owner.type", "source.projects.owner_type":
			if v == "user" || v == "organization" {
				return v
			}
		case "analytics.effort.internal_unit":
			if v == "minute" || v == "hour" {
				return v
			}
		case "analytics.effort.display_unit":
			if v == "minute" || v == "hour" || v == "day" {
				return v
			}
		}
		return "[REDACTED]"
	case json.Number:
		if path == "schema_version" && v == "1" {
			return v
		}
		return "[REDACTED]"
	case int, int64, float64:
		return "[REDACTED]"
	default:
		return value
	}
}

var (
	compiled, partialCompiled *jsonschema.Schema
	compileError              error
	compileOnce               sync.Once
)

type noNetwork struct{}

func (noNetwork) Load(string) (any, error) {
	return nil, errors.New("external schema references are disabled")
}

func schema(partial bool) (*jsonschema.Schema, error) {
	compileOnce.Do(func() {
		compile := func(partial bool) (*jsonschema.Schema, error) {
			doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(schemaJSON))
			if err != nil {
				return nil, err
			}
			if partial {
				dropNestedRequired(doc, true)
			}
			compiler := jsonschema.NewCompiler()
			compiler.UseLoader(noNetwork{})
			const id = "https://reportgen.invalid/schema/config-v1.json"
			if err := compiler.AddResource(id, doc); err != nil {
				return nil, err
			}
			return compiler.Compile(id)
		}
		compiled, compileError = compile(false)
		if compileError == nil {
			partialCompiled, compileError = compile(true)
		}
	})
	if partial {
		return partialCompiled, compileError
	}
	return compiled, compileError
}

func dropNestedRequired(v any, root bool) {
	switch x := v.(type) {
	case map[string]any:
		if _, ok := x["required"].([]any); !root && ok {
			delete(x, "required")
		}
		for _, child := range x {
			dropNestedRequired(child, false)
		}
	case []any:
		for _, child := range x {
			dropNestedRequired(child, false)
		}
	}
}

func diag(code, path, message string) Diagnostic {
	return Diagnostic{Code: code, Path: path, Message: message}
}

// Load applies defaults, global, workspace, approved environment and explicit
// overrides, in that order. Global security restrictions are upper bounds.
func Load(opts Options) Result {
	r := Result{SchemaVersion: 1, Warnings: []Diagnostic{}}
	effective := defaults()
	global, ds := readLayer(opts.GlobalPath, opts.GlobalRequired)
	if len(ds) != 0 {
		r.Diagnostics = ds
		return r
	}
	var workspace map[string]any
	if opts.WorkspaceDataSet {
		workspace, ds = readData(opts.WorkspaceData)
	} else {
		workspace, ds = readLayer(opts.WorkspacePath, opts.WorkspaceRequired)
	}
	if len(ds) != 0 {
		r.Diagnostics = ds
		return r
	}
	merge(effective, global)
	merge(effective, workspace)
	env, ds := environment(opts.Environment)
	if len(ds) != 0 {
		r.Diagnostics = ds
		return r
	}
	merge(effective, env)
	merge(effective, opts.Overrides)
	if containsSensitive(effective) {
		r.Diagnostics = []Diagnostic{diag("CONFIG_SENSITIVE", "$", "Credentials are not allowed in configuration.")}
		return r
	}
	if ds = validateShape(effective, false); len(ds) != 0 {
		r.Diagnostics = ds
		return r
	}
	if ds = validatePolicy(global, effective); len(ds) != 0 {
		r.Diagnostics = ds
		return r
	}
	if ds = validatePolicy(workspace, effective); len(ds) != 0 {
		r.Diagnostics = ds
		return r
	}
	if ds = validateSemantics(effective); len(ds) != 0 {
		r.Diagnostics = ds
		return r
	}
	var disclosureErr error
	var policyPresent bool
	r.Disclosure, policyPresent, disclosureErr = intersectDisclosureLayers(global, workspace, opts.Overrides)
	if disclosureErr != nil {
		r.Diagnostics = []Diagnostic{diag("CONFIG_INVALID", "$.security.disclosure", "Disclosure detail grants are inconsistent.")}
		return r
	}
	if policyPresent {
		object(effective["security"])["disclosure"] = disclosureAsConfig(r.Disclosure)
	}
	r.Valid = true
	r.Config = effective
	return r
}

func defaults() map[string]any {
	return map[string]any{
		"schema_version": json.Number("1"),
		"workspace":      map[string]any{"timezone": "UTC"},
		"source":         map[string]any{"provider": "github", "host": "github.com"},
		"analytics":      map[string]any{"effort": map[string]any{"internal_unit": "minute", "display_unit": "hour"}},
		"branding":       map[string]any{"default_profile": "default", "profiles": []any{"default"}},
		"security":       map[string]any{"allow_external_paths": false, "allow_remote_assets": false, "include_private_comments": false},
		"storage":        map[string]any{"busy_timeout": "5s"},
		"collection":     map[string]any{"comments": false},
	}
}

func readLayer(path string, required bool) (map[string]any, []Diagnostic) {
	if path == "" {
		if required {
			return nil, []Diagnostic{diag("CONFIG_NOT_FOUND", "$", "A required configuration file is unavailable.")}
		}
		return map[string]any{}, nil
	}
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) && !required {
		return map[string]any{}, nil
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxBytes {
		return nil, []Diagnostic{diag("CONFIG_FILE_INVALID", "$", "Configuration file is unavailable or invalid.")}
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, []Diagnostic{diag("CONFIG_FILE_INVALID", "$", "Configuration file is unavailable or invalid.")}
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil || len(data) > maxBytes {
		return nil, []Diagnostic{diag("CONFIG_FILE_INVALID", "$", "Configuration file is unavailable or too large.")}
	}
	return readData(data)
}

func readData(data []byte) (map[string]any, []Diagnostic) {
	if len(data) > maxBytes {
		return nil, []Diagnostic{diag("CONFIG_FILE_INVALID", "$", "Configuration file is unavailable or too large.")}
	}
	var node yaml.Node
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	if err := decoder.Decode(&node); err != nil {
		return nil, []Diagnostic{diag("CONFIG_YAML_INVALID", "$", "Configuration is not valid YAML.")}
	}
	var extra yaml.Node
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return nil, []Diagnostic{diag("CONFIG_YAML_INVALID", "$", "Exactly one YAML document is required.")}
	}
	count := 0
	if path, ok := safeNode(&node, 0, &count, nil); !ok {
		return nil, []Diagnostic{diag("CONFIG_YAML_UNSAFE", path, "Configuration contains unsupported YAML structure.")}
	}
	var decoded map[string]any
	if err := node.Decode(&decoded); err != nil || decoded == nil {
		return nil, []Diagnostic{diag("CONFIG_YAML_INVALID", "$", "Configuration must be a mapping.")}
	}
	encoded, err := json.Marshal(decoded)
	if err != nil {
		return nil, []Diagnostic{diag("CONFIG_YAML_INVALID", "$", "Configuration contains unsupported values.")}
	}
	var result map[string]any
	j := json.NewDecoder(bytes.NewReader(encoded))
	j.UseNumber()
	if err := j.Decode(&result); err != nil {
		return nil, []Diagnostic{diag("CONFIG_YAML_INVALID", "$", "Configuration contains unsupported values.")}
	}
	if containsSensitive(result) {
		return nil, []Diagnostic{diag("CONFIG_SENSITIVE", "$", "Credentials are not allowed in configuration.")}
	}
	return result, validateShape(result, true)
}

func safeNode(n *yaml.Node, depth int, count *int, path []string) (string, bool) {
	*count++
	if *count > maxNodes || depth > maxDepth || n.Kind == yaml.AliasNode || n.Anchor != "" {
		return safePath(path), false
	}
	if n.Kind == yaml.ScalarNode && n.Tag != "!!str" && n.Tag != "!!int" && n.Tag != "!!float" && n.Tag != "!!bool" && n.Tag != "!!null" {
		return safePath(path), false
	}
	if n.Kind == yaml.MappingNode {
		seen := map[string]bool{}
		for i := 0; i < len(n.Content); i += 2 {
			key := n.Content[i]
			childPath := path
			if knownPathSegments[key.Value] {
				childPath = append(append([]string(nil), path...), key.Value)
			}
			if key.Kind != yaml.ScalarNode || key.Tag != "!!str" || seen[key.Value] {
				return safePath(childPath), false
			}
			seen[key.Value] = true
			if failed, ok := safeNode(key, depth+1, count, path); !ok {
				return failed, false
			}
			if failed, ok := safeNode(n.Content[i+1], depth+1, count, childPath); !ok {
				return failed, false
			}
		}
		return "", true
	}
	for _, child := range n.Content {
		if failed, ok := safeNode(child, depth+1, count, path); !ok {
			return failed, false
		}
	}
	return "", true
}

var sensitiveKey = regexp.MustCompile(`(?i)(^|[_-])(token|password|secret|credential|api[_-]?key|private[_-]?key)($|[_-])`)
var sensitiveValue = regexp.MustCompile(`(?i)(gh[pousr]_[a-z0-9]{10,}|github_pat_[a-z0-9_]{10,}|sk-(proj-)?[a-z0-9_-]{10,}|bearer\s+\S+|-----begin [a-z ]*private key-----|secret[-_ ]?sentinel)`)

func containsSensitive(value any) bool {
	switch v := value.(type) {
	case map[string]any:
		for k, child := range v {
			if sensitiveKey.MatchString(k) || containsSensitive(child) {
				return true
			}
		}
	case []any:
		for _, child := range v {
			if containsSensitive(child) {
				return true
			}
		}
	case string:
		if sensitiveValue.MatchString(v) {
			return true
		}
		if u, err := url.Parse(v); err == nil {
			if u.User != nil {
				return true
			}
			for key := range u.Query() {
				if sensitiveKey.MatchString(key) {
					return true
				}
			}
		}
	}
	return false
}

func validateShape(value map[string]any, partial bool) []Diagnostic {
	s, err := schema(partial)
	if err != nil {
		return []Diagnostic{diag("CONFIG_SCHEMA_ERROR", "$", "Configuration schema is unavailable.")}
	}
	if err = s.Validate(value); err == nil {
		return nil
	}
	path := "$"
	var validation *jsonschema.ValidationError
	if errors.As(err, &validation) {
		for len(validation.Causes) > 0 {
			validation = validation.Causes[0]
		}
		path = safePath(validation.InstanceLocation)
	}
	return []Diagnostic{diag("CONFIG_INVALID", path, "Configuration does not match the supported schema.")}
}

var knownPathSegments = map[string]bool{
	"schema_version": true, "workspace": true, "id": true, "name": true, "timezone": true,
	"source": true, "provider": true, "host": true, "owner": true, "type": true, "login": true,
	"repositories": true, "include": true, "exclude": true, "projects": true, "owner_type": true, "number": true, "required": true,
	"project_contexts": true, "project_numbers": true, "default_brand": true, "mapping": true, "default_project_fields": true,
	"project_overrides": true, "fields": true, "statuses": true, "backlog": true, "active": true, "review": true, "completed": true, "cancelled": true,
	"analytics": true, "effort": true, "internal_unit": true, "display_unit": true, "branding": true, "default_profile": true, "profiles": true,
	"security": true, "allow_external_paths": true, "allow_remote_assets": true, "include_private_comments": true, "disclosure": true, "require_external_approval": true, "audiences": true, "internal": true, "client": true, "public": true, "query": true, "collect": true, "agent_context": true, "export": true, "external_publication": true, "allowed": true, "private_repositories": true, "summary": true, "standard": true, "full": true,
	"collection": true, "issues": true, "pull_requests": true, "comments": true, "status": true, "priority": true, "story_points": true, "storage": true, "busy_timeout": true,
	"estimated_hours": true, "allocated_hours": true, "actual_hours": true, "remaining_hours": true, "start_date": true, "target_date": true,
	"actual_start": true, "actual_end": true, "iteration": true, "progress": true,
}
var safeIndex = regexp.MustCompile(`^[0-9]{1,5}$`)

func safePath(parts []string) string {
	path := "$"
	for _, part := range parts {
		if safeIndex.MatchString(part) {
			continue
		}
		if !knownPathSegments[part] {
			return "$"
		}
		path += "." + part
	}
	return path
}

func merge(dst, src map[string]any) {
	for key, value := range src {
		if sm, ok := value.(map[string]any); ok {
			if dm, ok := dst[key].(map[string]any); ok {
				merge(dm, sm)
				continue
			}
		}
		dst[key] = cloneValue(value)
	}
}

func cloneValue(value any) any {
	switch v := value.(type) {
	case map[string]any:
		result := map[string]any{}
		for key, child := range v {
			result[key] = cloneValue(child)
		}
		return result
	case []any:
		result := make([]any, len(v))
		for i, child := range v {
			result[i] = cloneValue(child)
		}
		return result
	default:
		return value
	}
}

func environment(vars map[string]string) (map[string]any, []Diagnostic) {
	result := map[string]any{}
	set := func(section, key string, value any) {
		m, _ := result[section].(map[string]any)
		if m == nil {
			m = map[string]any{}
			result[section] = m
		}
		m[key] = value
	}
	if value, ok := vars["REPORTGEN_WORKSPACE_NAME"]; ok {
		set("workspace", "name", value)
	}
	if value, ok := vars["REPORTGEN_SOURCE_HOST"]; ok {
		set("source", "host", value)
	}
	for env, key := range map[string]string{"REPORTGEN_ALLOW_EXTERNAL_PATHS": "allow_external_paths", "REPORTGEN_ALLOW_REMOTE_ASSETS": "allow_remote_assets", "REPORTGEN_INCLUDE_PRIVATE_COMMENTS": "include_private_comments"} {
		if value, ok := vars[env]; ok {
			b, err := strconv.ParseBool(value)
			if err != nil {
				return nil, []Diagnostic{diag("CONFIG_INVALID", "$.security."+key, "Environment setting must be a boolean.")}
			}
			set("security", key, b)
		}
	}
	return result, nil
}

func validatePolicy(global, effective map[string]any) []Diagnostic {
	policy, _ := global["security"].(map[string]any)
	security, _ := effective["security"].(map[string]any)
	for _, key := range []string{"allow_external_paths", "allow_remote_assets", "include_private_comments"} {
		if value, ok := policy[key].(bool); ok && !value && security[key] == true {
			return []Diagnostic{diag("POLICY_DENIED", "$.security."+key, "A configured security restriction cannot be weakened.")}
		}
	}
	collectionPolicy, _ := global["collection"].(map[string]any)
	collection, _ := effective["collection"].(map[string]any)
	if allowed, ok := collectionPolicy["include_issue_bodies"].(bool); ok && !allowed && collection["include_issue_bodies"] == true {
		return []Diagnostic{diag("POLICY_DENIED", "$.collection.include_issue_bodies", "A configured collection restriction cannot be weakened.")}
	}
	return nil
}

func validateSemantics(c map[string]any) []Diagnostic {
	obj := func(v any) map[string]any { m, _ := v.(map[string]any); return m }
	str := func(v any) string { s, _ := v.(string); return s }
	items := func(v any) []any { a, _ := v.([]any); return a }
	if value := str(obj(c["storage"])["busy_timeout"]); value != "" {
		if duration, err := time.ParseDuration(value); err != nil || duration < 0 || duration > time.Minute || duration%time.Millisecond != 0 {
			return []Diagnostic{diag("CONFIG_INVALID", "$.storage.busy_timeout", "Busy timeout must be a whole number of milliseconds between zero and one minute.")}
		}
	}
	if tz := str(obj(c["workspace"])["timezone"]); tz != "" {
		if _, err := time.LoadLocation(tz); err != nil {
			return []Diagnostic{diag("CONFIG_INVALID", "$.workspace.timezone", "Timezone is not available.")}
		}
	}
	source := obj(c["source"])
	host := str(source["host"])
	if !validHost(host) {
		return []Diagnostic{diag("CONFIG_INVALID", "$.source.host", "Host must be a hostname without credentials or a URL.")}
	}
	include := map[string]bool{}
	repositories := obj(source["repositories"])
	for _, v := range items(repositories["include"]) {
		include[str(v)] = true
	}
	for _, v := range items(repositories["exclude"]) {
		if include[str(v)] {
			return []Diagnostic{diag("CONFIG_INVALID", "$.source.repositories", "A repository pattern cannot be both included and excluded.")}
		}
	}
	projects := map[string]bool{}
	numbers := map[string]int{}
	for _, item := range items(source["projects"]) {
		p := obj(item)
		number := fmt.Sprint(p["number"])
		key := strings.ToLower(str(p["owner"])) + "/" + number
		if projects[key] {
			return []Diagnostic{diag("CONFIG_INVALID", "$.source.projects", "Project references must be unique.")}
		}
		projects[key] = true
		numbers[number]++
	}
	brands := map[string]bool{}
	for _, b := range items(obj(c["branding"])["profiles"]) {
		brands[str(b)] = true
	}
	if brand := str(obj(c["branding"])["default_profile"]); brand != "" && !brands[brand] {
		return []Diagnostic{diag("CONFIG_INVALID", "$.branding.default_profile", "Brand profile is not declared.")}
	}
	contexts := map[string]bool{}
	for _, item := range items(c["project_contexts"]) {
		ctx := obj(item)
		id := str(ctx["id"])
		if contexts[id] {
			return []Diagnostic{diag("CONFIG_INVALID", "$.project_contexts", "Context IDs must be unique.")}
		}
		contexts[id] = true
		if b := str(ctx["default_brand"]); b != "" && !brands[b] {
			return []Diagnostic{diag("CONFIG_INVALID", "$.project_contexts.default_brand", "Brand profile is not declared.")}
		}
		for _, number := range items(ctx["project_numbers"]) {
			if numbers[fmt.Sprint(number)] != 1 {
				return []Diagnostic{diag("CONFIG_INVALID", "$.project_contexts.project_numbers", "Project reference must identify one declared project.")}
			}
		}
	}
	mapping := obj(c["mapping"])
	overrides := map[string]bool{}
	for _, item := range items(mapping["project_overrides"]) {
		p := obj(item)
		key := strings.ToLower(str(p["owner"])) + "/" + fmt.Sprint(p["number"])
		if !projects[key] || overrides[key] {
			return []Diagnostic{diag("CONFIG_INVALID", "$.mapping.project_overrides", "Project overrides must be unique and reference declared projects.")}
		}
		overrides[key] = true
	}
	seen := map[string]bool{}
	statuses := obj(mapping["statuses"])
	for _, category := range []string{"backlog", "active", "review", "completed", "cancelled"} {
		for _, v := range items(statuses[category]) {
			value := strings.ToLower(strings.TrimSpace(str(v)))
			if value == "" || seen[value] {
				return []Diagnostic{diag("CONFIG_INVALID", "$.mapping.statuses", "Status mappings must be nonempty and unambiguous.")}
			}
			seen[value] = true
		}
	}
	return nil
}

var hostLabel = regexp.MustCompile(`(?i)^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)

func validHost(host string) bool {
	if len(host) == 0 || len(host) > 253 {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if !hostLabel.MatchString(label) {
			return false
		}
	}
	return true
}

// FieldSelector resolves a Project override before the default selector. When
// both ID and name are configured, ID is the stable preferred identifier.
func FieldSelector(c map[string]any, owner string, number int, field string) (kind, value string, ok bool) {
	obj := func(v any) map[string]any { m, _ := v.(map[string]any); return m }
	mapping := obj(c["mapping"])
	selector := obj(obj(mapping["default_project_fields"])[field])
	if overrides, ok := mapping["project_overrides"].([]any); ok {
		for _, v := range overrides {
			project := obj(v)
			if strings.EqualFold(fmt.Sprint(project["owner"]), owner) && fmt.Sprint(project["number"]) == strconv.Itoa(number) {
				if selected := obj(obj(project["fields"])[field]); selected != nil {
					selector = selected
				}
				break
			}
		}
	}
	if id, ok := selector["id"].(string); ok && id != "" {
		return "id", id, true
	}
	if name, ok := selector["name"].(string); ok && name != "" {
		return "name", name, true
	}
	return "", "", false
}
