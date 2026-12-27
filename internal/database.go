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

var db *sql.DB

// Identifies the default category, which can be renamed but not deleted.
const defaultCategorySlug = "uncategorized"

// Callers supply the affected months so startup repairs and individual saves
// use the same rounding rules. Date ranges let SQLite use the timestamp index.
const updateBalancesSQL = `
	UPDATE monthly_budget
	SET spent = balances.total,
		surplus = CASE WHEN has_budget THEN MAX(ROUND(amount - balances.total, 2), 0) ELSE 0 END,
		deficit = CASE WHEN has_budget THEN MAX(ROUND(balances.total - amount, 2), 0) ELSE 0 END
	FROM (
		SELECT b.id, ROUND(COALESCE(SUM(e.amount), 0), 2) AS total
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
	// SQLite enforces foreign keys per connection, so a single PRAGMA on the pool is insufficient.
	file := url.URL{Path: filepath.ToSlash(path)}
	conn, err := sql.Open("sqlite", "file:"+file.EscapedPath()+"?_foreign_keys=on")
	if err != nil {
		return nil, err
	}
	if _, err := conn.Exec(`
	CREATE TABLE IF NOT EXISTS categories (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		name TEXT UNIQUE NOT NULL,
		description TEXT,
		hex_color TEXT,
		slug TEXT UNIQUE
	);
	CREATE TABLE IF NOT EXISTS expense_items (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		name TEXT NOT NULL,
		description TEXT,
		timestamp DATETIME NOT NULL,
		amount DECIMAL(10, 2) NOT NULL,
		category_id INTEGER,
		FOREIGN KEY (category_id) REFERENCES categories(id)
	);
	CREATE INDEX IF NOT EXISTS expense_timestamp_amount ON expense_items(timestamp, amount);
	CREATE TABLE IF NOT EXISTS monthly_budget (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		month TEXT UNIQUE NOT NULL,
		amount DECIMAL(10, 2) NOT NULL,
		has_budget INTEGER NOT NULL DEFAULT 1,
		spent DECIMAL(10, 2) NOT NULL DEFAULT 0,
		surplus DECIMAL(10, 2) NOT NULL DEFAULT 0,
		deficit DECIMAL(10, 2) NOT NULL DEFAULT 0
	);`); err != nil {
		conn.Close()
		return nil, err
	}
	if err := addBalanceColumns(conn); err != nil {
		conn.Close()
		return nil, err
	}
	if err := ensureDefaultCategory(conn); err != nil {
		conn.Close()
		return nil, err
	}
	// Older versions could save an expense after its category had been deleted.
	if _, err := conn.Exec(`UPDATE expense_items
		SET category_id = (SELECT id FROM categories WHERE slug = ?)
		WHERE NOT EXISTS (SELECT 1 FROM categories WHERE id = expense_items.category_id)`, defaultCategorySlug); err != nil {
		conn.Close()
		return nil, err
	}
	return conn, nil
}

// addBalanceColumns upgrades missing budget columns in conn and recomputes
// spending and balances. Any failure rolls back the upgrade and returns the error.
func addBalanceColumns(conn *sql.DB) error {
	tx, err := conn.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	for _, column := range []string{"surplus", "deficit", "spent", "has_budget"} {
		var exists bool
		err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM pragma_table_info('monthly_budget') WHERE name = ?)", column).Scan(&exists)
		if err != nil {
			return err
		}
		if exists {
			continue
		}
		if column == "has_budget" {
			// Legacy zero amounts were indistinguishable from placeholders and displayed as unset in history.
			_, err = tx.Exec(`ALTER TABLE monthly_budget ADD COLUMN has_budget INTEGER NOT NULL DEFAULT 1;
				UPDATE monthly_budget SET has_budget = 0 WHERE amount = 0`)
		} else {
			_, err = tx.Exec("ALTER TABLE monthly_budget ADD COLUMN " + column + " DECIMAL(10, 2) NOT NULL DEFAULT 0")
		}
		if err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`
		INSERT INTO monthly_budget (month, amount, has_budget)
		SELECT DISTINCT substr(timestamp, 1, 7), 0, 0 FROM expense_items
		WHERE substr(timestamp, 1, 7) NOT IN (SELECT month FROM monthly_budget);
		WITH affected AS (SELECT id, month FROM monthly_budget)` + updateBalancesSQL); err != nil {
		return err
	}
	return tx.Commit()
}

// ensureDefaultCategory adds the default category to conn if it is missing. An
// existing category named Uncategorized becomes the default instead of getting a
// near duplicate. The error is non-nil if a query fails.
func ensureDefaultCategory(conn *sql.DB) error {
	_, err := conn.Exec(`
	UPDATE categories SET slug = ?1
	WHERE id = (SELECT MIN(id) FROM categories WHERE LOWER(name) = 'uncategorized')
		AND NOT EXISTS (SELECT 1 FROM categories WHERE slug = ?1)`, defaultCategorySlug)
	if err != nil {
		return err
	}
	_, err = conn.Exec(`
	INSERT INTO categories (name, slug)
	SELECT 'Uncategorized', ?1
	WHERE NOT EXISTS (SELECT 1 FROM categories WHERE slug = ?1)`, defaultCategorySlug)
	return err
}

// execAndUpdateBalances runs query with args and refreshes only the affected
// balances. expenseID identifies the original expense for edits and deletes,
// or is nil for inserts and budgets. month is the destination or budget month
// (YYYY-MM), empty for deletes. Any failure rolls back the write and returns the error.
func execAndUpdateBalances(expenseID *int, month, query string, args ...any) error {
	tx, err := db.Begin()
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
		if _, err := tx.Exec(`INSERT INTO monthly_budget (month, amount, has_budget)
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
