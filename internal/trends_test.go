package internal

import (
	"slices"
	"strings"
	"testing"
	"time"
)

// TestLoadCategoryTrends checks amounts land in the right month and category, and
// where the lines start.
func TestLoadCategoryTrends(t *testing.T) {
	app := newTestApp(t)
	slots := monthSlots(time.Date(2026, 3, 31, 12, 0, 0, 0, time.UTC))
	if _, first, err := loadCategoryTrends(app.db, slots); err != nil || first != 12 {
		t.Errorf("no expenses: got first month %d, %v, want 12", first, err)
	}
	for _, tc := range []struct {
		timestamp string
		wantFirst int
	}{
		{"2026-04-01T00:00", 12}, {"2026-03-31T23:59", 11}, {"2025-06-01T00:00", 2}, {"2025-06-02T00:00", 2}, {"2025-03-31T23:59", 0},
	} {
		mustExec(t, app.db, "INSERT INTO expense_items (name, timestamp, amount_cents, category_id) VALUES ('Gum', ?, 10, 2)", tc.timestamp)
		if _, first, err := loadCategoryTrends(app.db, slots); err != nil || first != tc.wantFirst {
			t.Errorf("after %s: got first month %d, %v, want %d", tc.timestamp, first, err, tc.wantFirst)
		}
	}

	trends, _, err := loadCategoryTrends(app.db, slots)
	if err != nil {
		t.Fatal(err)
	}
	food := make([]Money, 12)
	food[2], food[11] = 20, 10
	if len(trends) != 2 || trends[0].Total != 0 || trends[1].Name != "Food" || !slices.Equal(trends[1].Spent, food) {
		t.Errorf("got %+v, want nothing for the default category and %v for Food", trends, food)
	}
}

// testTrends returns categories named a, b, ... with each total spent in the first of two months.
func testTrends(totals ...Money) []CategoryTrend {
	trends := make([]CategoryTrend, len(totals))
	for i, total := range totals {
		trends[i] = CategoryTrend{Name: string(rune('a' + i)), Total: total, Spent: []Money{total, 0}}
	}
	return trends
}

// TestLimitTrends checks unused categories reserve colors only when the palette fits.
func TestLimitTrends(t *testing.T) {
	few := limitTrends(testTrends(0, 5))
	if len(few) != 1 || few[0].Name != "b" || few[0].Color != 1 {
		t.Errorf("got %+v, want only b with the second color", few)
	}
	got := limitTrends(testTrends(0, 1, 2, 3, 4, 5, 6, 7, 8))
	if len(got) != 8 {
		t.Fatalf("got %d lines, want 8", len(got))
	}
	for i, name := range "bcdefghi" {
		if got[i].Name != string(name) || got[i].Color != i {
			t.Errorf("got %q with color %d, want %q with color %d", got[i].Name, got[i].Color, name, i)
		}
	}
}

// checkGroupedTrends checks that limiting trends keeps names in order and groups the rest by month in spent.
func checkGroupedTrends(t *testing.T, trends []CategoryTrend, names string, spent [2]Money) {
	t.Helper()
	got := limitTrends(trends)
	if len(got) != 8 {
		t.Fatalf("got %d lines, want 8", len(got))
	}
	for i, name := range names {
		if got[i].Name != string(name) {
			t.Errorf("line %d shows %q, want %q", i, got[i].Name, name)
		}
	}
	others := got[7]
	if others.Name != "All other categories" || others.Color != maxTrendLines ||
		others.Total != spent[0]+spent[1] || !slices.Equal(others.Spent, spent[:]) {
		t.Errorf("got %+v, want remaining categories grouped as %v", others, spent)
	}
}

// TestLimitTrendsGrouping checks the two smallest categories share one line.
func TestLimitTrendsGrouping(t *testing.T) {
	trends := testTrends(3, 9, 9, 9, 1, 9, 9, 9, 9)
	checkGroupedTrends(t, trends, "bcdfghi", [2]Money{4, 0})
}

// TestLimitTrendsTiedCutoff checks early ties cannot displace a larger, newer category.
func TestLimitTrendsTiedCutoff(t *testing.T) {
	trends := testTrends(1, 1, 1, 1, 1, 1, 1, 1, 100)
	trends[7].Spent = []Money{0, 1}
	checkGroupedTrends(t, trends, "abcdefi", [2]Money{1, 1})
}

// TestCategoryTrendIsShown checks the chart appears on the page without a budget.
func TestCategoryTrendIsShown(t *testing.T) {
	app := newTestApp(t)
	if strings.Contains(app.getHome(t), `class="trend-end"`) {
		t.Error("empty page should not show any lines")
	}
	app.addExpense(t, currentMonth(), "Gum", "30", 2)
	home := app.getHome(t)
	_, section, _ := strings.Cut(home, `id="category-history"`)
	legend, chart, _ := strings.Cut(section, `class="chart"`)
	const food = `<i class="series-key series-1"></i>Food</span>`
	assertContains(t, legend, food)
	assertContains(t, chart, food+" <span>$30.00</span>")
	if n := strings.Count(home, `class="trend-end"`); n != 1 {
		t.Errorf("got %d lines, want 1", n)
	}
}

// TestTrendWindow checks that old expenses establish the start of history without
// reading their amounts, and the upper bound excludes the next month.
func TestTrendWindow(t *testing.T) {
	app := newTestApp(t)
	slots := monthSlots(time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC))
	// A temporary view makes SQLite fail on access to an out-of-window amount.
	// This catches unbounded aggregation without depending on wall-clock timings.
	app.db.SetMaxOpenConns(1)
	mustExec(t, app.db, `
		INSERT INTO expense_items (name, timestamp, amount_cents, category_id) VALUES
			('Old','2010-01-01T12:00',500,1),
			('Visible','2026-03-31T23:59:59',125,2),
			('Future','2026-04-01T00:00',200,2);
		CREATE TEMP VIEW expense_items AS
		SELECT category_id,timestamp,
			CASE WHEN name='Visible' THEN amount_cents ELSE abs(-9223372036854775808) END AS amount_cents
		FROM main.expense_items`)
	trends, first, err := loadCategoryTrends(app.db, slots)
	if err != nil {
		t.Fatal(err)
	}
	if first != 0 || len(trends) != 2 || trends[0].Total != 0 || trends[1].Total != 125 || trends[1].Spent[11] != 125 {
		t.Fatalf("unexpected first month %d or trends %+v", first, trends)
	}
}
