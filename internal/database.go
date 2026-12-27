package internal

import (
	"database/sql"
	"errors"
	"net/url"
	"path/filepath"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

// openDB returns a database pool for path after creating missing schema and
// restoring expenses with no valid category. It returns an error on failure.
func openDB(path string) (*sql.DB, error) {
	file := url.URL{Path: filepath.ToSlash(path)}
	// Each connection needs foreign keys and a bounded wait for other writers.
	// BEGIN IMMEDIATE avoids two readers deadlocking as they upgrade to writers.
	const options = "?_foreign_keys=on&_busy_timeout=5000&_txlock=immediate"
	conn, err := sql.Open("sqlite", "file:"+file.EscapedPath()+options)
	if err != nil {
		return nil, err
	}
	// SQLite has one writer. Queue bursts in the pool while leaving room for readers.
	conn.SetMaxOpenConns(4)
	if err := initializeDB(conn, path); err != nil {
		conn.Close()
		return nil, err
	}
	return conn, nil
}

// isUniqueViolation reports whether err is a SQLite UNIQUE constraint failure.
func isUniqueViolation(err error) bool {
	var sqliteErr *sqlite.Error
	return errors.As(err, &sqliteErr) && sqliteErr.Code() == sqlite3.SQLITE_CONSTRAINT_UNIQUE
}

// isForeignKeyViolation reports whether err is a SQLite foreign key constraint failure.
func isForeignKeyViolation(err error) bool {
	var sqliteErr *sqlite.Error
	return errors.As(err, &sqliteErr) && sqliteErr.Code() == sqlite3.SQLITE_CONSTRAINT_FOREIGNKEY
}
