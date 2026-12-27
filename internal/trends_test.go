package internal

import (
	"net/url"
	"reflect"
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
		if _, err := app.db.Exec("INSERT INTO expense_items (name, timestamp, amount_cents, category_id) VALUES ('Gum', ?, 10, 2)", tc.timestamp); err != nil {
			t.Fatal(err)
		}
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

// TestTrendWindow checks that old expenses establish the start of history without
// reading their amounts, and the upper bound excludes the next month.
func TestTrendWindow(t *testing.T) {
	app := newTestApp(t)
	slots := monthSlots(time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC))
	// A temporary view makes SQLite fail on access to an out-of-window amount.
	// This catches unbounded aggregation without depending on wall-clock timings.
	app.db.SetMaxOpenConns(1)
	_, err := app.db.Exec(`
		INSERT INTO expense_items (name, timestamp, amount_cents, category_id) VALUES
			('Old','2010-01-01T12:00',500,1),
			('Visible','2026-03-31T23:59:59',125,2),
			('Future','2026-04-01T00:00',200,2);
		CREATE TEMP VIEW expense_items AS
		SELECT category_id,timestamp,
			CASE WHEN name='Visible' THEN amount_cents ELSE abs(-9223372036854775808) END AS amount_cents
		FROM main.expense_items`)
	if err != nil {
		t.Fatal(err)
	}
	trends, first, err := loadCategoryTrends(app.db, slots)
	if err != nil {
		t.Fatal(err)
	}
	if first != 0 || len(trends) != 2 || trends[0].Total != 0 || trends[1].Total != 125 || trends[1].Spent[11] != 125 {
		t.Fatalf("unexpected first month %d or trends %+v", first, trends)
	}
}
