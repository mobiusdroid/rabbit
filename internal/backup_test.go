package internal

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestMigrationBackup checks that only schema changes replace the single pre-upgrade copy.
func TestMigrationBackup(t *testing.T) {
	path := legacyDatabase(t)
	backup := path + ".pre-migration.bak"
	logged := captureLogs(t)
	db, err := openDB(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("UPDATE categories SET name='Holiday' WHERE id=7"); err != nil {
		t.Fatal(err)
	}
	db.Close()
	if !strings.Contains(logged.String(), backup) {
		t.Errorf("backup location missing from log: %s", logged)
	}
	logged.Reset()
	db, err = openDB(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(logged.String(), backup) {
		t.Error("ordinary reopen made a backup")
	}
	checkSnapshot(t, backup, "SELECT c.name='Travel' AND amount=0.29 FROM categories c JOIN expense_items e ON c.id=e.category_id WHERE e.id=11")

	if _, err := db.Exec(`ALTER TABLE monthly_budget ADD COLUMN spent_cents INTEGER NOT NULL DEFAULT 999 CHECK(typeof(spent_cents) = 'integer' AND spent_cents >= 0);
		ALTER TABLE monthly_budget ADD COLUMN surplus_cents INTEGER NOT NULL DEFAULT 999 CHECK(typeof(surplus_cents) = 'integer' AND surplus_cents >= 0);
		ALTER TABLE monthly_budget ADD COLUMN deficit_cents INTEGER NOT NULL DEFAULT 999 CHECK(typeof(deficit_cents) = 'integer' AND deficit_cents >= 0);`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	db, err = openDB(path)
	if err != nil {
		t.Fatal(err)
	}
	app := &App{db: db}
	if app.countRows(t, "pragma_table_info('monthly_budget') WHERE name IN ('spent_cents','surplus_cents','deficit_cents')") != 0 {
		t.Error("obsolete balances survived migration")
	}
	app.checkBalance(t, "upgrade", "2026-01", 1, 0)
	db.Close()
	checkSnapshot(t, backup, `SELECT c.name='Holiday' AND amount_cents=29 AND
		EXISTS(SELECT 1 FROM monthly_budget WHERE spent_cents=999 AND surplus_cents=999 AND deficit_cents=999)
		FROM categories c JOIN expense_items e ON c.id=e.category_id WHERE e.id=11`)
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil || len(entries) != 2 {
		t.Errorf("expected only database and backup, got %v, %v", entries, err)
	}
}

// checkSnapshot opens path without running migrations and checks SQLite integrity and the boolean query for t.
func checkSnapshot(t *testing.T, path, query string) {
	t.Helper()
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var integrity string
	if err := db.QueryRow("PRAGMA integrity_check").Scan(&integrity); err != nil || integrity != "ok" {
		t.Fatalf("backup integrity: %s, %v", integrity, err)
	}
	var ok bool
	if err := db.QueryRow(query).Scan(&ok); err != nil || !ok {
		t.Fatalf("unexpected snapshot for %s: %v, %v", query, ok, err)
	}
}

// TestNoBackupOnInitialization checks creation and ordinary restarts skip the backup.
func TestNoBackupOnInitialization(t *testing.T) {
	path := filepath.Join(t.TempDir(), "new.db")
	for range 2 {
		db, err := openDB(path)
		if err != nil {
			t.Fatal(err)
		}
		db.Close()
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil || len(entries) != 1 {
		t.Errorf("expected only database, got %v, %v", entries, err)
	}
}

// TestBackupFailureStopsMigration blocks publication and checks no schema change or unfinished copy remains.
func TestBackupFailureStopsMigration(t *testing.T) {
	path := legacyDatabase(t)
	if err := os.Mkdir(path+".pre-migration.bak", 0700); err != nil {
		t.Fatal(err)
	}
	db, err := openDB(path)
	if err == nil {
		db.Close()
		t.Fatal("migration ran without a usable backup")
	}
	if !strings.Contains(err.Error(), "backup") {
		t.Fatal(err)
	}
	checkSnapshot(t, path, "SELECT amount=0.29 FROM expense_items WHERE id=11")
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil || len(entries) != 2 {
		t.Errorf("unexpected files after failure: %v, %v", entries, err)
	}
}

// TestBackupIncludesWAL checks committed rows still in SQLite's write-ahead log reach the backup.
func TestBackupIncludesWAL(t *testing.T) {
	path := legacyDatabase(t)
	writer, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	if _, err := writer.Exec("PRAGMA journal_mode=WAL; PRAGMA wal_autocheckpoint=0; UPDATE categories SET name='Flight' WHERE id=7"); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(path + "-wal"); err != nil || info.Size() == 0 {
		t.Fatal("expected a populated WAL")
	}
	db, err := openDB(path)
	if err != nil {
		t.Fatal(err)
	}
	db.Close()
	checkSnapshot(t, path+".pre-migration.bak", "SELECT name='Flight' FROM categories WHERE id=7")
}

// TestFailedSnapshotKeepsBackup simulates a read failure during replacement.
func TestFailedSnapshotKeepsBackup(t *testing.T) {
	path := legacyDatabase(t)
	db, err := openDB(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if err := backupDatabase(db, path); err == nil {
		t.Fatal("snapshot of closed database succeeded")
	}
	checkSnapshot(t, path+".pre-migration.bak", "SELECT amount=0.29 FROM expense_items WHERE id=11")
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil || len(entries) != 2 {
		t.Errorf("unexpected files after failed replacement: %v, %v", entries, err)
	}
}
