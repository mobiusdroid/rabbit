package internal

import (
	"strings"
	"testing"
	"time"
)

// TestLoadHistory checks budgets and spending at both ends of a year of history.
func TestLoadHistory(t *testing.T) {
	app := newTestApp(t)
	mustExec(t, app.db, `INSERT INTO monthly_budget (month, amount_cents) VALUES
		('2025-03', 1), ('2025-04', 10000), ('2026-03', 9000), ('2026-04', 1)`)
	slots := monthSlots(time.Date(2026, 3, 31, 12, 0, 0, 0, time.UTC))
	trends := []CategoryTrend{
		{Spent: []Money{0: 7000, 11: 8000}},
		{Spent: []Money{0: 450, 11: 4000}},
	}
	months, err := loadHistory(app.db, slots, trends)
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
		if want := i == 0 || i == 11; m.Recorded != want || m.HasBudget != want {
			t.Errorf("month %d: recorded %v, budget set %v, want both %v", i, m.Recorded, m.HasBudget, want)
		}
	}
	if m := months[0]; m.Budget != 10000 || m.Spent != 7450 || m.Surplus != 2550 || m.Deficit != 0 {
		t.Errorf("unexpected April balance: %+v", m)
	}
	if m := months[11]; m.Budget != 9000 || m.Spent != 12000 || m.Surplus != 0 || m.Deficit != 3000 {
		t.Errorf("unexpected March balance: %+v", m)
	}
}

// TestHistoryIsShown checks the chart appears on the page once there is data.
func TestHistoryIsShown(t *testing.T) {
	app := newTestApp(t)
	if home := app.getHome(t); !strings.Contains(home, "Nothing to show yet") || strings.Contains(home, `class="plot"`) {
		t.Error("empty page should show a message instead of the chart")
	}
	app.addExpense(t, currentMonth(), "Gum", "30", 1)
	if home := app.getHome(t); !strings.Contains(home, `<path class="no-budget"`) || strings.Contains(home, `class="budget-line"`) {
		t.Error("a month without a budget should have a gray bar and no budget line")
	} else if !strings.Contains(strings.Join(strings.Fields(home), " "), "<td>None</td> <td>$30.00</td> <td>–</td> <td>–</td>") {
		t.Error("a month without a budget should show a dash as its deficit")
	}
	app.setBudget(t, currentMonth(), "20")
	assertContains(t, app.getHome(t), `<path class="spent"`, `<path class="over"`, `class="budget-line"`,
		`<i class="over"></i>Deficit</span> <span>$10.00</span>`, "<td>$10.00</td>")
}
