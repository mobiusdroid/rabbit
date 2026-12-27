package internal

import (
	"net/url"
	"strings"
	"testing"
	"time"
)

// TestLoadHistory checks the 12 month range and the totals, across a year boundary.
func TestLoadHistory(t *testing.T) {
	app := newTestApp(t)
	if _, err := app.db.Exec(`INSERT INTO monthly_budget (month, amount_cents, spent_cents, surplus_cents, deficit_cents) VALUES
		('2025-03', 1, 1, 0, 0), ('2025-04', 10000, 7450, 2550, 0), ('2026-03', 10000, 12000, 0, 2000), ('2026-04', 1, 1, 0, 0)`); err != nil {
		t.Fatal(err)
	}
	months, err := loadHistory(app.db, monthSlots(time.Date(2026, 3, 31, 12, 0, 0, 0, time.UTC)))
	if err != nil {
		t.Fatal(err)
	}
	if len(months) != 12 {
		t.Fatalf("got %d months, want 12", len(months))
	}
	for i, m := range months {
		if want := time.Date(2025, time.Month(4+i), 1, 0, 0, 0, 0, time.UTC); !m.Start.Equal(want) {
			t.Errorf("month %d starts %v, want %v", i, m.Start, want)
		}
		if want := i == 0 || i == 11; m.Recorded != want {
			t.Errorf("month %d: got recorded %v, want %v", i, m.Recorded, want)
		}
	}
	if months[0].Spent != 7450 || months[11].Spent != 12000 {
		t.Errorf("got totals %v and %v, want 7450 and 12000", months[0].Spent, months[11].Spent)
	}
}

// TestHistoryIsShown checks the chart appears on the page once there is data.
func TestHistoryIsShown(t *testing.T) {
	app := newTestApp(t)
	if home := app.getHome(); !strings.Contains(home, "Nothing to show yet") || strings.Contains(home, `class="plot"`) {
		t.Error("empty page should show a message instead of the chart")
	}
	post(app.addExpenseItemHandler, url.Values{
		"name": {"Gum"}, "timestamp": {currentMonth() + "-01T00:00"}, "amount": {"30"}, "category_id": {"1"},
	})
	if home := app.getHome(); !strings.Contains(home, `<path class="no-budget"`) || strings.Contains(home, `class="budget-line"`) {
		t.Error("a month without a budget should have a gray bar and no budget line")
	} else if !strings.Contains(strings.Join(strings.Fields(home), " "), "<td>None</td> <td>$30.00</td> <td>–</td> <td>–</td>") {
		t.Error("a month without a budget should show a dash as its deficit")
	}
	post(app.setBudgetHandler, url.Values{"month": {currentMonth()}, "amount": {"20"}})
	home := app.getHome()
	for _, want := range []string{`<path class="spent"`, `<path class="over"`, `class="budget-line"`, `<i class="over"></i>Deficit</span> <span>$10.00</span>`, "<td>$10.00</td>"} {
		if !strings.Contains(home, want) {
			t.Errorf("page is missing %s", want)
		}
	}
}
