package internal

import (
	"bytes"
	"database/sql"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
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

// useTempHome points the default database location at a temporary directory, makes
// another one the current directory and returns the log output.
func useTempHome(t *testing.T) *bytes.Buffer {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("AppData", home)
	t.Setenv("XDG_DATA_HOME", "")
	t.Chdir(t.TempDir())

	return captureLogs(t)
}

// TestDefaultDBPath checks which directory is used on Linux.
func TestDefaultDBPath(t *testing.T) {
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		t.Skip("XDG_DATA_HOME is not used on this system")
	}
	home, data := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	fallback := filepath.Join(home, ".local", "share", "rabbit", "expenses.db")

	for _, tc := range []struct{ name, xdg, want string }{
		{"unset", "", fallback},
		{"absolute", data, filepath.Join(data, "rabbit", "expenses.db")},
		{"relative", "data", fallback},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("XDG_DATA_HOME", tc.xdg)
			if got, err := defaultDBPath(); err != nil || got != tc.want {
				t.Errorf("got %q, %v, want %q", got, err, tc.want)
			}
		})
	}
}

// TestLocateDefaultDB checks the default database can be created and then found again.
func TestLocateDefaultDB(t *testing.T) {
	logged := useTempHome(t)
	want, err := defaultDBPath()
	if err != nil {
		t.Fatal(err)
	}

	for _, message := range []string{"creating a new, empty one: " + want, "Using the database " + want} {
		logged.Reset()
		path, err := locateDB("")
		if err != nil || path != want {
			t.Fatalf("got %q, %v, want %q", path, err, want)
		}
		if !strings.Contains(logged.String(), message) {
			t.Errorf("log %q does not contain %q", logged, message)
		}
		if strings.Contains(logged.String(), "current directory") {
			t.Errorf("log mentions an old database that does not exist: %q", logged)
		}
		conn, err := openDB(path)
		if err != nil {
			t.Fatal(err)
		}
		conn.Close()
	}
}

// TestOldDatabaseIsPointedOut checks a database where 0.1.0 kept it is mentioned, left
// alone, and not mentioned again once the new one exists.
func TestOldDatabaseIsPointedOut(t *testing.T) {
	logged := useTempHome(t)
	if err := os.WriteFile("expenses.db", []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	old, err := filepath.Abs("expenses.db")
	if err != nil {
		t.Fatal(err)
	}

	path, err := locateDB("")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(logged.String(), "current directory: "+old) {
		t.Errorf("log does not mention %s: %q", old, logged)
	}
	if content, err := os.ReadFile(old); err != nil || string(content) != "old" {
		t.Errorf("old database changed to %q, %v", content, err)
	}

	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	logged.Reset()
	if _, err := locateDB(""); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(logged.String(), old) {
		t.Errorf("log still mentions the old database: %q", logged)
	}
}

// TestLocateChosenDB checks a chosen file is used without creating the default directory.
func TestLocateChosenDB(t *testing.T) {
	logged := useTempHome(t)
	want, err := filepath.Abs("chosen.db")
	if err != nil {
		t.Fatal(err)
	}
	if path, err := locateDB("chosen.db"); err != nil || path != want {
		t.Errorf("got %q, %v, want %q", path, err, want)
	}
	if !strings.Contains(logged.String(), "creating a new, empty one: "+want) {
		t.Errorf("log does not say the database is new: %q", logged)
	}

	unused, err := defaultDBPath()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Dir(unused)); !os.IsNotExist(err) {
		t.Errorf("default directory exists or cannot be checked: %v", err)
	}
}

// TestForeignKeysOnEveryConnection checks that newly opened pool connections also reject orphaned expenses.
func TestForeignKeysOnEveryConnection(t *testing.T) {
	app := newTestApp(t)
	ctx := t.Context()
	for i := range 2 {
		conn, err := app.db.Conn(ctx)
		if err != nil {
			t.Fatal(err)
		}
		// Hold both connections so the pool cannot reuse the first one.
		t.Cleanup(func() {
			if err := conn.Close(); err != nil {
				t.Error(err)
			}
		})
		_, err = conn.ExecContext(ctx, `INSERT INTO expense_items (name, timestamp, amount_cents, category_id)
			VALUES ('Lunch', '2026-01-01T12:00', 20, 999)`)
		if !isForeignKeyViolation(err) {
			t.Errorf("connection %d expected a foreign key violation, got %v", i, err)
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
