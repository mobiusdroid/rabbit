package internal

import (
	"database/sql"
	"errors"
)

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
