package internal

import (
	"database/sql"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
)

// TestOldDatabaseGainsBalances checks openDB upgrades a table without the columns.
func TestOldDatabaseGainsBalances(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	old, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := old.Exec(`
		CREATE TABLE monthly_budget (id INTEGER PRIMARY KEY, month TEXT UNIQUE NOT NULL, amount DECIMAL(10,2) NOT NULL);
		CREATE TABLE expense_items (id INTEGER PRIMARY KEY, name TEXT, description TEXT, timestamp DATETIME, amount DECIMAL(10,2) NOT NULL, category_id INTEGER);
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
		app := &App{db: conn}
		app.checkBalance(t, step, "2026-11", 0, 450)
		if app.countRows(t, "expense_items WHERE submission_id IS NULL") != 1 {
			t.Errorf("%s: legacy expense should have no submission ID", step)
		}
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

// TestRepairOrphanedExpenses checks that reopening restores missing and null categories without changing valid expenses.
func TestRepairOrphanedExpenses(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	old, err := openDB(path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = old.Exec(`
		PRAGMA foreign_keys = OFF;
		UPDATE categories SET name = 'Other';
		INSERT INTO categories (name) VALUES ('Food');
		INSERT INTO expense_items (name, timestamp, amount_cents, category_id) VALUES
			('Lunch', '2026-01-01T12:00', 20, 999),
			('Bus', '2026-01-01T13:00', 5, NULL),
			('Dinner', '2026-01-01T18:00', 10, 2);`)
	old.Close()
	if err != nil {
		t.Fatal(err)
	}

	for range 2 {
		conn, err := openDB(path)
		if err != nil {
			t.Fatal(err)
		}
		var recovered, valid, spent int
		err = conn.QueryRow(`SELECT SUM(CASE WHEN c.slug = ? THEN e.amount_cents ELSE 0 END),
			SUM(CASE WHEN c.name = 'Food' THEN e.amount_cents ELSE 0 END),
			(SELECT spent_cents FROM monthly_budget WHERE month = '2026-01')
			FROM expense_items e JOIN categories c ON e.category_id = c.id`, defaultCategorySlug).
			Scan(&recovered, &valid, &spent)
		conn.Close()
		if err != nil || recovered != 25 || valid != 10 || spent != 35 {
			t.Fatalf("got default %d, Food %d, spent %d, %v", recovered, valid, spent, err)
		}
	}
}

// TestBudgetUpgrade checks legacy zeros become unset once and newly saved zeros survive reopening.
func TestBudgetUpgrade(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	month := currentMonth()
	old, err := openDB(path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = old.Exec(`
		ALTER TABLE monthly_budget DROP COLUMN has_budget;
		ALTER TABLE monthly_budget DROP COLUMN spent_cents;
		INSERT INTO monthly_budget (month, amount_cents, deficit_cents) VALUES (?1, 0, 20), ('2000-02', 5000, 0);
		INSERT INTO expense_items (name, timestamp, amount_cents, category_id) VALUES ('Lunch', ?1 || '-01T12:00', 2000, 1);`, month)
	old.Close()
	if err != nil {
		t.Fatal(err)
	}
	for _, explicit := range []bool{false, true} {
		conn, err := openDB(path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { conn.Close() })
		var set bool
		var spent, deficit int
		if err := conn.QueryRow("SELECT has_budget, spent_cents, deficit_cents FROM monthly_budget WHERE month = ?", month).Scan(&set, &spent, &deficit); err != nil {
			t.Fatal(err)
		}
		wantDeficit := 0
		if explicit {
			wantDeficit = 2000
		}
		if set != explicit || spent != 2000 || deficit != wantDeficit {
			t.Errorf("explicit %v: got set %v, spent %d, deficit %d", explicit, set, spent, deficit)
		}
		var amount int
		if err := conn.QueryRow("SELECT amount_cents FROM monthly_budget WHERE month = '2000-02' AND has_budget").Scan(&amount); err != nil || amount != 5000 {
			t.Fatalf("got budget %d, %v, want 5000", amount, err)
		}
		if !explicit {
			app := &App{db: conn}
			w := post(app.setBudgetHandler, url.Values{"month": {month}, "amount": {"0"}})
			if w.Code != http.StatusSeeOther {
				t.Fatal(w.Code)
			}
		}
	}
}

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
	checkSnapshot(t, path+".pre-migration.bak", "SELECT amount=1.005 FROM monthly_budget WHERE id=5")
	var intact bool
	err = raw.QueryRow(`SELECT EXISTS(SELECT 1 FROM expense_items WHERE id=11 AND amount=0.29)
		AND EXISTS(SELECT 1 FROM monthly_budget WHERE id=5 AND amount=1.005)
		AND NOT EXISTS(SELECT 1 FROM pragma_table_info('expense_items') WHERE name='amount_cents')
		AND EXISTS(SELECT 1 FROM pragma_index_info('expense_timestamp_amount') WHERE name='amount')`).Scan(&intact)
	if err != nil || !intact {
		t.Fatalf("failed upgrade did not restore the original database: %v", err)
	}
}

// TestExpenseCategoryIndex checks new databases and repairs existing databases on reopen.
func TestExpenseCategoryIndex(t *testing.T) {
	path := filepath.Join(t.TempDir(), "expenses.db")
	for _, stage := range []string{"create", "upgrade", "reopen"} {
		db, err := openDB(path)
		if err != nil {
			t.Fatal(err)
		}
		if stage == "upgrade" {
			checkSnapshot(t, path+".pre-migration.bak", "SELECT NOT EXISTS(SELECT 1 FROM sqlite_schema WHERE name='expense_category')")
		}
		var indexed bool
		err = db.QueryRow(`SELECT EXISTS (
			SELECT 1 FROM pragma_index_list('expense_items') i
			JOIN pragma_index_info(i.name) c
			WHERE c.seqno=0 AND c.name='category_id' AND i.partial=0 AND i."unique"=0
		)`).Scan(&indexed)
		if err != nil || !indexed {
			t.Errorf("%s: missing category index, error %v", stage, err)
		}
		if stage == "create" {
			if _, err := db.Exec("DROP INDEX IF EXISTS expense_category"); err != nil {
				t.Fatal(err)
			}
		}
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
	}
}
