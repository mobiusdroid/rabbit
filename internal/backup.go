package internal

import (
	"database/sql"
	"fmt"
	"log"
	"os"
	"path/filepath"
)

// needsMigration checks the schema in tx and returns whether an existing database
// needs an upgrade, or an error if the schema cannot be inspected.
func needsMigration(tx *sql.Tx) (bool, error) {
	var tables, indexes int
	err := tx.QueryRow(`SELECT
		COUNT(*) FILTER (WHERE type='table' AND name IN ('categories','expense_items','monthly_budget')),
		COUNT(*) FILTER (WHERE type='index' AND name IN ('expense_category','expense_timestamp_amount','expense_submission'))
		FROM sqlite_schema`).Scan(&tables, &indexes)
	if err != nil || tables == 0 {
		return false, err
	}
	if tables != 3 || indexes != 3 {
		return true, nil
	}
	expenses, err := tableColumns(tx, "expense_items")
	if err != nil {
		return false, err
	}
	budgets, err := tableColumns(tx, "monthly_budget")
	if err != nil {
		return false, err
	}
	return !expenses["amount_cents"] || !expenses["submission_id"] ||
		!budgets["amount_cents"] || !budgets["has_budget"] ||
		!budgets["spent_cents"] || !budgets["surplus_cents"] || !budgets["deficit_cents"] ||
		budgets["spent"] || budgets["surplus"] || budgets["deficit"], nil
}

// backupDatabase snapshots the database at path through db and replaces its one
// pre-migration backup. It returns an error if the copy cannot be saved.
func backupDatabase(db *sql.DB, path string) error {
	target := path + ".pre-migration.bak"
	tmp, err := os.CreateTemp(filepath.Dir(path), ".rabbit-backup-*")
	if err != nil {
		return err
	}
	defer func() {
		// A successful rename already removed the temporary path.
		if err := os.Remove(tmp.Name()); err != nil && !os.IsNotExist(err) {
			log.Printf("Could not remove temporary database backup %s: %v", tmp.Name(), err)
		}
	}()
	// Use a second connection while BEGIN IMMEDIATE prevents changes between
	// the snapshot and migration. SQLite includes committed WAL pages in the copy.
	_, err = db.Exec("VACUUM INTO ?", tmp.Name())
	if err == nil {
		err = tmp.Sync()
	}
	closeErr := tmp.Close()
	if err != nil {
		return fmt.Errorf("snapshot %s: %w", path, err)
	}
	if closeErr != nil {
		return closeErr
	}
	if err := os.Rename(tmp.Name(), target); err != nil {
		return err
	}
	log.Printf("Saved pre-migration database backup to %s (only the latest backup is kept)", target)
	return nil
}
