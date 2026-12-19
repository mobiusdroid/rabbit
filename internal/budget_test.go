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
	setupDB(t)
	for _, amount := range []string{"100", "250.50"} {
		if w := post(setBudgetHandler, url.Values{"amount": {amount}}); w.Code != http.StatusSeeOther {
			t.Fatalf("got status %d, want %d", w.Code, http.StatusSeeOther)
		}
	}
	var month string
	var amount float64
	if err := db.QueryRow("SELECT month, amount FROM monthly_budget").Scan(&month, &amount); err != nil {
		t.Fatal(err)
	}
	if want := time.Now().Format("2006-01"); month != want || amount != 250.50 {
		t.Errorf("got %s %.2f, want %s 250.50", month, amount, want)
	}
	if n := countRows(t, "monthly_budget"); n != 1 {
		t.Errorf("got %d budgets, want 1", n)
	}
}

// TestInvalidBudgetIsRejected checks bad input is redisplayed and the saved budget kept.
func TestInvalidBudgetIsRejected(t *testing.T) {
	setupDB(t)
	post(setBudgetHandler, url.Values{"amount": {"100"}})
	w := post(setBudgetHandler, url.Values{"amount": {"-5"}})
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
			setupDB(t)
			for _, amount := range []string{"0.1", "0.2"} {
				post(addExpenseItemHandler, url.Values{
					"name": {"Gum"}, "timestamp": {time.Now().Format("2006-01-02T15:04")}, "amount": {amount}, "category_id": {"1"},
				})
			}
			post(setBudgetHandler, url.Values{"amount": {tc.budget}})
			if !strings.Contains(getHome(), tc.want) {
				t.Errorf("page is missing %q", tc.want)
			}
		})
	}
}

// TestOtherMonthsBudgetIsIgnored checks a budget applies only to its own month.
func TestOtherMonthsBudgetIsIgnored(t *testing.T) {
	setupDB(t)
	if _, err := db.Exec("INSERT INTO monthly_budget (month, amount) VALUES ('2000-01', 777)"); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(getHome(), "777") {
		t.Error("page shows another month's budget")
	}
}

// TestBudgetForUnknownMonthIsRefused checks a bad month cannot change any budget.
func TestBudgetForUnknownMonthIsRefused(t *testing.T) {
	setupDB(t)
	for _, month := range []string{"2000-01", "x"} {
		if w := post(setBudgetHandler, url.Values{"amount": {"5"}, "month": {month}}); w.Code != http.StatusBadRequest {
			t.Errorf("month %s: got status %d, want %d", month, w.Code, http.StatusBadRequest)
		}
	}
	if n := countRows(t, "monthly_budget"); n != 0 {
		t.Errorf("got %d budgets, want 0", n)
	}
}

// checkBalance reports an error unless month has the given surplus and deficit.
func checkBalance(t *testing.T, step, month string, wantSurplus, wantDeficit float64) {
	t.Helper()
	var surplus, deficit float64
	err := db.QueryRow("SELECT surplus, deficit FROM monthly_budget WHERE month = ?", month).Scan(&surplus, &deficit)
	if err != nil {
		t.Fatal(err)
	}
	if surplus != wantSurplus || deficit != wantDeficit {
		t.Errorf("%s: got surplus %v and deficit %v for %s, want %v and %v", step, surplus, deficit, month, wantSurplus, wantDeficit)
	}
}

// TestBalanceIsSaved checks every kind of change updates the surplus and deficit.
func TestBalanceIsSaved(t *testing.T) {
	setupDB(t)
	month := currentMonth()
	if _, err := db.Exec("INSERT INTO monthly_budget (month, amount) VALUES (?, 50)", earlierMonth()); err != nil {
		t.Fatal(err)
	}
	expense := func(id, month, amount string) url.Values {
		return url.Values{
			"id": {id}, "name": {"Gum"}, "timestamp": {month + "-01T00:00"}, "amount": {amount}, "category_id": {"1"},
		}
	}

	post(addExpenseItemHandler, expense("", month, "0.1"))
	post(setBudgetHandler, url.Values{"amount": {"0.3"}})
	checkBalance(t, "set budget", month, 0.2, 0)
	checkBalance(t, "set budget", earlierMonth(), 50, 0)

	post(addExpenseItemHandler, expense("", month, "0.2"))
	checkBalance(t, "spend exactly", month, 0, 0)

	post(addExpenseItemHandler, expense("", month, "20"))
	checkBalance(t, "overspend", month, 0, 20)

	post(editExpenseItemHandler, expense("3", earlierMonth(), "60"))
	checkBalance(t, "move to another month", month, 0, 0)
	checkBalance(t, "move to another month", earlierMonth(), 0, 10)

	post(deleteExpenseItemHandler, url.Values{"id": {"3"}})
	checkBalance(t, "delete", earlierMonth(), 50, 0)

	post(setBudgetHandler, url.Values{"amount": {"0.1"}})
	checkBalance(t, "lower budget", month, 0, 0.2)
}

// TestExpenseWithoutBudget checks a month's first expense creates a budget of 0,
// which setting a budget later replaces.
func TestExpenseWithoutBudget(t *testing.T) {
	setupDB(t)
	month := currentMonth()
	expense := func(month string) url.Values {
		return url.Values{
			"id": {"1"}, "name": {"Gum"}, "timestamp": {month + "-01T00:00"}, "amount": {"20"}, "category_id": {"1"},
		}
	}

	post(addExpenseItemHandler, expense(month))
	checkBalance(t, "add", month, 0, 20)
	var amount float64
	if err := db.QueryRow("SELECT amount FROM monthly_budget WHERE month = ?", month).Scan(&amount); err != nil || amount != 0 {
		t.Errorf("got amount %v, %v, want 0", amount, err)
	}

	post(setBudgetHandler, url.Values{"amount": {"100"}})
	checkBalance(t, "set budget", month, 80, 0)

	post(editExpenseItemHandler, expense(earlierMonth()))
	checkBalance(t, "move to another month", month, 100, 0)
	checkBalance(t, "move to another month", earlierMonth(), 0, 20)
	if n := countRows(t, "monthly_budget"); n != 2 {
		t.Errorf("got %d budgets, want 2", n)
	}
}
