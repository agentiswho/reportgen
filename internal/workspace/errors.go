// Package workspace manages the local workspace and its SQLite identity.
package workspace

import "errors"

const databaseName = "reportgen.db"

type Error struct{ Code string }

func (e *Error) Error() string { return e.Code }

func failure(code string) error { return &Error{Code: code} }

func Code(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return "WORKSPACE_ERROR"
}
