package internal

import "testing"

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
