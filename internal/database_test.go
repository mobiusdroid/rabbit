package internal

import (
	"path/filepath"
	"testing"
)

// TestOldDatabaseGainsBalances checks openDB upgrades a table without the columns.
func TestOldDatabaseGainsBalances(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	setupDB(t)
	old, err := openDB(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := old.Exec(`
		ALTER TABLE monthly_budget DROP COLUMN surplus;
		ALTER TABLE monthly_budget DROP COLUMN deficit;
		INSERT INTO monthly_budget (month, amount) VALUES ('2026-11', 10);
		INSERT INTO expense_items (name, timestamp, amount) VALUES ('Lunch', '2026-11-28T12:48', 14.5);`); err != nil {
		t.Fatal(err)
	}
	old.Close()

	for _, step := range []string{"upgrade", "reopen"} {
		conn, err := openDB(path)
		if err != nil {
			t.Fatal(err)
		}
		previous := db
		db = conn
		checkBalance(t, step, "2026-11", 0, 4.5)
		db = previous
		conn.Close()
	}
}

// TestDefaultCategoryIsEnsured checks databases from before the default category
// gain one, reusing a category already called that, and only once.
func TestDefaultCategoryIsEnsured(t *testing.T) {
	for existing, want := range map[string]string{"Food": "Uncategorized", "uncategorized": "uncategorized"} {
		path := filepath.Join(t.TempDir(), "old.db")
		old, err := openDB(path)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := old.Exec("DELETE FROM categories; INSERT INTO categories (name) VALUES (?)", existing); err != nil {
			t.Fatal(err)
		}
		old.Close()

		for range 2 {
			conn, err := openDB(path)
			if err != nil {
				t.Fatal(err)
			}
			var name string
			err = conn.QueryRow("SELECT name FROM categories WHERE slug = ?", defaultCategorySlug).Scan(&name)
			conn.Close()
			if err != nil || name != want {
				t.Errorf("existing %s: got default %q, %v, want %s", existing, name, err, want)
			}
		}
	}
}
