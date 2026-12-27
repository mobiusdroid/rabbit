package internal

import (
	"database/sql"
	"errors"
	"io/fs"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"runtime"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

const dbFileName = "expenses.db"

// Identifies the default category, which can be renamed but not deleted.
const defaultCategorySlug = "uncategorized"

// Callers supply the affected months so startup repairs and individual saves
// use the same balance calculation. Date ranges let SQLite use the timestamp index.
const updateBalancesSQL = `
	UPDATE monthly_budget
	SET spent_cents = balances.total,
		surplus_cents = CASE WHEN has_budget THEN MAX(amount_cents - balances.total, 0) ELSE 0 END,
		deficit_cents = CASE WHEN has_budget THEN MAX(balances.total - amount_cents, 0) ELSE 0 END
	FROM (
		SELECT b.id, COALESCE(SUM(e.amount_cents), 0) AS total
		FROM affected b
		LEFT JOIN expense_items e ON e.timestamp >= b.month || '-01'
			AND e.timestamp < date(b.month || '-01', '+1 month')
		GROUP BY b.id
	) AS balances
	WHERE monthly_budget.id = balances.id`

// defaultDBPath returns where the database is kept unless the user chooses another
// file. The error is non-nil if the user's home directory is unknown.
func defaultDBPath() (string, error) {
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		dir, err := os.UserConfigDir()
		return filepath.Join(dir, "rabbit", dbFileName), err
	}

	// os.UserConfigDir would be ~/.config here, which people often publish as dotfiles.
	dir := os.Getenv("XDG_DATA_HOME")
	// The XDG specification says to ignore relative paths.
	if !filepath.IsAbs(dir) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(home, ".local", "share")
	}
	return filepath.Join(dir, "rabbit", dbFileName), nil
}

// locateDB returns the absolute path of the database to open and logs whether it
// already exists. That is path, or the default location if path is empty, whose
// directory is created if missing. The error is non-nil if the location cannot be
// determined, created or read.
func locateDB(path string) (string, error) {
	useDefault := path == ""
	if useDefault {
		var err error
		if path, err = defaultDBPath(); err != nil {
			return "", err
		}
		// Spending is private, so other users of the computer get no access.
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return "", err
		}
	}
	path, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}

	if _, err := os.Stat(path); err == nil {
		log.Printf("Using the database %s", path)
		return path, nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	log.Printf("No database found, so creating a new, empty one: %s", path)

	// Version 0.1.0 kept the database in the current directory. It is not moved
	// automatically because it could be a test copy.
	if old, err := filepath.Abs(dbFileName); useDefault && err == nil {
		if _, err := os.Stat(old); err == nil {
			log.Printf("There is also a database in the current directory: %s", old)
			log.Printf("To use its data, stop the app and copy that file over the new one, or start the app with -db %s", dbFileName)
		}
	}
	return path, nil
}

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
	if err := initializeDB(conn); err != nil {
		conn.Close()
		return nil, err
	}
	return conn, nil
}

// ensureDefaultCategory adds the default category in tx if it is missing. An
// existing category named Uncategorized becomes the default instead of getting a
// near duplicate. The error is non-nil if a query fails.
func ensureDefaultCategory(tx *sql.Tx) error {
	_, err := tx.Exec(`
	UPDATE categories SET slug = ?1
	WHERE id = (SELECT MIN(id) FROM categories WHERE LOWER(name) = 'uncategorized')
		AND NOT EXISTS (SELECT 1 FROM categories WHERE slug = ?1)`, defaultCategorySlug)
	if err != nil {
		return err
	}
	_, err = tx.Exec(`
	INSERT INTO categories (name, slug)
	SELECT 'Uncategorized', ?1
	WHERE NOT EXISTS (SELECT 1 FROM categories WHERE slug = ?1)`, defaultCategorySlug)
	return err
}

// execAndUpdateBalances runs query with args and refreshes only the affected
// balances. expenseID identifies the original expense for edits and deletes,
// or is nil for inserts and budgets. month is the destination or budget month
// (YYYY-MM), empty for deletes. Any failure rolls back the write and returns the error.
func (app *App) execAndUpdateBalances(expenseID *int, month, query string, args ...any) error {
	tx, err := app.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	// The form can be stale if another tab moved the expense before this save.
	var original string
	if expenseID != nil {
		err := tx.QueryRow("SELECT substr(timestamp, 1, 7) FROM expense_items WHERE id = ?", *expenseID).Scan(&original)
		if errors.Is(err, sql.ErrNoRows) && month == "" {
			return nil
		}
		if err != nil {
			return err
		}
	}
	if _, err := tx.Exec(query, args...); err != nil {
		return err
	}
	if month != "" && month != original {
		if _, err := tx.Exec(`INSERT INTO monthly_budget (month, amount_cents, has_budget)
			SELECT ?1, 0, 0 WHERE NOT EXISTS (SELECT 1 FROM monthly_budget WHERE month = ?1)`, month); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`WITH affected AS (
		SELECT id, month FROM monthly_budget WHERE month IN (NULLIF(?, ''), NULLIF(?, ''))
	)`+updateBalancesSQL, original, month); err != nil {
		return err
	}
	return tx.Commit()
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
