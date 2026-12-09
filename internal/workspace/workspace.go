package workspace

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/agentiswho/reportgen/internal/config"
	"go.yaml.in/yaml/v3"
)

const schemaVersion = 3
const manifestVersion = 1
const applicationID = 1380405319

// Principal must originate from a trusted authentication service. The CLI
// currently has no verified principal provider and leaves it unavailable.
type Principal struct{ Host, ID string }

type Options struct {
	Path                   string
	Owner, OwnerType, Host string
	Repositories           []string
	Projects               []int
	Principal              *Principal
	ExpectedWorkspaceID    string
	afterStage             func() error
}

type Info struct {
	WorkspaceID           string `json:"workspace_id"`
	DatabaseSchemaVersion int    `json:"database_schema_version"`
	CreatedAt             string `json:"created_at"`
	Host                  string `json:"host"`
	Owner                 string `json:"owner"`
	PrincipalStatus       string `json:"principal_status"`
	Repositories          *int   `json:"repositories"`
	Projects              *int   `json:"projects"`
}

type projectScope struct {
	Owner, OwnerType string
	Number           string
	Required         bool
}
type sourceScope struct {
	WorkspaceConfigID      string
	Host, Owner, OwnerType string
	Include, Exclude       []string
	Projects               []projectScope
}

type manifest struct {
	FormatVersion int    `json:"format_version"`
	WorkspaceID   string `json:"workspace_id"`
	ScopeDigest   string `json:"scope_digest"`
}

var migrations = []migration{{version: 1, apply: func(ctx context.Context, tx *sql.Tx) error {
	for _, statement := range []string{
		"PRAGMA application_id = 1380405319",
		"CREATE TABLE workspace (slot INTEGER PRIMARY KEY CHECK(slot=1), id TEXT NOT NULL UNIQUE, created_at TEXT NOT NULL)",
		"CREATE TABLE source_scope (workspace_id TEXT PRIMARY KEY REFERENCES workspace(id), scope_json TEXT NOT NULL, principal_id TEXT)",
	} {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	return nil
}}, issueMigration(), repositoryMigration()}

// Initialize stages a new workspace without replacing an existing config or
// workspace. A nil principal means authentication is not yet available.
func Initialize(ctx context.Context, opts Options) (Info, error) {
	root, abs, err := openRoot(opts.Path, true)
	if err != nil {
		return Info{}, err
	}
	defer root.Close()
	lock, err := acquireInitLock(root)
	if err != nil {
		return Info{}, err
	}
	defer func() { unlockFile(lock); lock.Close() }()
	if existing, err := root.Lstat(".reportgen"); err == nil {
		if existing.Mode()&os.ModeSymlink != 0 {
			return Info{}, failure("PATH_NOT_ALLOWED")
		}
		return Info{}, failure("WORKSPACE_EXISTS")
	} else if !errors.Is(err, os.ErrNotExist) {
		return Info{}, failure("WORKSPACE_ERROR")
	}

	data, exists, err := readConfig(root)
	if err != nil {
		return Info{}, err
	}
	if !exists {
		data, err = initialConfig(opts)
		if err != nil {
			return Info{}, err
		}
	}
	result, err := loadConfig(abs, data)
	if err != nil {
		return Info{}, err
	}
	scope, timeout, err := makeScope(result.Config)
	if err != nil {
		return Info{}, err
	}
	if exists && !matchesFlags(scope, opts) {
		return Info{}, failure("WORKSPACE_CONFIG_CONFLICT")
	}
	principal, err := principalID(scope.Host, opts.Principal)
	if err != nil {
		return Info{}, err
	}
	id, err := randomID()
	if err != nil {
		return Info{}, err
	}
	stageID, err := randomID()
	if err != nil {
		return Info{}, err
	}
	stageName := ".reportgen-stage-" + stageID
	if err := root.Mkdir(stageName, 0o700); err != nil {
		return Info{}, failure("WORKSPACE_ERROR")
	}
	stage, err := childRoot(root, stageName)
	if err != nil {
		return Info{}, err
	}
	defer stage.Close()
	if err := stage.Mkdir("store", 0o700); err != nil {
		return Info{}, failure("WORKSPACE_ERROR")
	}
	store, err := childRoot(stage, "store")
	if err != nil {
		return Info{}, err
	}
	defer store.Close()
	f, err := openFileAt(store, databaseName, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600, true)
	if err != nil {
		return Info{}, failure("DATABASE_ERROR")
	}
	if err := f.Close(); err != nil {
		return Info{}, failure("DATABASE_ERROR")
	}
	db, err := openDatabase(ctx, store, false, timeout)
	if err != nil {
		return Info{}, err
	}
	if err := migrate(ctx, db.db, migrations); err != nil {
		db.Close()
		return Info{}, err
	}
	scopeJSON, err := json.Marshal(scope)
	if err != nil {
		db.Close()
		return Info{}, failure("WORKSPACE_ERROR")
	}
	created := time.Now().UTC().Format(time.RFC3339Nano)
	tx, err := db.db.BeginTx(ctx, nil)
	if err != nil {
		db.Close()
		return Info{}, sqliteError(err)
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO workspace (slot,id,created_at) VALUES (1,?,?)", id, created); err == nil {
		_, err = tx.ExecContext(ctx, "INSERT INTO source_scope (workspace_id,scope_json,principal_id) VALUES (?,?,?)", id, string(scopeJSON), principal)
	}
	if err != nil {
		tx.Rollback()
		db.Close()
		return Info{}, sqliteError(err)
	}
	if err := tx.Commit(); err != nil {
		db.Close()
		return Info{}, sqliteError(err)
	}
	if err := db.Close(); err != nil {
		return Info{}, failure("DATABASE_ERROR")
	}
	if err := syncDir(store); err != nil {
		return Info{}, err
	}
	if err := writeManifest(stage, id, scopeJSON); err != nil {
		return Info{}, err
	}
	if opts.afterStage != nil {
		if err := opts.afterStage(); err != nil {
			return Info{}, failure("WORKSPACE_ERROR")
		}
	}
	if !exists {
		pending, err := newConfigTemp(stage)
		if err != nil {
			return Info{}, failure("WORKSPACE_ERROR")
		}
		if _, err = pending.Write(data); err == nil {
			err = pending.Sync()
		}
		if err != nil {
			pending.Close()
			return Info{}, failure("WORKSPACE_ERROR")
		}
		if err := linkConfig(root, pending); err != nil {
			pending.Close()
			return Info{}, err
		}
		if err := pending.Close(); err != nil {
			return Info{}, failure("WORKSPACE_ERROR")
		}
	}
	if err := syncDir(stage); err != nil {
		return Info{}, err
	}
	if err := installNoReplace(root, stageName); err != nil {
		return Info{}, err
	}
	status := "unavailable"
	if principal != nil {
		status = "verified"
	}
	return info(id, created, status), nil
}

// Show reads a workspace without using GitHub. An observed principal, when
// supplied by a trusted caller, must match the persisted binding.
func Show(ctx context.Context, opts Options) (Info, error) {
	return showVersion(ctx, opts, schemaVersion)
}

func showVersion(ctx context.Context, opts Options, expectedVersion int) (Info, error) {
	return inspectVersion(ctx, opts, expectedVersion, true)
}

// Inspect checks workspace state without recovering journals or changing files.
func Inspect(ctx context.Context, opts Options) (Info, error) {
	return inspectVersion(ctx, opts, schemaVersion, false)
}

func inspectVersion(ctx context.Context, opts Options, expectedVersion int, recover bool) (Info, error) {
	root, abs, err := openRoot(opts.Path, false)
	if err != nil {
		return Info{}, err
	}
	defer root.Close()
	data, exists, err := readConfig(root)
	if err != nil {
		return Info{}, err
	}
	if !exists {
		return Info{}, failure("WORKSPACE_NOT_FOUND")
	}
	result, err := loadConfig(abs, data)
	if err != nil {
		return Info{}, err
	}
	scope, timeout, err := makeScope(result.Config)
	if err != nil {
		return Info{}, err
	}
	if !matchesFlags(scope, opts) {
		return Info{}, failure("WORKSPACE_CONFIG_CONFLICT")
	}
	observed, err := principalID(scope.Host, opts.Principal)
	if err != nil {
		return Info{}, err
	}
	workspaceRoot, err := childRoot(root, ".reportgen")
	if err != nil {
		return Info{}, err
	}
	defer workspaceRoot.Close()
	metadata, err := readManifest(workspaceRoot, scope)
	if err != nil {
		return Info{}, err
	}
	store, err := childRoot(workspaceRoot, "store")
	if err != nil {
		return Info{}, err
	}
	defer store.Close()
	if recover {
		if err := recoverDatabase(ctx, store, timeout); err != nil {
			return Info{}, err
		}
	} else if entry, err := store.Lstat(databaseName + "-journal"); err == nil {
		if entry.Mode()&os.ModeSymlink != 0 {
			return Info{}, failure("PATH_NOT_ALLOWED")
		}
		busy, err := journalWriterBusy(store)
		if err != nil {
			return Info{}, err
		}
		if busy {
			return Info{}, failure("WORKSPACE_BUSY")
		}
		return Info{}, failure("DATABASE_RECOVERY_REQUIRED")
	} else if !errors.Is(err, os.ErrNotExist) {
		return Info{}, failure("DATABASE_ERROR")
	}
	db, err := openDatabase(ctx, store, true, timeout)
	if err != nil {
		return Info{}, err
	}
	defer db.Close()
	var application, version int
	if err := db.db.QueryRowContext(ctx, "PRAGMA application_id").Scan(&application); err != nil || application != applicationID {
		return Info{}, failure("DATABASE_ERROR")
	}
	if err := db.db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return Info{}, failure("DATABASE_ERROR")
	}
	if version < expectedVersion {
		return Info{}, failure("MIGRATION_REQUIRED")
	}
	if version > expectedVersion {
		return Info{}, failure("MIGRATION_UNSUPPORTED")
	}
	var id, created, storedScope string
	var storedPrincipal sql.NullString
	err = db.db.QueryRowContext(ctx, "SELECT w.id,w.created_at,s.scope_json,s.principal_id FROM workspace w JOIN source_scope s ON s.workspace_id=w.id").Scan(&id, &created, &storedScope, &storedPrincipal)
	if err != nil {
		return Info{}, failure("DATABASE_ERROR")
	}
	if bytes, err := hex.DecodeString(id); err != nil || len(bytes) != 16 {
		return Info{}, failure("DATABASE_ERROR")
	}
	if _, err := time.Parse(time.RFC3339Nano, created); err != nil {
		return Info{}, failure("DATABASE_ERROR")
	}
	if id != metadata.WorkspaceID {
		return Info{}, failure("WORKSPACE_ID_MISMATCH")
	}
	expected, err := json.Marshal(scope)
	if err != nil || storedScope != string(expected) {
		return Info{}, failure("WORKSPACE_SCOPE_MISMATCH")
	}
	status := "unavailable"
	if storedPrincipal.Valid {
		status = "unverified"
	}
	if observed != nil {
		if !storedPrincipal.Valid {
			return Info{}, failure("WORKSPACE_PRINCIPAL_UNBOUND")
		}
		if storedPrincipal.String != *observed {
			return Info{}, failure("WORKSPACE_PRINCIPAL_MISMATCH")
		}
		status = "verified"
	}
	resultInfo := info(id, created, status)
	resultInfo.DatabaseSchemaVersion = version
	return resultInfo, nil
}

// Configuration reads the effective workspace configuration without mutation.
func Configuration(opts Options) (config.Result, error) {
	root, abs, err := openRoot(opts.Path, false)
	if err != nil {
		return config.Result{}, err
	}
	defer root.Close()
	data, exists, err := readConfig(root)
	if err != nil {
		return config.Result{}, err
	}
	if !exists {
		return config.Result{}, failure("WORKSPACE_NOT_FOUND")
	}
	return loadConfig(abs, data)
}

// BindPrincipal binds an unbound workspace once a trusted authentication
// service has verified the principal. It never replaces a different binding.
func BindPrincipal(ctx context.Context, opts Options) error {
	if opts.Principal == nil {
		return failure("WORKSPACE_PRINCIPAL_UNBOUND")
	}
	root, abs, err := openRoot(opts.Path, false)
	if err != nil {
		return err
	}
	defer root.Close()
	data, exists, err := readConfig(root)
	if err != nil {
		return err
	}
	if !exists {
		return failure("WORKSPACE_NOT_FOUND")
	}
	result, err := loadConfig(abs, data)
	if err != nil {
		return err
	}
	scope, timeout, err := makeScope(result.Config)
	if err != nil {
		return err
	}
	if !matchesFlags(scope, opts) {
		return failure("WORKSPACE_CONFIG_CONFLICT")
	}
	observed, err := principalID(scope.Host, opts.Principal)
	if err != nil {
		return err
	}
	workspaceRoot, err := childRoot(root, ".reportgen")
	if err != nil {
		return err
	}
	defer workspaceRoot.Close()
	metadata, err := readManifest(workspaceRoot, scope)
	if err != nil {
		return err
	}
	store, err := childRoot(workspaceRoot, "store")
	if err != nil {
		return err
	}
	defer store.Close()
	db, err := openDatabase(ctx, store, false, timeout)
	if err != nil {
		return err
	}
	defer db.Close()
	var application, version int
	if err := db.db.QueryRowContext(ctx, "PRAGMA application_id").Scan(&application); err != nil || application != applicationID {
		return failure("DATABASE_ERROR")
	}
	if err := db.db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil || version != schemaVersion {
		return failure("MIGRATION_UNSUPPORTED")
	}
	tx, err := db.db.BeginTx(ctx, nil)
	if err != nil {
		return sqliteError(err)
	}
	defer tx.Rollback()
	var id, storedScope string
	var storedPrincipal sql.NullString
	if err := tx.QueryRowContext(ctx, "SELECT w.id,s.scope_json,s.principal_id FROM workspace w JOIN source_scope s ON s.workspace_id=w.id").Scan(&id, &storedScope, &storedPrincipal); err != nil {
		return failure("DATABASE_ERROR")
	}
	if id != metadata.WorkspaceID {
		return failure("WORKSPACE_ID_MISMATCH")
	}
	expected, err := json.Marshal(scope)
	if err != nil || storedScope != string(expected) {
		return failure("WORKSPACE_SCOPE_MISMATCH")
	}
	if storedPrincipal.Valid && storedPrincipal.String != *observed {
		return failure("WORKSPACE_PRINCIPAL_MISMATCH")
	}
	if !storedPrincipal.Valid {
		result, err := tx.ExecContext(ctx, "UPDATE source_scope SET principal_id=? WHERE principal_id IS NULL", *observed)
		if err != nil {
			return sqliteError(err)
		}
		if n, err := result.RowsAffected(); err != nil || n != 1 {
			return failure("DATABASE_ERROR")
		}
	}
	if err := tx.Commit(); err != nil {
		return sqliteError(err)
	}
	return nil
}

func writeManifest(stage *os.Root, id string, scopeJSON []byte) error {
	digest := sha256.Sum256(scopeJSON)
	value := manifest{FormatVersion: manifestVersion, WorkspaceID: id, ScopeDigest: hex.EncodeToString(digest[:])}
	data, err := json.Marshal(value)
	if err != nil {
		return failure("WORKSPACE_ERROR")
	}
	f, err := openFileAt(stage, "identity.json", os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600, true)
	if err != nil {
		return failure("WORKSPACE_ERROR")
	}
	defer f.Close()
	if _, err := f.Write(data); err != nil {
		return failure("WORKSPACE_ERROR")
	}
	if err := f.Sync(); err != nil {
		return failure("WORKSPACE_ERROR")
	}
	return nil
}

func readManifest(root *os.Root, scope sourceScope) (manifest, error) {
	f, err := openFileAt(root, "identity.json", os.O_RDONLY, 0, true)
	if err != nil {
		return manifest{}, failure("WORKSPACE_INCOMPLETE")
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 4097))
	if err != nil || len(data) > 4096 {
		return manifest{}, failure("WORKSPACE_INCOMPLETE")
	}
	decoder := json.NewDecoder(strings.NewReader(string(data)))
	decoder.DisallowUnknownFields()
	var result manifest
	if err := decoder.Decode(&result); err != nil {
		return manifest{}, failure("WORKSPACE_INCOMPLETE")
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return manifest{}, failure("WORKSPACE_INCOMPLETE")
	}
	id, err := hex.DecodeString(result.WorkspaceID)
	if err != nil || len(id) != 16 || result.FormatVersion != manifestVersion {
		return manifest{}, failure("WORKSPACE_INCOMPLETE")
	}
	scopeJSON, err := json.Marshal(scope)
	if err != nil {
		return manifest{}, failure("WORKSPACE_ERROR")
	}
	digest := sha256.Sum256(scopeJSON)
	if result.ScopeDigest != hex.EncodeToString(digest[:]) {
		return manifest{}, failure("WORKSPACE_SCOPE_MISMATCH")
	}
	return result, nil
}

func info(id, created, status string) Info {
	return Info{WorkspaceID: id, DatabaseSchemaVersion: schemaVersion, CreatedAt: created, Host: "[REDACTED]", Owner: "[REDACTED]", PrincipalStatus: status}
}

func readConfig(root *os.Root) ([]byte, bool, error) {
	f, err := openFileAt(root, "reportgen.yaml", os.O_RDONLY, 0, false)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, failure("PATH_NOT_ALLOWED")
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, (1<<20)+1))
	if err != nil || len(data) > 1<<20 {
		return nil, false, failure("CONFIG_INVALID")
	}
	return data, true, nil
}

func loadConfig(abs string, data []byte) (config.Result, error) {
	if selected, ok := os.LookupEnv("REPORTGEN_CONFIG"); ok {
		path, err := filepath.Abs(selected)
		if err != nil || path != filepath.Join(abs, "reportgen.yaml") {
			return config.Result{}, failure("PATH_NOT_ALLOWED")
		}
	}
	global := ""
	if dir, err := os.UserConfigDir(); err == nil {
		global = filepath.Join(dir, "reportgen", "reportgen.yaml")
	}
	env := map[string]string{}
	for _, key := range []string{"REPORTGEN_WORKSPACE_NAME", "REPORTGEN_SOURCE_HOST", "REPORTGEN_ALLOW_EXTERNAL_PATHS", "REPORTGEN_ALLOW_REMOTE_ASSETS", "REPORTGEN_INCLUDE_PRIVATE_COMMENTS"} {
		if value, ok := os.LookupEnv(key); ok {
			env[key] = value
		}
	}
	result := config.Load(config.Options{GlobalPath: global, WorkspaceData: data, WorkspaceDataSet: true, Environment: env})
	if !result.Valid {
		return config.Result{}, failure("CONFIG_INVALID")
	}
	return result, nil
}

func initialConfig(opts Options) ([]byte, error) {
	if opts.Owner == "" || (opts.OwnerType != "user" && opts.OwnerType != "organization") {
		return nil, failure("CONFIG_INVALID")
	}
	host := opts.Host
	if host == "" {
		host = "github.com"
	}
	projects := make([]map[string]any, 0, len(opts.Projects))
	for _, number := range opts.Projects {
		projects = append(projects, map[string]any{"owner": opts.Owner, "owner_type": opts.OwnerType, "number": number})
	}
	data := map[string]any{"schema_version": 1, "workspace": map[string]any{"name": opts.Owner}, "source": map[string]any{"provider": "github", "host": host, "owner": map[string]any{"type": opts.OwnerType, "login": opts.Owner}, "repositories": map[string]any{"include": opts.Repositories}, "projects": projects}}
	if opts.Repositories == nil {
		data["source"].(map[string]any)["repositories"] = map[string]any{"include": []string{}}
	}
	encoded, err := yaml.Marshal(data)
	if err != nil {
		return nil, failure("CONFIG_INVALID")
	}
	return encoded, nil
}

func makeScope(c map[string]any) (sourceScope, time.Duration, error) {
	obj := func(v any) map[string]any { m, _ := v.(map[string]any); return m }
	str := func(v any) string { s, _ := v.(string); return s }
	items := func(v any) []any { a, _ := v.([]any); return a }
	source := obj(c["source"])
	owner := obj(source["owner"])
	repositories := obj(source["repositories"])
	scope := sourceScope{WorkspaceConfigID: str(obj(c["workspace"])["id"]), Host: strings.ToLower(str(source["host"])), Owner: strings.ToLower(str(owner["login"])), OwnerType: str(owner["type"]), Include: []string{}, Exclude: []string{}, Projects: []projectScope{}}
	if scope.Host == "" || scope.Owner == "" || scope.OwnerType == "" {
		return sourceScope{}, 0, failure("CONFIG_INVALID")
	}
	for _, v := range items(repositories["include"]) {
		scope.Include = append(scope.Include, strings.ToLower(str(v)))
	}
	for _, v := range items(repositories["exclude"]) {
		scope.Exclude = append(scope.Exclude, strings.ToLower(str(v)))
	}
	sort.Strings(scope.Include)
	sort.Strings(scope.Exclude)
	for _, v := range items(source["projects"]) {
		p := obj(v)
		required, _ := p["required"].(bool)
		scope.Projects = append(scope.Projects, projectScope{Owner: strings.ToLower(str(p["owner"])), OwnerType: str(p["owner_type"]), Number: p["number"].(json.Number).String(), Required: required})
	}
	sort.Slice(scope.Projects, func(i, j int) bool {
		a, _ := json.Marshal(scope.Projects[i])
		b, _ := json.Marshal(scope.Projects[j])
		return string(a) < string(b)
	})
	timeout, err := time.ParseDuration(str(obj(c["storage"])["busy_timeout"]))
	if err != nil {
		return sourceScope{}, 0, failure("CONFIG_INVALID")
	}
	return scope, timeout, nil
}

func matchesFlags(scope sourceScope, opts Options) bool {
	if opts.Owner != "" && !strings.EqualFold(opts.Owner, scope.Owner) {
		return false
	}
	if opts.OwnerType != "" && opts.OwnerType != scope.OwnerType {
		return false
	}
	if opts.Host != "" && !strings.EqualFold(opts.Host, scope.Host) {
		return false
	}
	if len(opts.Repositories) > 0 {
		want := append([]string(nil), opts.Repositories...)
		for i := range want {
			want[i] = strings.ToLower(want[i])
		}
		sort.Strings(want)
		if strings.Join(want, "\x00") != strings.Join(scope.Include, "\x00") {
			return false
		}
	}
	if len(opts.Projects) > 0 {
		if len(opts.Projects) != len(scope.Projects) {
			return false
		}
		for _, n := range opts.Projects {
			found := false
			for _, p := range scope.Projects {
				if p.Owner == scope.Owner && p.OwnerType == scope.OwnerType && p.Number == strconv.Itoa(n) {
					found = true
					break
				}
			}
			if !found {
				return false
			}
		}
	}
	return true
}

func principalID(host string, principal *Principal) (*string, error) {
	if principal == nil {
		return nil, nil
	}
	id, err := strconv.ParseUint(principal.ID, 10, 64)
	if err != nil || id == 0 || !strings.EqualFold(principal.Host, host) {
		return nil, failure("WORKSPACE_PRINCIPAL_MISMATCH")
	}
	value := strconv.FormatUint(id, 10)
	return &value, nil
}
