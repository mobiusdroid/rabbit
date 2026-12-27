package internal

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
)

// legacyDatabase returns a temporary pre-cents database path with a renamed
// default category, stale totals and the old covering index. t owns its directory.
func legacyDatabase(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "old.db")
	conn, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_, err = conn.Exec(`
		CREATE TABLE categories (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT UNIQUE NOT NULL,
			description TEXT, hex_color TEXT, slug TEXT UNIQUE);
		INSERT INTO categories (id, name, slug) VALUES (3,'Other','uncategorized'), (7,'Travel',NULL);
		CREATE TABLE expense_items (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL,
			description TEXT, timestamp DATETIME NOT NULL, amount DECIMAL(10,2) NOT NULL,
			category_id INTEGER REFERENCES categories(id));
		CREATE INDEX expense_timestamp_amount ON expense_items(timestamp, amount);
		INSERT INTO expense_items VALUES
			(11,'Bus','Return','2026-01-31T23:59',0.29,7),
			(12,'Train',NULL,'2026-02-01T00:00',12.34,7),
			(13,'Hotel',NULL,'2026-03-01T12:00',99999999.99,7),
			(14,'Tip',NULL,'2026-03-01T12:01',0.01,3);
		CREATE TABLE monthly_budget (id INTEGER PRIMARY KEY AUTOINCREMENT, month TEXT UNIQUE NOT NULL,
			amount DECIMAL(10,2) NOT NULL, has_budget INTEGER NOT NULL DEFAULT 1,
			spent DECIMAL(10,2), surplus DECIMAL(10,2), deficit DECIMAL(10,2));
		INSERT INTO monthly_budget VALUES
			(5,'2026-01',0.30,1,999,999,999), (6,'2026-02',0,1,0,0,0), (7,'2026-03',0,0,0,0,0);`)
	if err != nil {
		t.Fatal(err)
	}
	return path
}

// TestMoneyMigration checks conversion, metadata, balances and idempotent reopening.
func TestMoneyMigration(t *testing.T) {
	path := legacyDatabase(t)
	for _, step := range []string{"upgrade", "reopen"} {
		t.Run(step, func(t *testing.T) {
			conn, err := openDB(path)
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			app := &App{db: conn}
			if app.countRows(t, "expense_items") != 4 || app.countRows(t, "monthly_budget") != 3 {
				t.Fatal("row counts changed")
			}
			if app.countRows(t, "expense_items WHERE id=11 AND name='Bus' AND description='Return' AND category_id=7 AND timestamp='2026-01-31T23:59' AND amount_cents=29 AND typeof(amount_cents)='integer'") != 1 {
				t.Error("expense metadata or amount changed")
			}
			if app.countRows(t, "pragma_index_info('expense_timestamp_amount') WHERE name='amount_cents'") != 1 {
				t.Error("missing cents index")
			}
			for _, tc := range []struct {
				id                              int
				set                             bool
				amount, spent, surplus, deficit Money
			}{
				{5, true, 30, 29, 1, 0},
				{6, true, 0, 1234, 0, 1234},
				{7, false, 0, 10000000000, 0, 0},
			} {
				var set bool
				var amount, spent, surplus, deficit Money
				err := conn.QueryRow(`SELECT has_budget, amount_cents, spent_cents, surplus_cents, deficit_cents
					FROM monthly_budget WHERE id=?`, tc.id).Scan(&set, &amount, &spent, &surplus, &deficit)
				if err != nil || set != tc.set || amount != tc.amount || spent != tc.spent || surplus != tc.surplus || deficit != tc.deficit {
					t.Errorf("budget %d: got %v %d %d %d %d, %v", tc.id, set, amount, spent, surplus, deficit, err)
				}
			}
		})
	}
}

// TestMoneyMigrationRollback checks a bad budget restores the earlier expense schema and data too.
func TestMoneyMigrationRollback(t *testing.T) {
	path := legacyDatabase(t)
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	if _, err := raw.Exec("UPDATE monthly_budget SET amount=1.005 WHERE id=5"); err != nil {
		t.Fatal(err)
	}
	if conn, err := openDB(path); err == nil {
		conn.Close()
		t.Fatal("accepted a fractional cent")
	} else if !strings.Contains(err.Error(), "monthly_budget row 5") {
		t.Fatal(err)
	}
	var intact bool
	err = raw.QueryRow(`SELECT EXISTS(SELECT 1 FROM expense_items WHERE id=11 AND amount=0.29)
		AND EXISTS(SELECT 1 FROM monthly_budget WHERE id=5 AND amount=1.005)
		AND NOT EXISTS(SELECT 1 FROM pragma_table_info('expense_items') WHERE name='amount_cents')
		AND EXISTS(SELECT 1 FROM pragma_index_info('expense_timestamp_amount') WHERE name='amount')`).Scan(&intact)
	if err != nil || !intact {
		t.Fatalf("failed upgrade did not restore the original database: %v", err)
	}
}
