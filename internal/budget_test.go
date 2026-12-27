package internal

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

// TestSetBudget checks saving twice keeps one row, for the current month.
func TestSetBudget(t *testing.T) {
	app := newTestApp(t)
	for _, amount := range []string{"100", "250.50"} {
		if w := post(app.setBudgetHandler, url.Values{"month": {currentMonth()}, "amount": {amount}}); w.Code != http.StatusSeeOther {
			t.Fatalf("got status %d, want %d", w.Code, http.StatusSeeOther)
		}
	}
	var month string
	var amount Money
	if err := app.db.QueryRow("SELECT month, amount_cents FROM monthly_budget").Scan(&month, &amount); err != nil {
		t.Fatal(err)
	}
	if want := time.Now().Format("2006-01"); month != want || amount != 25050 {
		t.Errorf("got %s %d cents, want %s 25050", month, amount, want)
	}
	if n := app.countRows(t, "monthly_budget"); n != 1 {
		t.Errorf("got %d budgets, want 1", n)
	}
}

// TestInvalidBudgetIsRejected checks bad input is redisplayed and the saved budget kept.
func TestInvalidBudgetIsRejected(t *testing.T) {
	app := newTestApp(t)
	post(app.setBudgetHandler, url.Values{"month": {currentMonth()}, "amount": {"100"}})
	w := post(app.setBudgetHandler, url.Values{"month": {currentMonth()}, "amount": {"-5"}})
	if w.Code != http.StatusUnprocessableEntity {
		t.Errorf("got status %d, want %d", w.Code, http.StatusUnprocessableEntity)
	}
	for _, want := range []string{`value="-5"`, `<small id="budget-amount-error">`, "of $100.00 budget"} {
		if !strings.Contains(w.Body.String(), want) {
			t.Errorf("page is missing %s", want)
		}
	}
}

// TestBudgetSummary checks the remaining and overspent amounts on the home page.
func TestBudgetSummary(t *testing.T) {
	for name, tc := range map[string]struct {
		budget, want string
	}{
		"under":         {"1", "$0.70 remaining"},
		"exactly spent": {"0.3", "$0.00 remaining"},
		"over":          {"0.2", "$0.10 over budget"},
	} {
		t.Run(name, func(t *testing.T) {
			app := newTestApp(t)
			for _, amount := range []string{"0.1", "0.2"} {
				post(app.addExpenseItemHandler, url.Values{
					"name": {"Gum"}, "timestamp": {time.Now().Format("2006-01-02T15:04")}, "amount": {amount}, "category_id": {"1"},
				})
			}
			post(app.setBudgetHandler, url.Values{"month": {currentMonth()}, "amount": {tc.budget}})
			if !strings.Contains(app.getHome(), tc.want) {
				t.Errorf("page is missing %q", tc.want)
			}
		})
	}
}

// TestOtherMonthsBudgetIsIgnored checks a budget applies only to its own month.
func TestOtherMonthsBudgetIsIgnored(t *testing.T) {
	app := newTestApp(t)
	if _, err := app.db.Exec("INSERT INTO monthly_budget (month, amount_cents) VALUES ('2000-01', 77700)"); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(app.getHome(), "777.00") {
		t.Error("page shows another month's budget")
	}
}

// TestBudgetForUnknownMonthIsRefused checks a bad month cannot change any budget.
func TestBudgetForUnknownMonthIsRefused(t *testing.T) {
	app := newTestApp(t)
	for _, month := range []string{"2000-01", "x"} {
		if w := post(app.setBudgetHandler, url.Values{"amount": {"5"}, "month": {month}}); w.Code != http.StatusBadRequest {
			t.Errorf("month %s: got status %d, want %d", month, w.Code, http.StatusBadRequest)
		}
	}
	if n := app.countRows(t, "monthly_budget"); n != 0 {
		t.Errorf("got %d budgets, want 0", n)
	}
}

// TestMissingBudgetMonth checks that an omitted or empty month cannot overwrite the current budget.
func TestMissingBudgetMonth(t *testing.T) {
	app := newTestApp(t)
	post(app.setBudgetHandler, url.Values{"month": {currentMonth()}, "amount": {"75"}})
	for _, values := range []url.Values{{"amount": {"5"}}, {"month": {""}, "amount": {"5"}}} {
		if w := post(app.setBudgetHandler, values); w.Code != http.StatusBadRequest {
			t.Errorf("got status %d, want 400", w.Code)
		}
		if b, err := loadBudget(app.db, currentMonth()); err != nil || !b.Valid || b.V != 7500 {
			t.Fatalf("got budget %v, %v, want 7500 cents", b, err)
		}
	}
}

// TestZeroBudget checks the summary and history distinguish an unset budget from an explicit zero.
func TestZeroBudget(t *testing.T) {
	app := newTestApp(t)
	month := currentMonth()
	post(app.addExpenseItemHandler, url.Values{
		"name": {"Lunch"}, "timestamp": {month + "-01T12:00"}, "amount": {"20"}, "category_id": {"1"},
	})
	if b, err := loadBudget(app.db, month); err != nil || b.Valid {
		t.Errorf("got budget %v, %v, want unset", b, err)
	}
	if home := app.getHome(); strings.Contains(home, "over budget</strong>") || !strings.Contains(home, "<td>None</td>") ||
		!strings.Contains(home, "<td>$20.00</td>") {
		t.Error("unbudgeted spending should appear without a deficit")
	}
	app.checkBalance(t, "unset", month, 0, 0)
	if w := post(app.setBudgetHandler, url.Values{"month": {month}, "amount": {"0"}}); w.Code != http.StatusSeeOther {
		t.Fatal(w.Code)
	}
	app.checkBalance(t, "zero", month, 0, 2000)
	home := app.getHome()
	for _, want := range []string{"of $0.00 budget", "$20.00 over budget", `<path class="over"`, "<td>$0.00</td>", "Deficit</span> <span>$20.00</span>"} {
		if !strings.Contains(home, want) {
			t.Errorf("missing %q", want)
		}
	}
	if strings.Contains(home, "<td>None</td>") || strings.Contains(home, `<path class="no-budget"`) {
		t.Error("explicit zero shown as unset")
	}
}

// TestZeroBudgetWithoutSpending checks a zero budget is visible even when the chart has no positive values.
func TestZeroBudgetWithoutSpending(t *testing.T) {
	app := newTestApp(t)
	post(app.setBudgetHandler, url.Values{"month": {currentMonth()}, "amount": {"0"}})
	if home := app.getHome(); !strings.Contains(home, "of $0.00 budget") || !strings.Contains(home, "<td>$0.00</td>") {
		t.Error("missing zero budget in summary or history")
	}
}
