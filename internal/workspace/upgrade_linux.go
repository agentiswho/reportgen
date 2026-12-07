//go:build linux

package workspace

import (
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"time"
)

// Upgrade applies supported non-destructive migrations after taking a backup.
func Upgrade(ctx context.Context, opts Options) (Info, error) {
	return upgradeWith(ctx, opts, migrations)
}

func upgradeWith(ctx context.Context, opts Options, plan []migration) (Info, error) {
	return upgradeWithHook(ctx, opts, plan, nil)
}

func upgradeWithHook(ctx context.Context, opts Options, plan []migration, afterBackup func()) (Info, error) {
	return upgradeWithHooks(ctx, opts, plan, afterBackup, nil)
}
func upgradeWithHooks(ctx context.Context, opts Options, plan []migration, afterBackup, afterInitialCheck func()) (Info, error) {
	root, abs, err := openRoot(opts.Path, false)
	if err != nil {
		return Info{}, err
	}
	defer root.Close()
	// Check before creating the lock file, then recheck under the lock below.
	initialData, exists, err := readConfig(root)
	if err != nil {
		return Info{}, err
	}
	if !exists {
		return Info{}, failure("WORKSPACE_NOT_FOUND")
	}
	initial, err := loadConfig(abs, initialData)
	if err != nil {
		return Info{}, err
	}
	if disclosureConfigured(initial) {
		return Info{}, failure("DISCLOSURE_ENFORCEMENT_UNAVAILABLE")
	}
	if afterInitialCheck != nil {
		afterInitialCheck()
	}
	lock, err := acquireInitLock(root)
	if err != nil {
		return Info{}, err
	}
	defer func() { unlockFile(lock); lock.Close() }()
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
	if disclosureConfigured(result) {
		return Info{}, failure("DISCLOSURE_ENFORCEMENT_UNAVAILABLE")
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
	if err := recoverDatabase(ctx, store, timeout); err != nil {
		return Info{}, err
	}
	db, err := openDatabase(ctx, store, false, timeout)
	if err != nil {
		return Info{}, err
	}
	defer db.Close()
	// The driver's immediate transaction holds the SQLite reserved writer lock
	// continuously through validation, snapshot, migration and commit.
	tx, err := db.db.BeginTx(ctx, nil)
	if err != nil {
		return Info{}, sqliteError(err)
	}
	defer tx.Rollback()
	var application, version int
	if err := tx.QueryRowContext(ctx, "PRAGMA application_id").Scan(&application); err != nil || application != applicationID {
		return Info{}, failure("DATABASE_ERROR")
	}
	if err := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return Info{}, failure("DATABASE_ERROR")
	}
	if version < 1 || version > len(plan) {
		return Info{}, failure("MIGRATION_UNSUPPORTED")
	}
	var id, created, storedScope string
	var storedPrincipal sql.NullString
	if err := tx.QueryRowContext(ctx, "SELECT w.id,w.created_at,s.scope_json,s.principal_id FROM workspace w JOIN source_scope s ON s.workspace_id=w.id").Scan(&id, &created, &storedScope, &storedPrincipal); err != nil {
		return Info{}, failure("DATABASE_ERROR")
	}
	if raw, err := hex.DecodeString(id); err != nil || len(raw) != 16 {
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
	if version < len(plan) {
		if _, err := copyBackup(workspaceRoot, store, db); err != nil {
			return Info{}, err
		}
		if afterBackup != nil {
			afterBackup()
		}
		if err := migrateTx(ctx, tx, plan); err != nil {
			return Info{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return Info{}, sqliteError(err)
	}
	answer := info(id, created, status)
	answer.DatabaseSchemaVersion = len(plan)
	return answer, nil
}
