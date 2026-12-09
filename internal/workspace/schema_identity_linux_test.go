//go:build linux

package workspace

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestUpgradeSchemaAcceptsHistoricalMigrationShapes(t *testing.T) {
	for version := 1; version <= schemaVersion; version++ {
		t.Run(fmt.Sprint(version), func(t *testing.T) {
			ctx := context.Background()
			db, err := sql.Open("sqlite", ":memory:")
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			db.SetMaxOpenConns(1)
			if err = migrate(ctx, db, migrations[:version]); err != nil {
				t.Fatal(err)
			}
			tx, err := db.BeginTx(ctx, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback()
			if err = verifyUpgradeSchema(ctx, tx, version); err != nil {
				t.Fatal("historical schema rejected", err)
			}
		})
	}
}

func TestUpgradeSchemaRejectsUnknownCanceledAndUnbounded(t *testing.T) {
	ctx := context.Background()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if err = migrate(ctx, db, migrations[:3]); err != nil {
		t.Fatal(err)
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = verifyUpgradeSchema(ctx, tx, schemaVersion+1); Code(err) != "MIGRATION_SCHEMA_UNKNOWN" {
		t.Fatal("unknown version accepted", err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if err = verifyUpgradeSchema(canceled, tx, 3); Code(err) != "CANCELED" {
		t.Fatal("cancellation lost", err)
	}
	tx.Rollback()
	for i := 0; i < 130; i++ {
		if _, err = db.ExecContext(ctx, fmt.Sprintf("CREATE TABLE extra_%03d (id INTEGER)", i)); err != nil {
			t.Fatal(err)
		}
	}
	tx, err = db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = verifyUpgradeSchema(ctx, tx, 3); Code(err) != "MIGRATION_SCHEMA_MISMATCH" {
		t.Fatal("too many objects accepted", err)
	}
	tx.Rollback()
	large, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer large.Close()
	large.SetMaxOpenConns(1)
	if err = migrate(ctx, large, migrations[:3]); err != nil {
		t.Fatal(err)
	}
	if _, err = large.ExecContext(ctx, "CREATE TABLE large_metadata (value TEXT DEFAULT '"+strings.Repeat("x", (1<<20)+1)+"')"); err != nil {
		t.Fatal(err)
	}
	tx, err = large.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err = verifyUpgradeSchema(ctx, tx, 3); Code(err) != "MIGRATION_SCHEMA_MISMATCH" {
		t.Fatal("oversized metadata accepted", err)
	}
}

func TestUpgradeRollsBackUnexpectedDestinationSchema(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	full := migrations
	migrations = append([]migration(nil), full[:3]...)
	_, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization"})
	migrations = full
	if err != nil {
		t.Fatal(err)
	}
	plan := append([]migration(nil), full[:3]...)
	plan = append(plan, migration{version: 4, apply: func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `CREATE TABLE unexpected_destination (id INTEGER)`)
		return err
	}})
	if _, err = upgradeWith(ctx, Options{Path: dir}, plan); Code(err) != "MIGRATION_SCHEMA_MISMATCH" {
		t.Fatal("invalid destination accepted", err)
	}
	root, err := os.OpenRoot(filepath.Join(dir, ".reportgen", "store"))
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	db, err := openDatabase(ctx, root, true, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var version, count int
	if err = db.db.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&version); err != nil {
		t.Fatal(err)
	}
	if err = db.db.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_schema WHERE name='unexpected_destination'`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if version != 3 || count != 0 {
		t.Fatal("destination mismatch was not rolled back")
	}
}

func TestUpgradeRejectsDifferentDraftSchemaWithoutChangingIt(t *testing.T) {
	cleanConfigEnvironment(t)
	ctx := context.Background()
	dir := privateDir(t)
	full := migrations
	migrations = append([]migration(nil), full[:3]...)
	_, err := Initialize(ctx, Options{Path: dir, Owner: "example", OwnerType: "organization"})
	migrations = full
	if err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(filepath.Join(dir, ".reportgen", "store"))
	if err != nil {
		t.Fatal(err)
	}
	db, err := openDatabase(ctx, root, false, time.Second)
	if err != nil {
		root.Close()
		t.Fatal(err)
	}
	if _, err = db.db.ExecContext(ctx, `CREATE TABLE draft_project (id TEXT PRIMARY KEY)`); err != nil {
		db.Close()
		root.Close()
		t.Fatal(err)
	}
	if _, err = db.db.ExecContext(ctx, `PRAGMA user_version=4`); err != nil {
		db.Close()
		root.Close()
		t.Fatal(err)
	}
	db.Close()
	root.Close()
	if _, err = Upgrade(ctx, Options{Path: dir}); Code(err) != "MIGRATION_SCHEMA_MISMATCH" {
		t.Fatal("different draft schema accepted", err)
	}
	root, err = os.OpenRoot(filepath.Join(dir, ".reportgen", "store"))
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	db, err = openDatabase(ctx, root, true, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var version, tableCount int
	if err = db.db.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&version); err != nil {
		t.Fatal(err)
	}
	if err = db.db.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_schema WHERE name='draft_project'`).Scan(&tableCount); err != nil {
		t.Fatal(err)
	}
	if version != 4 || tableCount != 1 {
		t.Fatal("rejected schema was changed")
	}
}

func TestUpgradeSchemaRejectsSameVersionDifferentStructure(t *testing.T) {
	for _, change := range []string{
		`CREATE TABLE sqlitex_shadow (id INTEGER)`,
		`CREATE INDEX extra_index ON workspace(created_at)`,
		`CREATE TRIGGER extra_trigger AFTER UPDATE ON workspace BEGIN SELECT 1; END`,
		`DROP TABLE repository_current`,
	} {
		t.Run(change, func(t *testing.T) {
			ctx := context.Background()
			db, err := sql.Open("sqlite", ":memory:")
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			db.SetMaxOpenConns(1)
			if err = migrate(ctx, db, migrations[:3]); err != nil {
				t.Fatal(err)
			}
			if _, err = db.ExecContext(ctx, change); err != nil {
				t.Fatal(err)
			}
			tx, err := db.BeginTx(ctx, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback()
			if err = verifyUpgradeSchema(ctx, tx, 3); Code(err) != "MIGRATION_SCHEMA_MISMATCH" {
				t.Fatal("changed schema accepted", err)
			}
		})
	}
}
