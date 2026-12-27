package internal

import (
	"net/url"
	"reflect"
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
	months, err := app.loadHistory(monthSlots(time.Date(2026, 3, 31, 12, 0, 0, 0, time.UTC)))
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

// TestNewHistoryChart checks which marks are drawn and that they share one scale.
func TestNewHistoryChart(t *testing.T) {
	chart := newHistoryChart([]HistoryMonth{
		{},
		{HasBudget: true, Budget: 10000, Spent: 5000},
		{HasBudget: true, Budget: 25000, Spent: 50000},
		{Spent: 2000},
		{HasBudget: true, Budget: 10000},
		{HasBudget: true, Budget: 10000, Spent: 10000},
	})
	if n := len(chart.Ticks); n != 6 || chart.Ticks[5].Label != "$500" || chart.Ticks[5].Y != chartTop || chart.Ticks[0].Y != chartBottom {
		t.Errorf("got ticks %v, want $0 to $500 over the full height", chart.Ticks)
	}
	for i, want := range []struct{ spent, surplus, over bool }{
		{false, false, false}, {true, true, false}, {true, false, true}, {true, false, false}, {false, true, false}, {true, false, false},
	} {
		m := chart.Months[i]
		if (m.SpentPath != "") != want.spent || (m.SurplusPath != "") != want.surplus || (m.OverPath != "") != want.over {
			t.Errorf("month %d: got paths %q, %q and %q", i, m.SpentPath, m.SurplusPath, m.OverPath)
		}
	}
	if want := (chartTop + chartBottom) / 2; chart.Months[2].BudgetY != want {
		t.Errorf("got budget line at %v, want %v", chart.Months[2].BudgetY, want)
	}
	if empty := newHistoryChart(make([]HistoryMonth, 12)); len(empty.Ticks) != 0 {
		t.Errorf("got ticks %v for an empty chart, want none", empty.Ticks)
	}
}

// TestLoadCategoryTrends checks amounts land in the right month and category, and
// where the lines start.
func TestLoadCategoryTrends(t *testing.T) {
	app := newTestApp(t)
	slots := monthSlots(time.Date(2026, 3, 31, 12, 0, 0, 0, time.UTC))
	if _, first, err := app.loadCategoryTrends(slots); err != nil || first != 12 {
		t.Errorf("no expenses: got first month %d, %v, want 12", first, err)
	}
	for _, tc := range []struct {
		timestamp string
		wantFirst int
	}{
		{"2026-04-01T00:00", 12}, {"2026-03-31T23:59", 11}, {"2025-06-01T00:00", 2}, {"2025-06-02T00:00", 2}, {"2025-03-31T23:59", 0},
	} {
		if _, err := app.db.Exec("INSERT INTO expense_items (name, timestamp, amount_cents, category_id) VALUES ('Gum', ?, 10, 2)", tc.timestamp); err != nil {
			t.Fatal(err)
		}
		if _, first, err := app.loadCategoryTrends(slots); err != nil || first != tc.wantFirst {
			t.Errorf("after %s: got first month %d, %v, want %d", tc.timestamp, first, err, tc.wantFirst)
		}
	}

	trends, _, err := app.loadCategoryTrends(slots)
	if err != nil {
		t.Fatal(err)
	}
	food := make([]Money, 12)
	food[2], food[11] = 20, 10
	if len(trends) != 2 || trends[0].Total != 0 || trends[1].Name != "Food" || !reflect.DeepEqual(trends[1].Spent, food) {
		t.Errorf("got %+v, want nothing for the default category and %v for Food", trends, food)
	}
}

// TestLimitTrends checks small categories are combined and unused ones left out.
func TestLimitTrends(t *testing.T) {
	trend := func(name string, spent Money) CategoryTrend {
		return CategoryTrend{Name: name, Spent: []Money{spent}, Total: spent}
	}
	few := limitTrends([]CategoryTrend{trend("unused", 0), trend("a", 5)})
	if len(few) != 1 || few[0].Name != "a" || few[0].Color != 1 {
		t.Errorf("got %+v, want only a, with the second color", few)
	}

	var many []CategoryTrend
	for i, spent := range []Money{3, 9, 9, 9, 1, 9, 9, 9, 9} {
		many = append(many, trend(string(rune('a'+i)), spent))
	}
	limited := limitTrends(many)
	var names string
	for _, trend := range limited[:len(limited)-1] {
		names += trend.Name
	}
	others := limited[len(limited)-1]
	if names != "bcdfghi" || others.Color != maxTrendLines || others.Spent[0] != 4 || others.Total != 4 {
		t.Errorf("got %s and %+v, want bcdfghi and 4 for the rest", names, others)
	}
}

// TestLimitTrendsTiedCutoff checks that early ties cannot displace a larger, newer category.
func TestLimitTrendsTiedCutoff(t *testing.T) {
	var trends []CategoryTrend
	for i, spent := range []Money{1, 1, 1, 1, 1, 1, 1, 1, 100} {
		trends = append(trends, CategoryTrend{Name: string(rune('a' + i)), Total: spent, Spent: []Money{spent, 0}})
	}
	trends[7].Spent = []Money{0, 1}

	got := limitTrends(trends)
	if len(got) != 8 {
		t.Fatalf("got %d lines, want 8", len(got))
	}
	for i, name := range []string{"a", "b", "c", "d", "e", "f", "i"} {
		if got[i].Name != name {
			t.Errorf("line %d shows %q, want %q", i, got[i].Name, name)
		}
	}
	others := got[7]
	if others.Name != "All other categories" || others.Total != 2 || !reflect.DeepEqual(others.Spent, []Money{1, 1}) {
		t.Errorf("got %+v, want only g and h combined", others)
	}
}

// TestLimitTrendsEightActive checks that an unused category does not cost an active one its own line.
func TestLimitTrendsEightActive(t *testing.T) {
	var trends []CategoryTrend
	for i := range 9 {
		trends = append(trends, CategoryTrend{Name: string(rune('a' + i)), Total: Money(i), Spent: []Money{Money(i)}})
	}
	got := limitTrends(trends)
	if len(got) != 8 {
		t.Fatalf("got %d lines, want 8", len(got))
	}
	for i, trend := range got {
		if trend.Name != trends[i+1].Name || trend.Color != i {
			t.Errorf("got %q with color %d, want %q with color %d", trend.Name, trend.Color, trends[i+1].Name, i)
		}
	}
}

// TestNewTrendChart checks lines start at the first recorded month and end in a dot.
func TestNewTrendChart(t *testing.T) {
	slots := monthSlots(time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC))
	spent := make([]Money, 12)
	spent[10] = 500
	for first, want := range map[int]int{9: 2, 11: 0} {
		chart := newTrendChart(slots, []CategoryTrend{{Spent: spent}}, first)
		line := chart.Categories[0]
		if len(line.Segments) != want || line.EndY != chartBottom || line.EndX < 95 {
			t.Errorf("first month %d: got %+v, want %d segments ending at 0 in the last month", first, line, want)
		}
		if want > 0 && (line.Segments[0].Y2 != chartTop || line.Segments[1].X1 != line.Segments[0].X2) {
			t.Errorf("got segments %+v, want them joined at the top", line.Segments)
		}
	}
	if empty := newTrendChart(slots, nil, 12); len(empty.Ticks) != 0 {
		t.Errorf("got ticks %v for an empty chart, want none", empty.Ticks)
	}
}

// TestCategoryTrendIsShown checks the chart appears on the page without a budget.
func TestCategoryTrendIsShown(t *testing.T) {
	app := newTestApp(t)
	if strings.Contains(app.getHome(), `class="trend-end"`) {
		t.Error("empty page should not show any lines")
	}
	post(app.addExpenseItemHandler, url.Values{
		"name": {"Gum"}, "timestamp": {currentMonth() + "-01T00:00"}, "amount": {"30"}, "category_id": {"2"},
	})
	home := app.getHome()
	for _, want := range []string{`<i class="series-key series-1"></i>Food`, `<i class="series-key series-1"></i>Food</span> <span>$30.00</span>`} {
		if !strings.Contains(home, want) {
			t.Errorf("page is missing %s", want)
		}
	}
	if n := strings.Count(home, `class="trend-end"`); n != 1 {
		t.Errorf("got %d lines, want 1", n)
	}
}

// TestAxis checks the gridline spacing and labels from small to the largest amounts.
func TestAxis(t *testing.T) {
	for largest, want := range map[float64]string{
		0.3: "$1", 844.27: "$200", 5000: "$1000", 60000: "$20K", float64(maxAmount) / 100: "$20M",
	} {
		if got := axisLabel(tickStep(largest)); got != want {
			t.Errorf("largest %v: got step %s, want %s", largest, got, want)
		}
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
