package internal

import (
	"database/sql"
	"fmt"
)

// Identifies the default category, which can be renamed but not deleted.
const defaultCategorySlug = "uncategorized"

const amountColumn = `amount_cents INTEGER NOT NULL DEFAULT 0
	CHECK(typeof(amount_cents) = 'integer' AND amount_cents BETWEEN 0 AND 9999999999)`

// initializeDB backs up path before upgrading its schema on conn and repairs historical
// balances. It returns an error and rolls back the entire upgrade on failure.
func initializeDB(conn *sql.DB, path string) error {
	tx, err := conn.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	upgrade, err := needsMigration(tx)
	if err != nil {
		return fmt.Errorf("check database schema: %w", err)
	}
	if upgrade {
		if err := backupDatabase(conn, path); err != nil {
			return fmt.Errorf("pre-migration backup failed: %w", err)
		}
	}

	if _, err := tx.Exec(`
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
		` + amountColumn + `,
		category_id INTEGER,
		submission_id TEXT,
		FOREIGN KEY (category_id) REFERENCES categories(id)
	);
	CREATE TABLE IF NOT EXISTS monthly_budget (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		month TEXT UNIQUE NOT NULL,
		` + amountColumn + `,
		has_budget INTEGER NOT NULL DEFAULT 1
	);`); err != nil {
		return err
	}
	if err := migrateMoney(tx); err != nil {
		return fmt.Errorf("migrate money to cents: %w", err)
	}
	columns, err := tableColumns(tx, "expense_items")
	if err != nil {
		return err
	}
	if !columns["submission_id"] {
		if _, err := tx.Exec("ALTER TABLE expense_items ADD COLUMN submission_id TEXT"); err != nil {
			return err
		}
	}
	if err := ensureDefaultCategory(tx); err != nil {
		return err
	}
	// Older versions could save an expense after its category had been deleted.
	if _, err := tx.Exec(`UPDATE expense_items
		SET category_id = (SELECT id FROM categories WHERE slug = ?)
		WHERE NOT EXISTS (SELECT 1 FROM categories WHERE id = expense_items.category_id)`, defaultCategorySlug); err != nil {
		return err
	}
	if _, err := tx.Exec(`
		CREATE UNIQUE INDEX IF NOT EXISTS expense_submission ON expense_items(submission_id) WHERE submission_id IS NOT NULL;
		CREATE INDEX IF NOT EXISTS expense_category ON expense_items(category_id);
		CREATE INDEX IF NOT EXISTS expense_timestamp_amount ON expense_items(timestamp, amount_cents);
		INSERT INTO monthly_budget (month, amount_cents, has_budget)
		SELECT DISTINCT substr(timestamp, 1, 7), 0, 0 FROM expense_items
		WHERE substr(timestamp, 1, 7) NOT IN (SELECT month FROM monthly_budget);
		WITH affected AS (SELECT id, month FROM monthly_budget)` + updateBalancesSQL); err != nil {
		return err
	}
	return tx.Commit()
}

// migrateMoney upgrades legacy dollar columns in tx. Column names distinguish
// the units on reopen. It returns an error for ambiguous or invalid amounts.
func migrateMoney(tx *sql.Tx) error {
	for _, table := range []string{"expense_items", "monthly_budget"} {
		columns, err := tableColumns(tx, table)
		if err != nil {
			return err
		}
		if columns["amount"] == columns["amount_cents"] {
			return fmt.Errorf("%s: cannot determine monetary units", table)
		}
		if columns["amount_cents"] {
			continue
		}
		// Require each original amount to round-trip through cents before dropping the dollar column.
		var badID int64
		err = tx.QueryRow(`SELECT id FROM `+table+` WHERE typeof(amount) NOT IN ('integer','real')
			OR amount < 0 OR ROUND(amount * 100) > ? OR amount != ROUND(amount * 100) / 100.0 LIMIT 1`, maxAmount).Scan(&badID)
		if err == nil {
			return fmt.Errorf("%s row %d has an invalid dollar amount", table, badID)
		}
		if err != sql.ErrNoRows {
			return err
		}
		if table == "expense_items" {
			if _, err := tx.Exec("DROP INDEX IF EXISTS expense_timestamp_amount"); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(`ALTER TABLE ` + table + ` ADD COLUMN ` + amountColumn + `;
			UPDATE ` + table + ` SET amount_cents = CAST(ROUND(amount * 100) AS INTEGER);
			ALTER TABLE ` + table + ` DROP COLUMN amount`); err != nil {
			return err
		}
	}

	columns, err := tableColumns(tx, "monthly_budget")
	if err != nil {
		return err
	}
	if !columns["has_budget"] {
		// Versions without a flag used zero as the placeholder for an unset budget.
		if _, err := tx.Exec(`ALTER TABLE monthly_budget ADD COLUMN has_budget INTEGER NOT NULL DEFAULT 1;
			UPDATE monthly_budget SET has_budget = 0 WHERE amount_cents = 0`); err != nil {
			return err
		}
	}
	// Derived dollar totals may be stale. Rebuild them from the converted expenses.
	for _, name := range []string{"spent", "surplus", "deficit"} {
		if columns[name] {
			if _, err := tx.Exec("ALTER TABLE monthly_budget DROP COLUMN " + name); err != nil {
				return err
			}
		}
		column := name + "_cents"
		if !columns[column] {
			if _, err := tx.Exec("ALTER TABLE monthly_budget ADD COLUMN " + column + " INTEGER NOT NULL DEFAULT 0 CHECK(typeof(" + column + ") = 'integer' AND " + column + " >= 0)"); err != nil {
				return err
			}
		}
	}
	return nil
}

// tableColumns returns the column names of table in tx or a query error.
func tableColumns(tx *sql.Tx, table string) (map[string]bool, error) {
	rows, err := tx.Query("SELECT name FROM pragma_table_info(?)", table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	columns := map[string]bool{}
	for rows.Next() {
		var column string
		if err := rows.Scan(&column); err != nil {
			return nil, err
		}
		columns[column] = true
	}
	return columns, rows.Err()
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
