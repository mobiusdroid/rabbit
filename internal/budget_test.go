package internal

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// TestSetBudget checks saving twice keeps one row, for the current month.
func TestSetBudget(t *testing.T) {
	app := newTestApp(t)
	month := currentMonth()
	app.setBudget(t, month, "100")
	app.setBudget(t, month, "250.50")
	var amount Money
	if err := app.db.QueryRow("SELECT amount_cents FROM monthly_budget WHERE month = ? AND has_budget", month).Scan(&amount); err != nil || amount != 25050 {
		t.Errorf("got %d cents, %v, want 25050", amount, err)
	}
	if n := app.countRows(t, "monthly_budget"); n != 1 {
		t.Errorf("got %d budgets, want 1", n)
	}
}

// TestInvalidBudgetIsRejected checks bad input is redisplayed and the saved budget kept.
func TestInvalidBudgetIsRejected(t *testing.T) {
	app := newTestApp(t)
	app.setBudget(t, currentMonth(), "100")
	w := post(app.setBudgetHandler, url.Values{"month": {currentMonth()}, "amount": {"-5"}})
	if w.Code != http.StatusUnprocessableEntity {
		t.Errorf("got status %d, want %d", w.Code, http.StatusUnprocessableEntity)
	}
	assertContains(t, w.Body.String(), `value="-5"`, `<small id="budget-amount-error">`, "of $100.00 budget")
}

// TestBudgetSummary checks the remaining and overspent amounts on the home page.
func TestBudgetSummary(t *testing.T) {
	app := newTestApp(t)
	month := currentMonth()
	app.addExpense(t, month, "Gum", "0.1", 1)
	app.addExpense(t, month, "Gum", "0.2", 1)
	for _, tc := range []struct{ budget, want string }{
		{"1", "$0.70 remaining"}, {"0.3", "$0.00 remaining"}, {"0.2", "$0.10 over budget"},
	} {
		app.setBudget(t, month, tc.budget)
		assertContains(t, app.getHome(t), tc.want)
	}
}

// TestOtherMonthsBudgetIsIgnored checks a budget applies only to its own month.
func TestOtherMonthsBudgetIsIgnored(t *testing.T) {
	app := newTestApp(t)
	mustExec(t, app.db, "INSERT INTO monthly_budget (month, amount_cents) VALUES ('2000-01', 77700)")
	if strings.Contains(app.getHome(t), "777.00") {
		t.Error("page shows another month's budget")
	}
}

// TestInvalidBudgetMonth checks rejected months cannot create or overwrite a budget.
func TestInvalidBudgetMonth(t *testing.T) {
	app := newTestApp(t)
	app.setBudget(t, currentMonth(), "75")
	for _, values := range []url.Values{
		{"amount": {"5"}}, {"amount": {"5"}, "month": {""}},
		{"amount": {"5"}, "month": {"x"}}, {"amount": {"5"}, "month": {"2000-01"}},
	} {
		if w := post(app.setBudgetHandler, values); w.Code != http.StatusBadRequest {
			t.Errorf("%s: got status %d, want 400", values.Encode(), w.Code)
		}
		if app.countRows(t, "monthly_budget") != 1 || !strings.Contains(app.getHome(t), "of $75.00 budget") {
			t.Fatalf("%s changed the saved budgets", values.Encode())
		}
	}
}

// TestZeroBudget checks the summary and history distinguish an unset budget from an explicit zero.
func TestZeroBudget(t *testing.T) {
	app := newTestApp(t)
	month := currentMonth()
	app.addExpense(t, month, "Lunch", "20", 1)
	if home := app.getHome(t); strings.Contains(home, "over budget</strong>") || !strings.Contains(home, "<td>None</td>") ||
		!strings.Contains(home, "<td>$20.00</td>") {
		t.Error("unbudgeted spending should appear without a deficit")
	}
	app.checkBalance(t, "unset", month, 0, 0)
	app.setBudget(t, month, "0")
	app.checkBalance(t, "zero", month, 0, 2000)
	home := app.getHome(t)
	assertContains(t, home, "of $0.00 budget", "$20.00 over budget", `<path class="over"`, "<td>$0.00</td>",
		"Deficit</span> <span>$20.00</span>")
	if strings.Contains(home, "<td>None</td>") || strings.Contains(home, `<path class="no-budget"`) {
		t.Error("explicit zero shown as unset")
	}
}

// TestZeroBudgetWithoutSpending checks a zero budget is visible even when the chart has no positive values.
func TestZeroBudgetWithoutSpending(t *testing.T) {
	app := newTestApp(t)
	app.setBudget(t, currentMonth(), "0")
	assertContains(t, app.getHome(t), "of $0.00 budget", "<td>$0.00</td>")
}
