package internal

import (
	"database/sql"
	"errors"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

var db *sql.DB

// Identifies the default category, which can be renamed but not deleted.
const defaultCategorySlug = "uncategorized"

// Recomputing every month, rather than adjusting one, keeps the saved balances
// right when an edit moves an expense from one month to another. Months with
// expenses but no budget get a budget of 0, so their spending is still recorded.
const updateBalancesSQL = `
	INSERT INTO monthly_budget (month, amount)
	SELECT DISTINCT substr(timestamp, 1, 7), 0 FROM expense_items
	WHERE substr(timestamp, 1, 7) NOT IN (SELECT month FROM monthly_budget);
	UPDATE monthly_budget
	SET surplus = MAX(balances.balance, 0), deficit = MAX(-balances.balance, 0)
	FROM (
		SELECT b.id, ROUND(b.amount - COALESCE(SUM(e.amount), 0), 2) AS balance
		FROM monthly_budget b
		LEFT JOIN expense_items e ON substr(e.timestamp, 1, 7) = b.month
		GROUP BY b.id
	) AS balances
	WHERE monthly_budget.id = balances.id`

// openDB opens the SQLite database at path, creating the file and any missing
// tables, columns or default category, and returns the connection. The error is non-nil if any
// of this fails.
func openDB(path string) (*sql.DB, error) {
	conn, err := sql.Open("sqlite", path)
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
	CREATE TABLE IF NOT EXISTS monthly_budget (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		month TEXT UNIQUE NOT NULL,
		amount DECIMAL(10, 2) NOT NULL,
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
	return conn, nil
}

// addBalanceColumns adds the surplus and deficit columns to the monthly_budget
// table of conn if they are missing, and fills them in for every month that has
// a budget or expenses.
// The error is non-nil if a query fails.
func addBalanceColumns(conn *sql.DB) error {
	for _, column := range []string{"surplus", "deficit"} {
		var exists bool
		err := conn.QueryRow("SELECT EXISTS(SELECT 1 FROM pragma_table_info('monthly_budget') WHERE name = ?)", column).Scan(&exists)
		if err != nil {
			return err
		}
		if exists {
			continue
		}
		if _, err := conn.Exec("ALTER TABLE monthly_budget ADD COLUMN " + column + " DECIMAL(10, 2) NOT NULL DEFAULT 0"); err != nil {
			return err
		}
	}
	_, err := conn.Exec(updateBalancesSQL)
	return err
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

// execAndUpdateBalances runs query, a write to expense_items or monthly_budget,
// with args and then updates the surplus and deficit of every month, adding a
// budget of 0 for any month that has expenses but no budget.
// If either step fails, neither is saved and the error is returned.
func execAndUpdateBalances(query string, args ...any) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := tx.Exec(query, args...); err != nil {
		return err
	}
	if _, err := tx.Exec(updateBalancesSQL); err != nil {
		return err
	}
	return tx.Commit()
}

// isUniqueViolation reports whether err is a SQLite UNIQUE constraint failure.
func isUniqueViolation(err error) bool {
	var sqliteErr *sqlite.Error
	return errors.As(err, &sqliteErr) && sqliteErr.Code() == sqlite3.SQLITE_CONSTRAINT_UNIQUE
}
