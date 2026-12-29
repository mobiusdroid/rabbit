package internal

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

// historyMonth returns the last chart entry for a window ending in month
// (YYYY-MM). It fails t if the queries fail or the month was never recorded.
func (app *App) historyMonth(t *testing.T, month string) HistoryMonth {
	t.Helper()
	start, err := time.Parse("2006-01", month)
	if err != nil {
		t.Fatal(err)
	}
	slots := monthSlots(start)
	trends, _, err := loadCategoryTrends(app.db, slots)
	if err != nil {
		t.Fatal(err)
	}
	history, err := loadHistory(app.db, slots, trends)
	if err != nil {
		t.Fatal(err)
	}
	m := history[len(history)-1]
	if !m.Recorded {
		t.Fatalf("%s missing from history", month)
	}
	return m
}

// checkBalance reports a failure in t if the balance for month after step
// differs from wantSurplus or wantDeficit in cents.
func (app *App) checkBalance(t *testing.T, step, month string, wantSurplus, wantDeficit Money) {
	t.Helper()
	m := app.historyMonth(t, month)
	if m.Surplus != wantSurplus || m.Deficit != wantDeficit {
		t.Errorf("%s: got surplus %v and deficit %v for %s, want %v and %v", step, m.Surplus, m.Deficit, month, wantSurplus, wantDeficit)
	}
}

// TestCalculatedBalance checks every kind of change affects the next read.
func TestCalculatedBalance(t *testing.T) {
	app := newTestApp(t)
	month := currentMonth()
	if w := post(app.setBudgetHandler, url.Values{"month": {earlierMonth()}, "amount": {"50"}}); w.Code != http.StatusSeeOther {
		t.Fatal(w.Code)
	}
	expense := func(id, month, amount string) url.Values {
		return url.Values{
			"id": {id}, "name": {"Gum"}, "timestamp": {month + "-01T00:00"}, "amount": {amount}, "category_id": {"1"},
		}
	}

	post(app.addExpenseItemHandler, expense("", month, "0.1"))
	post(app.setBudgetHandler, url.Values{"month": {currentMonth()}, "amount": {"0.3"}})
	app.checkBalance(t, "set budget", month, 20, 0)
	app.checkBalance(t, "set budget", earlierMonth(), 5000, 0)

	post(app.addExpenseItemHandler, expense("", month, "0.2"))
	app.checkBalance(t, "spend exactly", month, 0, 0)

	post(app.addExpenseItemHandler, expense("", month, "20"))
	app.checkBalance(t, "overspend", month, 0, 2000)

	post(app.editExpenseItemHandler, expense("3", earlierMonth(), "60"))
	app.checkBalance(t, "move to another month", month, 0, 0)
	app.checkBalance(t, "move to another month", earlierMonth(), 0, 1000)

	post(app.deleteExpenseItemHandler, url.Values{"id": {"3"}})
	app.checkBalance(t, "delete", earlierMonth(), 5000, 0)

	post(app.setBudgetHandler, url.Values{"month": {currentMonth()}, "amount": {"0.1"}})
	app.checkBalance(t, "lower budget", month, 0, 20)
}

// TestExpenseWithoutBudget checks spending is recorded before a budget is set.
func TestExpenseWithoutBudget(t *testing.T) {
	app := newTestApp(t)
	month := currentMonth()
	expense := func(month string) url.Values {
		return url.Values{
			"id": {"1"}, "name": {"Gum"}, "timestamp": {month + "-01T00:00"}, "amount": {"20"}, "category_id": {"1"},
		}
	}

	post(app.addExpenseItemHandler, expense(month))
	app.checkBalance(t, "add", month, 0, 0)
	if m := app.historyMonth(t, month); m.HasBudget || m.Spent != 2000 {
		t.Errorf("unexpected unbudgeted spending: %+v", m)
	}

	post(app.setBudgetHandler, url.Values{"month": {currentMonth()}, "amount": {"100"}})
	app.checkBalance(t, "set budget", month, 8000, 0)

	post(app.editExpenseItemHandler, expense(earlierMonth()))
	app.checkBalance(t, "move to another month", month, 10000, 0)
	app.checkBalance(t, "move to another month", earlierMonth(), 0, 0)
	for range 2 {
		w := post(app.deleteExpenseItemHandler, url.Values{"id": {"1"}})
		if w.Code != http.StatusSeeOther {
			t.Fatalf("delete returned %d", w.Code)
		}
	}
	if m := app.historyMonth(t, earlierMonth()); m.HasBudget || m.Spent != 0 {
		t.Errorf("unexpected history after deleting the last expense: %+v", m)
	}
}

// TestLiveSpending checks direct edits affect history without reopening the database.
func TestLiveSpending(t *testing.T) {
	app := newTestApp(t)
	month := currentMonth()
	post(app.setBudgetHandler, url.Values{"month": {month}, "amount": {"10"}})
	if _, err := app.db.Exec(`INSERT INTO expense_items (name, timestamp, amount_cents, category_id)
		VALUES ('Fare', ?1 || '-01T00:00', 650, 1), ('Lunch', ?1 || '-02T00:00', 400, 2)`, month); err != nil {
		t.Fatal(err)
	}
	app.checkBalance(t, "insert", month, 0, 50)
	if _, err := app.db.Exec("UPDATE expense_items SET amount_cents = 100 WHERE name = 'Lunch'"); err != nil {
		t.Fatal(err)
	}
	app.checkBalance(t, "edit", month, 250, 0)
}

// TestBalanceMoveRollback checks a failed history insert rolls back the edit.
func TestBalanceMoveRollback(t *testing.T) {
	app := newTestApp(t)
	current, earlier := currentMonth(), earlierMonth()
	values := url.Values{"id": {"1"}, "name": {"Lunch"}, "timestamp": {current + "-01T00:00"}, "amount": {"10"}, "category_id": {"1"}}
	if w := post(app.addExpenseItemHandler, values); w.Code != http.StatusSeeOther {
		t.Fatal(w.Code)
	}
	if _, err := app.db.Exec(`CREATE TRIGGER fail_history BEFORE INSERT ON monthly_budget BEGIN SELECT RAISE(ABORT, 'failed history'); END`); err != nil {
		t.Fatal(err)
	}
	values.Set("timestamp", earlier+"-01T00:00")
	values.Set("amount", "20")
	logged := captureLogs(t)
	w := post(app.editExpenseItemHandler, values)
	if w.Code != http.StatusInternalServerError || strings.Contains(w.Body.String(), "failed history") {
		t.Fatalf("unexpected response: %d %q", w.Code, w.Body.String())
	}
	if !strings.Contains(logged.String(), "save expense") || !strings.Contains(logged.String(), "failed history") {
		t.Errorf("missing history failure in log: %q", logged.String())
	}
	form, err := loadExpenseForm(app.db, 1)
	if err != nil || form.Timestamp != current+"-01T00:00" || form.Amount != "10.00" {
		t.Fatalf("got expense %+v, %v", form, err)
	}
	if app.countRows(t, "monthly_budget") != 1 || app.historyMonth(t, current).Spent != 1000 {
		t.Error("failed move changed monthly spending or left a new history row")
	}
}
