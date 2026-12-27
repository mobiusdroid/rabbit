package internal

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// checkBalance reports an error unless month has the given surplus and deficit.
func (app *App) checkBalance(t *testing.T, step, month string, wantSurplus, wantDeficit Money) {
	t.Helper()
	var surplus, deficit Money
	err := app.db.QueryRow("SELECT surplus_cents, deficit_cents FROM monthly_budget WHERE month = ?", month).Scan(&surplus, &deficit)
	if err != nil {
		t.Fatal(err)
	}
	if surplus != wantSurplus || deficit != wantDeficit {
		t.Errorf("%s: got surplus %v and deficit %v for %s, want %v and %v", step, surplus, deficit, month, wantSurplus, wantDeficit)
	}
}

// TestBalanceIsSaved checks every kind of change updates the surplus and deficit.
func TestBalanceIsSaved(t *testing.T) {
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
	var spent Money
	if err := app.db.QueryRow("SELECT spent_cents FROM monthly_budget WHERE month = ? AND NOT has_budget", month).Scan(&spent); err != nil || spent != 2000 {
		t.Errorf("got spending %v, %v, want 2000 cents", spent, err)
	}

	post(app.setBudgetHandler, url.Values{"month": {currentMonth()}, "amount": {"100"}})
	app.checkBalance(t, "set budget", month, 8000, 0)

	post(app.editExpenseItemHandler, expense(earlierMonth()))
	app.checkBalance(t, "move to another month", month, 10000, 0)
	app.checkBalance(t, "move to another month", earlierMonth(), 0, 0)
	if n := app.countRows(t, "monthly_budget"); n != 2 {
		t.Errorf("got %d budgets, want 2", n)
	}
}

// TestBalanceUpdateScope checks which months are actually recalculated, including unchanged totals.
func TestBalanceUpdateScope(t *testing.T) {
	app := newTestApp(t)
	current, earlier := currentMonth(), earlierMonth()
	// Observing writes catches a full rebuild even if every unrelated value stays correct.
	if _, err := app.db.Exec(`
		INSERT INTO monthly_budget (month, amount_cents) VALUES ('2000-01', 10000), (?, 5000);
		CREATE TABLE balance_updates (month TEXT);
		CREATE TRIGGER log_balance AFTER UPDATE OF spent_cents ON monthly_budget
		BEGIN INSERT INTO balance_updates VALUES (NEW.month); END`, current); err != nil {
		t.Fatal(err)
	}
	expense := func(month, amount string) url.Values {
		return url.Values{"id": {"1"}, "name": {"Lunch"}, "timestamp": {month + "-01T00:00"}, "amount": {amount}, "category_id": {"1"}}
	}
	for _, tc := range []struct {
		step    string
		handler http.HandlerFunc
		values  url.Values
		want    string
	}{
		{"add", app.addExpenseItemHandler, expense(current, "10"), current},
		{"edit", app.editExpenseItemHandler, expense(current, "15"), current},
		{"move", app.editExpenseItemHandler, expense(earlier, "20"), earlier + "," + current},
		{"budget", app.setBudgetHandler, url.Values{"month": {earlier}, "amount": {"30"}}, earlier},
		{"delete", app.deleteExpenseItemHandler, url.Values{"id": {"1"}}, earlier},
		{"already deleted", app.deleteExpenseItemHandler, url.Values{"id": {"1"}}, ""},
	} {
		if _, err := app.db.Exec("DELETE FROM balance_updates"); err != nil {
			t.Fatal(err)
		}
		if w := post(tc.handler, tc.values); w.Code != http.StatusSeeOther {
			t.Fatalf("%s: got status %d, %s", tc.step, w.Code, w.Body.String())
		}
		var got string
		if err := app.db.QueryRow("SELECT COALESCE(group_concat(month ORDER BY month), '') FROM balance_updates").Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != tc.want {
			t.Errorf("%s: recalculated %q, want %q", tc.step, got, tc.want)
		}
	}
	app.checkBalance(t, "original month", current, 5000, 0)
	app.checkBalance(t, "destination", earlier, 3000, 0)
}

// TestBalanceMoveRollback checks a failed recalculation rolls back the expense and both months.
func TestBalanceMoveRollback(t *testing.T) {
	app := newTestApp(t)
	current, earlier := currentMonth(), earlierMonth()
	values := url.Values{"id": {"1"}, "name": {"Lunch"}, "timestamp": {current + "-01T00:00"}, "amount": {"10"}, "category_id": {"1"}}
	if w := post(app.addExpenseItemHandler, values); w.Code != http.StatusSeeOther {
		t.Fatal(w.Code)
	}
	if _, err := app.db.Exec(`CREATE TRIGGER fail_balance BEFORE UPDATE OF spent_cents ON monthly_budget
		WHEN NEW.spent_cents = 2000 BEGIN SELECT RAISE(ABORT, 'failed balance'); END`); err != nil {
		t.Fatal(err)
	}
	values.Set("timestamp", earlier+"-01T00:00")
	values.Set("amount", "20")
	logged := captureLogs(t)
	w := post(app.editExpenseItemHandler, values)
	if w.Code != http.StatusInternalServerError || strings.Contains(w.Body.String(), "failed balance") {
		t.Fatalf("unexpected response: %d %q", w.Code, w.Body.String())
	}
	if !strings.Contains(logged.String(), "edit expense") || !strings.Contains(logged.String(), "failed balance") {
		t.Errorf("missing balance failure in log: %q", logged.String())
	}
	form, err := loadExpenseForm(app.db, 1)
	if err != nil || form.Timestamp != current+"-01T00:00" || form.Amount != "10.00" {
		t.Fatalf("got expense %+v, %v", form, err)
	}
	if app.countRows(t, "monthly_budget") != 1 || app.countRows(t, "monthly_budget WHERE spent_cents = 1000") != 1 {
		t.Error("failed move changed monthly spending or left a new history row")
	}
}
