package internal

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

// TestMoney checks decimal input and two-place output without a float conversion.
func TestMoney(t *testing.T) {
	for _, tc := range []struct {
		input   string
		cents   Money
		display string
	}{
		{"0", 0, "0.00"}, {".01", 1, "0.01"}, {"000.5", 50, "0.50"},
		{"0.29", 29, "0.29"}, {"10.10", 1010, "10.10"}, {"99999999.99", 9999999999, "99999999.99"},
	} {
		got, msg := parseAmount(tc.input)
		if msg != "" || got != tc.cents || formatAmount(got) != tc.display {
			t.Errorf("%q: got %d cents, %q, error %q", tc.input, got, formatAmount(got), msg)
		}
	}
	for _, value := range []string{"", ".", "1.", "1.234", "-1", "1e2", "100000000", strings.Repeat("9", 100)} {
		if _, msg := parseAmount(value); msg == "" {
			t.Errorf("accepted %q", value)
		}
	}
	if got := formatAmount(9007199254740993); got != "90071992547409.93" {
		t.Errorf("lost precision formatting large total: %s", got)
	}
}

// TestCentBalances exercises form saves, edits, totals, chart data and formatting across a one-cent deficit.
func TestCentBalances(t *testing.T) {
	app := newTestApp(t)
	month := currentMonth()
	post(app.setBudgetHandler, url.Values{"month": {month}, "amount": {".30"}})
	values := url.Values{"name": {"Lunch"}, "category_id": {"2"}, "timestamp": {month + "-01T12:00"}}
	for _, amount := range []string{".29", ".01"} {
		values.Set("amount", amount)
		if w := post(app.addExpenseItemHandler, values); w.Code != http.StatusSeeOther {
			t.Fatal(w.Code)
		}
	}
	app.checkBalance(t, "exact", month, 0, 0)
	if form, err := loadExpenseForm(app.db, 1); err != nil || form.Amount != "0.29" {
		t.Fatalf("edit form amount %q, %v", form.Amount, err)
	}
	values.Set("id", "2")
	values.Set("amount", ".02")
	if w := post(app.editExpenseItemHandler, values); w.Code != http.StatusSeeOther {
		t.Fatal(w.Code)
	}
	app.checkBalance(t, "edited", month, 0, 1)
	slots := monthSlots(time.Now())
	trends, _, err := loadCategoryTrends(app.db, slots)
	if err != nil || len(trends) != 2 || trends[1].Total != 31 || trends[1].Spent[len(slots)-1] != 31 {
		t.Errorf("unexpected trends: %+v, %v", trends, err)
	}
	history, err := loadHistory(app.db, slots, trends)
	if err != nil {
		t.Fatal(err)
	}
	last := history[len(slots)-1]
	if last.Budget != 30 || last.Spent != 31 || last.Deficit != 1 {
		t.Errorf("unexpected history: %+v", last)
	}
	home := app.getHome()
	for _, want := range []string{"$0.31</strong> of $0.30 budget", "$0.01 over budget", "$0.29</td>", "$0.31</span>"} {
		if !strings.Contains(home, want) {
			t.Errorf("missing %s", want)
		}
	}
}

// TestCentConstraints checks SQLite rejects non-integer cents and out-of-range entries.
func TestCentConstraints(t *testing.T) {
	app := newTestApp(t)
	for _, amount := range []any{0.5, "bad", -1, maxAmount + 1} {
		if _, err := app.db.Exec("INSERT INTO expense_items (name, timestamp, amount_cents, category_id) VALUES ('Bus', '2026-01-01T00:00', ?, 1)", amount); err == nil {
			t.Errorf("accepted expense %v", amount)
		}
		if _, err := app.db.Exec("INSERT INTO monthly_budget (month, amount_cents) VALUES ('2026-01', ?)", amount); err == nil {
			t.Errorf("accepted budget %v", amount)
		}
	}
}
