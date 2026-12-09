//go:build linux

package workspace

import (
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"os"
)

// Backup creates a consistent local snapshot without overwriting an existing
// file. Destructive restore and migration remain unavailable.
func Backup(ctx context.Context, opts Options) (string, error) {
	root, abs, err := openRoot(opts.Path, false)
	if err != nil {
		return "", err
	}
	defer root.Close()
	data, exists, err := readConfig(root)
	if err != nil {
		return "", err
	}
	if !exists {
		return "", failure("WORKSPACE_NOT_FOUND")
	}
	result, err := loadConfig(abs, data)
	if err != nil {
		return "", err
	}
	if disclosureConfigured(result) {
		return "", failure("DISCLOSURE_ENFORCEMENT_UNAVAILABLE")
	}
	scope, timeout, err := makeScope(result.Config)
	if err != nil {
		return "", err
	}
	if !matchesFlags(scope, opts) {
		return "", failure("WORKSPACE_CONFIG_CONFLICT")
	}
	observed, err := principalID(scope.Host, opts.Principal)
	if err != nil {
		return "", err
	}
	workspaceRoot, err := childRoot(root, ".reportgen")
	if err != nil {
		return "", err
	}
	defer workspaceRoot.Close()
	metadata, err := readManifest(workspaceRoot, scope)
	if err != nil {
		return "", err
	}
	store, err := childRoot(workspaceRoot, "store")
	if err != nil {
		return "", err
	}
	defer store.Close()
	db, err := openDatabase(ctx, store, false, timeout)
	if err != nil {
		return "", err
	}
	defer db.Close()
	conn, err := db.db.Conn(ctx)
	if err != nil {
		return "", sqliteError(err)
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, "BEGIN EXCLUSIVE"); err != nil {
		return "", sqliteError(err)
	}
	defer conn.ExecContext(context.Background(), "ROLLBACK")
	var application, version int
	if err := conn.QueryRowContext(ctx, "PRAGMA application_id").Scan(&application); err != nil || application != applicationID {
		return "", failure("DATABASE_ERROR")
	}
	if err := conn.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil || version < 1 || version > schemaVersion {
		return "", failure("MIGRATION_UNSUPPORTED")
	}
	var id, storedScope string
	var storedPrincipal sql.NullString
	if err := conn.QueryRowContext(ctx, "SELECT w.id,s.scope_json,s.principal_id FROM workspace w JOIN source_scope s ON s.workspace_id=w.id").Scan(&id, &storedScope, &storedPrincipal); err != nil {
		return "", failure("DATABASE_ERROR")
	}
	if id != metadata.WorkspaceID {
		return "", failure("WORKSPACE_ID_MISMATCH")
	}
	expected, err := json.Marshal(scope)
	if err != nil || storedScope != string(expected) {
		return "", failure("WORKSPACE_SCOPE_MISMATCH")
	}
	if observed != nil {
		if !storedPrincipal.Valid {
			return "", failure("WORKSPACE_PRINCIPAL_UNBOUND")
		}
		if storedPrincipal.String != *observed {
			return "", failure("WORKSPACE_PRINCIPAL_MISMATCH")
		}
	}
	return copyBackup(workspaceRoot, store, db)
}

// copyBackup requires a transaction holding at least a SQLite reserved lock.
func copyBackup(workspaceRoot, store *os.Root, db *database) (string, error) {
	source, err := openFileAt(store, databaseName, os.O_RDONLY, 0, true)
	if err != nil {
		return "", failure("PATH_NOT_ALLOWED")
	}
	defer source.Close()
	if err := db.storage.check(databaseName, source); err != nil {
		return "", failure("PATH_NOT_ALLOWED")
	}
	if err := workspaceRoot.Mkdir("backups", 0o700); err != nil && !os.IsExist(err) {
		return "", failure("WORKSPACE_ERROR")
	}
	backups, err := childRoot(workspaceRoot, "backups")
	if err != nil {
		return "", err
	}
	defer backups.Close()
	target, err := newConfigTemp(backups)
	if err != nil {
		return "", err
	}
	defer target.Close()
	if _, err := io.Copy(target, source); err != nil {
		return "", failure("DATABASE_ERROR")
	}
	if err := target.Sync(); err != nil {
		return "", failure("DATABASE_ERROR")
	}
	if err := db.storage.check(databaseName, source); err != nil {
		return "", failure("PATH_NOT_ALLOWED")
	}
	backupID, err := randomID()
	if err != nil {
		return "", err
	}
	name := "backup-" + backupID + ".db"
	if err := linkAnonymous(backups, target, name); err != nil {
		return "", err
	}
	return name, nil
}
