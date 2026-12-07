//go:build !linux

package workspace

import (
	"context"
	"database/sql"
	"os"
	"time"
)

type database struct{ db *sql.DB }

func openDatabase(context.Context, *os.Root, bool, time.Duration) (*database, error) {
	return nil, failure("WORKSPACE_PLATFORM_UNSUPPORTED")
}
func (d *database) Close() error { return nil }
func recoverDatabase(context.Context, *os.Root, time.Duration) error {
	return failure("WORKSPACE_PLATFORM_UNSUPPORTED")
}
func sqliteError(error) error { return failure("WORKSPACE_PLATFORM_UNSUPPORTED") }

type migration struct {
	version     int
	destructive bool
	apply       func(context.Context, *sql.Tx) error
}

func migrate(context.Context, *sql.DB, []migration) error {
	return failure("WORKSPACE_PLATFORM_UNSUPPORTED")
}
