package main

import (
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"
)

// setupDB points the global db at a temporary database with two categories: the
// default one, ID 1, and Food, ID 2.
func setupDB(t *testing.T) {
	t.Helper()
	conn, err := openDB(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	previous := db
	db = conn
	t.Cleanup(func() {
		conn.Close()
		db = previous
	})
	if _, err := db.Exec("INSERT INTO categories (name) VALUES ('Food')"); err != nil {
		t.Fatal(err)
	}
}

// post submits values to handler and returns the recorded response.
func post(handler http.HandlerFunc, values url.Values) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(values.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	handler(w, r)
	return w
}

// currentMonth returns the current local month as YYYY-MM.
func currentMonth() string {
	return time.Now().Format("2006-01")
}

// earlierMonth returns a month as YYYY-MM that is neither the current one nor the
// oldest that can be viewed.
func earlierMonth() string {
	return monthSlots(time.Now())[8].Start.Format("2006-01")
}

// countRows returns the number of rows in table.
func countRows(t *testing.T, table string) int {
	t.Helper()
	var n int
	if err := db.QueryRow("SELECT COUNT(*) FROM " + table).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// TestAddCategory checks which categories are saved and which are rejected.
func TestAddCategory(t *testing.T) {
	for name, tc := range map[string]struct {
		name, description, wantError string
	}{
		"valid":            {"Travel", "", ""},
		"longest name":     {strings.Repeat("é", 100), "", ""},
		"blank name":       {"   ", "", "This field is required."},
		"long name":        {strings.Repeat("a", 101), "", "Use 100 characters or fewer."},
		"long description": {"Travel", strings.Repeat("a", 501), "Use 500 characters or fewer."},
		"invalid UTF-8":    {"\xff", "", "This contains invalid characters."},
		"duplicate":        {" Food ", "", "A category with this name already exists."},
	} {
		t.Run(name, func(t *testing.T) {
			setupDB(t)
			w := post(addCategoryHandler, url.Values{"name": {tc.name}, "description": {tc.description}})
			wantStatus, wantRows := http.StatusSeeOther, 3
			if tc.wantError != "" {
				wantStatus, wantRows = http.StatusUnprocessableEntity, 2
			}
			if w.Code != wantStatus || !strings.Contains(w.Body.String(), tc.wantError) {
				t.Errorf("got status %d, want %d with %q", w.Code, wantStatus, tc.wantError)
			}
			if n := countRows(t, "categories"); n != wantRows {
				t.Errorf("got %d categories, want %d", n, wantRows)
			}
		})
	}
}

// TestAddExpenseItem checks which expense items are saved and which are rejected.
func TestAddExpenseItem(t *testing.T) {
	earliest, latest := dateRange(time.Now())
	const layout = "2006-01-02T15:04:05"
	for name, tc := range map[string]struct {
		field, value, wantError string
	}{
		"valid":                {"amount", "12.50", ""},
		"zero amount":          {"amount", "0", ""},
		"largest amount":       {"amount", "99999999.99", ""},
		"no leading zero":      {"amount", ".5", ""},
		"date with seconds":    {"timestamp", earlierMonth() + "-28T12:48:30", ""},
		"blank name":           {"name", " ", "This field is required."},
		"long description":     {"description", strings.Repeat("a", 501), "Use 500 characters or fewer."},
		"missing amount":       {"amount", "", "This field is required."},
		"text amount":          {"amount", "abc", "Enter an amount of 0 or more"},
		"negative amount":      {"amount", "-1", "Enter an amount of 0 or more"},
		"NaN amount":           {"amount", "NaN", "Enter an amount of 0 or more"},
		"three decimals":       {"amount", "1.234", "Enter an amount of 0 or more"},
		"amount too large":     {"amount", "100000000", "Enter an amount no greater than"},
		"missing date":         {"timestamp", "", "This field is required."},
		"impossible date":      {"timestamp", "2026-02-30T10:00", "Enter a valid date and time."},
		"first minute":         {"timestamp", earliest.Format(layout), ""},
		"last second":          {"timestamp", latest.Format(layout), ""},
		"too old":              {"timestamp", earliest.Add(-time.Second).Format(layout), "Enter a date from "},
		"next month":           {"timestamp", latest.Add(time.Second).Format(layout), "Enter a date from "},
		"half-typed year":      {"timestamp", "0026-11-28T12:48", "Enter a date from "},
		"non-numeric category": {"category_id", "x", "Choose a category."},
		"unknown category":     {"category_id", "999", "Choose an existing category."},
	} {
		t.Run(name, func(t *testing.T) {
			setupDB(t)
			values := url.Values{
				"name": {"Lunch"}, "description": {""}, "timestamp": {earlierMonth() + "-28T12:48"},
				"amount": {"14.50"}, "category_id": {"1"},
			}
			values.Set(tc.field, tc.value)
			w := post(addExpenseItemHandler, values)
			wantStatus, wantRows := http.StatusSeeOther, 1
			if tc.wantError != "" {
				wantStatus, wantRows = http.StatusUnprocessableEntity, 0
			}
			if w.Code != wantStatus || !strings.Contains(w.Body.String(), tc.wantError) {
				t.Errorf("got status %d, want %d with %q", w.Code, wantStatus, tc.wantError)
			}
			if n := countRows(t, "expense_items"); n != wantRows {
				t.Errorf("got %d expense items, want %d", n, wantRows)
			}
		})
	}
}

// TestRejectedInputIsRedisplayed checks submitted values survive, HTML-escaped.
func TestRejectedInputIsRedisplayed(t *testing.T) {
	setupDB(t)
	body := post(addExpenseItemHandler, url.Values{
		"name": {`"><script>`}, "timestamp": {earlierMonth() + "-28T12:48"}, "amount": {"-5"}, "category_id": {"1"},
	}).Body.String()
	for _, want := range []string{
		`value="` + earlierMonth() + `-28T12:48"`, `value="-5"`, `<option value="1" selected>`,
		`aria-describedby="expense-amount-error"`, `<small id="expense-amount-error">`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("page is missing %s", want)
		}
	}
	if strings.Contains(body, "<script>") {
		t.Error("submitted name was not escaped")
	}
}

// TestSavedExpenseIsShown checks a saved item appears on the home page.
func TestSavedExpenseIsShown(t *testing.T) {
	setupDB(t)
	now := time.Now()
	post(addExpenseItemHandler, url.Values{
		"name": {"Lunch"}, "timestamp": {now.Format("2006-01-02T15:04")}, "amount": {".5"}, "category_id": {"1"},
	})
	w := httptest.NewRecorder()
	homeHandler(w, httptest.NewRequest(http.MethodGet, "/", nil))
	for _, want := range []string{"Lunch", "$0.50", now.Format("Jan 2, 2006 @ 3:04 PM")} {
		if !strings.Contains(w.Body.String(), want) {
			t.Errorf("page is missing %q", want)
		}
	}
}

// TestOversizedFormIsRejected checks the request body limit.
func TestOversizedFormIsRejected(t *testing.T) {
	setupDB(t)
	w := post(addCategoryHandler, url.Values{"name": {strings.Repeat("a", maxFormBytes)}})
	if w.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("got status %d, want %d", w.Code, http.StatusRequestEntityTooLarge)
	}
}

// getHome returns the rendered home page.
func getHome() string {
	w := httptest.NewRecorder()
	homeHandler(w, httptest.NewRequest(http.MethodGet, "/", nil))
	return w.Body.String()
}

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

// TestOldDatabaseGainsBalances checks openDB upgrades a table without the columns.
func TestOldDatabaseGainsBalances(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	setupDB(t)
	old, err := openDB(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := old.Exec(`
		ALTER TABLE monthly_budget DROP COLUMN surplus;
		ALTER TABLE monthly_budget DROP COLUMN deficit;
		INSERT INTO monthly_budget (month, amount) VALUES ('2026-11', 10);
		INSERT INTO expense_items (name, timestamp, amount) VALUES ('Lunch', '2026-11-28T12:48', 14.5);`); err != nil {
		t.Fatal(err)
	}
	old.Close()

	for _, step := range []string{"upgrade", "reopen"} {
		conn, err := openDB(path)
		if err != nil {
			t.Fatal(err)
		}
		previous := db
		db = conn
		checkBalance(t, step, "2026-11", 0, 4.5)
		db = previous
		conn.Close()
	}
}

// TestLoadHistory checks the 12 month range and the totals, across a year boundary.
func TestLoadHistory(t *testing.T) {
	setupDB(t)
	if _, err := db.Exec(`INSERT INTO monthly_budget (month, amount, surplus, deficit) VALUES
		('2025-03', 1, 0, 0), ('2025-04', 100, 25.5, 0), ('2026-03', 100, 0, 20), ('2026-04', 1, 0, 0)`); err != nil {
		t.Fatal(err)
	}
	months, err := loadHistory(monthSlots(time.Date(2026, 3, 31, 12, 0, 0, 0, time.UTC)))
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
	if months[0].Spent != 74.5 || months[11].Spent != 120 {
		t.Errorf("got totals %v and %v, want 74.5 and 120", months[0].Spent, months[11].Spent)
	}
}

// TestNewHistoryChart checks which marks are drawn and that they share one scale.
func TestNewHistoryChart(t *testing.T) {
	chart := newHistoryChart([]HistoryMonth{
		{},
		{Budget: 100, Spent: 50},
		{Budget: 250, Spent: 500},
		{Spent: 20},
		{Budget: 100},
		{Budget: 100, Spent: 100},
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
	setupDB(t)
	slots := monthSlots(time.Date(2026, 3, 31, 12, 0, 0, 0, time.UTC))
	if _, first, err := loadCategoryTrends(slots); err != nil || first != 12 {
		t.Errorf("no expenses: got first month %d, %v, want 12", first, err)
	}
	for _, tc := range []struct {
		timestamp string
		wantFirst int
	}{
		{"2026-04-01T00:00", 12}, {"2026-03-31T23:59", 11}, {"2025-06-01T00:00", 2}, {"2025-06-02T00:00", 2}, {"2025-03-31T23:59", 0},
	} {
		if _, err := db.Exec("INSERT INTO expense_items (name, timestamp, amount, category_id) VALUES ('Gum', ?, 0.1, 2)", tc.timestamp); err != nil {
			t.Fatal(err)
		}
		if _, first, err := loadCategoryTrends(slots); err != nil || first != tc.wantFirst {
			t.Errorf("after %s: got first month %d, %v, want %d", tc.timestamp, first, err, tc.wantFirst)
		}
	}

	trends, _, err := loadCategoryTrends(slots)
	if err != nil {
		t.Fatal(err)
	}
	food := make([]float64, 12)
	food[2], food[11] = 0.2, 0.1
	if len(trends) != 2 || trends[0].Total != 0 || trends[1].Name != "Food" || !reflect.DeepEqual(trends[1].Spent, food) {
		t.Errorf("got %+v, want nothing for the default category and %v for Food", trends, food)
	}
}

// TestLimitTrends checks small categories are combined and unused ones left out.
func TestLimitTrends(t *testing.T) {
	trend := func(name string, spent float64) CategoryTrend {
		return CategoryTrend{Name: name, Spent: []float64{spent}, Total: spent}
	}
	few := limitTrends([]CategoryTrend{trend("unused", 0), trend("a", 5)})
	if len(few) != 1 || few[0].Name != "a" || few[0].Color != 1 {
		t.Errorf("got %+v, want only a, with the second color", few)
	}

	var many []CategoryTrend
	for i, spent := range []float64{3, 9, 9, 9, 1, 9, 9, 9, 9} {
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

// TestNewTrendChart checks lines start at the first recorded month and end in a dot.
func TestNewTrendChart(t *testing.T) {
	slots := monthSlots(time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC))
	spent := make([]float64, 12)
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
	setupDB(t)
	if strings.Contains(getHome(), `class="trend-end"`) {
		t.Error("empty page should not show any lines")
	}
	post(addExpenseItemHandler, url.Values{
		"name": {"Gum"}, "timestamp": {currentMonth() + "-01T00:00"}, "amount": {"30"}, "category_id": {"2"},
	})
	home := getHome()
	for _, want := range []string{`<i class="series-key series-1"></i>Food`, `<i class="series-key series-1"></i>Food</span> <span>$30.00</span>`} {
		if !strings.Contains(home, want) {
			t.Errorf("page is missing %s", want)
		}
	}
	if n := strings.Count(home, `class="trend-end"`); n != 1 {
		t.Errorf("got %d lines, want 1", n)
	}
}

// TestSelectMonth checks only the last 12 months can be chosen.
func TestSelectMonth(t *testing.T) {
	slots := monthSlots(time.Now())
	oldest, current := slots[0].Start, slots[11].Start
	for value, want := range map[string]struct {
		start time.Time
		ok    bool
	}{
		"":                        {current, true},
		current.Format("2006-01"): {current, true},
		oldest.Format("2006-01"):  {oldest, true},
		oldest.AddDate(0, -1, 0).Format("2006-01"): {current, false},
		current.AddDate(0, 1, 0).Format("2006-01"): {current, false},
		"2026-13": {current, false},
		"x":       {current, false},
	} {
		if start, ok := selectMonth(value); !start.Equal(want.start) || ok != want.ok {
			t.Errorf("%q: got %v, %v, want %v, %v", value, start, ok, want.start, want.ok)
		}
	}
}

// TestPreviousMonth checks every change made while viewing an earlier month saves
// that month's balance, leaves the current one alone, and returns to that month.
func TestPreviousMonth(t *testing.T) {
	setupDB(t)
	start := monthSlots(time.Now())[8].Start
	month, home := start.Format("2006-01"), "/?month="+start.Format("2006-01")
	post(setBudgetHandler, url.Values{"amount": {"500"}})

	expense := url.Values{
		"id": {"1"}, "name": {"Old lunch"}, "timestamp": {month + "-28T10:00"}, "amount": {"30"}, "category_id": {"2"}, "month": {month},
	}
	edited := maps.Clone(expense)
	edited.Set("amount", "120")
	for _, tc := range []struct {
		step             string
		handler          http.HandlerFunc
		values           url.Values
		surplus, deficit float64
	}{
		{"budget", setBudgetHandler, url.Values{"amount": {"100"}, "month": {month}}, 100, 0},
		{"add", addExpenseItemHandler, expense, 70, 0},
		{"edit", editExpenseItemHandler, edited, 0, 20},
		{"edit category", editCategoryHandler, url.Values{"id": {"2"}, "name": {"Meals"}, "month": {month}}, 0, 20},
		{"delete category", deleteCategoryHandler, url.Values{"id": {"2"}, "month": {month}}, 0, 20},
		{"add category", addCategoryHandler, url.Values{"name": {"Pets"}, "month": {month}}, 0, 20},
		{"delete", deleteExpenseItemHandler, url.Values{"id": {"1"}, "month": {month}}, 100, 0},
	} {
		w := post(tc.handler, tc.values)
		if got := w.Header().Get("Location"); w.Code != http.StatusSeeOther || got != home {
			t.Errorf("%s: got status %d to %q, want a redirect to %s", tc.step, w.Code, got, home)
		}
		checkBalance(t, tc.step, month, tc.surplus, tc.deficit)
		checkBalance(t, tc.step, currentMonth(), 500, 0)
	}
}

// TestPreviousMonthIsShown checks the page shows only the chosen month.
func TestPreviousMonthIsShown(t *testing.T) {
	setupDB(t)
	start := monthSlots(time.Now())[8].Start
	month := start.Format("2006-01")
	for name, date := range map[string]string{"Old lunch": month, "New lunch": currentMonth()} {
		post(addExpenseItemHandler, url.Values{
			"name": {name}, "timestamp": {date + "-01T10:00"}, "amount": {"30"}, "category_id": {"2"},
		})
	}
	post(setBudgetHandler, url.Values{"amount": {"75"}, "month": {month}})

	w := httptest.NewRecorder()
	homeHandler(w, httptest.NewRequest(http.MethodGet, "/?month="+month, nil))
	body := w.Body.String()
	for _, want := range []string{
		"Old lunch", `value="75.00"`, "$45.00 remaining", `<option value="` + month + `" selected>`, `value="` + month + `-01T12:00"`,
		"Total Expenses for " + start.Format("January 2006"),
	} {
		if !strings.Contains(body, want) {
			t.Errorf("page is missing %s", want)
		}
	}
	if strings.Contains(body, "New lunch") {
		t.Error("page shows an expense from another month")
	}
	if home := getHome(); strings.Contains(home, "Old lunch") || !strings.Contains(home, "New lunch") || strings.Contains(home, "-01T12:00") {
		t.Error("the default page should show the current month, with no date filled in")
	}
}

// TestEveryFormKeepsTheMonth checks no form or link drops the month being viewed.
func TestEveryFormKeepsTheMonth(t *testing.T) {
	setupDB(t)
	month := monthSlots(time.Now())[8].Start.Format("2006-01")
	for range 2 {
		post(addExpenseItemHandler, url.Values{
			"name": {"Lunch"}, "timestamp": {month + "-01T10:00"}, "amount": {"30"}, "category_id": {"2"},
		})
	}
	for path, handler := range map[string]http.HandlerFunc{
		"/?": homeHandler, "/edit-expense-item?id=1&": editExpenseItemHandler, "/edit-category?id=2&": editCategoryHandler,
	} {
		w := httptest.NewRecorder()
		handler(w, httptest.NewRequest(http.MethodGet, path+"month="+month, nil))
		body := w.Body.String()
		forms, fields := strings.Count(body, `method="POST"`), strings.Count(body, `name="month" value="`+month+`"`)
		if forms == 0 || forms != fields {
			t.Errorf("%s: %d forms have %d month fields", path, forms, fields)
		}
		links, withMonth := strings.Count(body, `<a href="/`), strings.Count(body, "month="+month+"#")
		if links == 0 || links != withMonth {
			t.Errorf("%s: %d of %d links have the month", path, withMonth, links)
		}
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

// TestStylesheetIsServed checks the page links to a stylesheet that can be loaded.
func TestStylesheetIsServed(t *testing.T) {
	setupDB(t)
	if !strings.Contains(getHome(), `<link rel="stylesheet" href="/static/style.css">`) {
		t.Error("page does not link to the stylesheet")
	}
	for path, wantStatus := range map[string]int{"/static/style.css": http.StatusOK, "/static/missing.css": http.StatusNotFound} {
		w := httptest.NewRecorder()
		staticHandler(w, httptest.NewRequest(http.MethodGet, path, nil))
		if w.Code != wantStatus {
			t.Errorf("%s: got status %d, want %d", path, w.Code, wantStatus)
		}
		if got := w.Header().Get("Content-Type"); wantStatus == http.StatusOK && !strings.HasPrefix(got, "text/css") {
			t.Errorf("%s: got type %s, want text/css", path, got)
		}
	}
}

// TestServerIsLocalOnly checks the server cannot be reached from other devices.
func TestServerIsLocalOnly(t *testing.T) {
	host, _, err := net.SplitHostPort(listenAddress)
	if err != nil {
		t.Fatal(err)
	}
	if !net.ParseIP(host).IsLoopback() {
		t.Errorf("listening on %q, want a loopback address", host)
	}
}

// TestUnknownHostsAreRefused checks pages are only served under this computer's names.
func TestUnknownHostsAreRefused(t *testing.T) {
	setupDB(t)
	for host, wantStatus := range map[string]int{
		"localhost:8080":              http.StatusOK,
		"127.0.0.1:8080":              http.StatusOK,
		"LOCALHOST":                   http.StatusOK,
		"evil.example":                http.StatusForbidden,
		"evil.example:8080":           http.StatusForbidden,
		"localhost.evil.example:8080": http.StatusForbidden,
		"192.168.1.3:8080":            http.StatusForbidden,
		"":                            http.StatusForbidden,
	} {
		for _, path := range []string{"/", "/static/style.css"} {
			r := httptest.NewRequest(http.MethodGet, path, nil)
			r.Host = host
			w := httptest.NewRecorder()
			newHandler().ServeHTTP(w, r)
			if w.Code != wantStatus {
				t.Errorf("host %q, %s: got status %d, want %d", host, path, w.Code, wantStatus)
			}
		}
	}
}

// TestOtherSitesCannotSubmitForms checks that only the app's own pages can change data.
func TestOtherSitesCannotSubmitForms(t *testing.T) {
	for name, tc := range map[string]struct {
		origin, fetchSite string
		allowed           bool
	}{
		"own page":                {"http://localhost:8080", "same-origin", true},
		"own page, old browser":   {"http://localhost:8080", "", true},
		"other site":              {"https://evil.example", "cross-site", false},
		"other site, old browser": {"https://evil.example", "", false},
		"hidden origin":           {"null", "", false},
		"other local app":         {"http://localhost:3000", "same-site", false},
	} {
		t.Run(name, func(t *testing.T) {
			setupDB(t)
			submit := func(path string, values url.Values) int {
				r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(values.Encode()))
				r.Host = "localhost:8080"
				r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
				r.Header.Set("Origin", tc.origin)
				if tc.fetchSite != "" {
					r.Header.Set("Sec-Fetch-Site", tc.fetchSite)
				}
				w := httptest.NewRecorder()
				newHandler().ServeHTTP(w, r)
				return w.Code
			}

			wantStatus, wantRows := http.StatusForbidden, 2
			if tc.allowed {
				wantStatus, wantRows = http.StatusSeeOther, 3
			}
			if got := submit("/add-category", url.Values{"name": {"Travel"}}); got != wantStatus {
				t.Errorf("got status %d, want %d", got, wantStatus)
			}
			if n := countRows(t, "categories"); n != wantRows {
				t.Errorf("got %d categories, want %d", n, wantRows)
			}
			if tc.allowed {
				return
			}
			for _, path := range []string{
				"/edit-category", "/delete-category", "/add-expense-item",
				"/edit-expense-item", "/delete-expense-item", "/set-budget",
			} {
				if got := submit(path, url.Values{"id": {"2"}}); got != http.StatusForbidden {
					t.Errorf("%s: got status %d, want %d", path, got, http.StatusForbidden)
				}
			}
		})
	}
}

// TestUploadsAreRefused checks that no route accepts a body other than a plain form.
func TestUploadsAreRefused(t *testing.T) {
	setupDB(t)
	const upload = "--x\r\nContent-Disposition: form-data; name=\"name\"; filename=\"a.txt\"\r\n\r\nhello\r\n--x--\r\n"
	for _, contentType := range []string{"multipart/form-data; boundary=x", "application/octet-stream", "invalid/", ""} {
		for _, path := range []string{
			"/", "/unknown", "/static/style.css", "/add-category", "/edit-category", "/delete-category",
			"/add-expense-item", "/edit-expense-item", "/delete-expense-item", "/set-budget",
		} {
			for _, method := range []string{http.MethodGet, http.MethodPost} {
				for _, length := range []int64{int64(len(upload)), -1} {
					body := strings.NewReader(upload)
					r := httptest.NewRequest(method, path, body)
					r.Host = "localhost:8080"
					r.ContentLength = length
					r.Header.Set("Content-Type", contentType)
					w := httptest.NewRecorder()
					newHandler().ServeHTTP(w, r)
					if w.Code != http.StatusUnsupportedMediaType || body.Len() != len(upload) {
						t.Errorf("%s %s, type %q, length %d: got status %d with %d bytes read, want %d with none",
							method, path, contentType, length, w.Code, len(upload)-body.Len(), http.StatusUnsupportedMediaType)
					}
				}
			}
		}
	}
}

// TestSecurityHeadersAreSent checks every kind of response has them, even refusals.
func TestSecurityHeadersAreSent(t *testing.T) {
	setupDB(t)
	for url, wantStatus := range map[string]int{
		"http://localhost:8080/":                  http.StatusOK,
		"http://localhost:8080/static/app.js":     http.StatusOK,
		"http://localhost:8080/static/missing.js": http.StatusNotFound,
		"http://evil.example/":                    http.StatusForbidden,
	} {
		w := httptest.NewRecorder()
		newHandler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, url, nil))
		if w.Code != wantStatus {
			t.Errorf("%s: got status %d, want %d", url, w.Code, wantStatus)
		}
		policy := w.Header().Get("Content-Security-Policy")
		for _, want := range []string{"default-src 'none'", "script-src 'self';", "style-src 'self';", "frame-ancestors 'none'"} {
			if !strings.Contains(policy, want) {
				t.Errorf("%s: policy %q lacks %q", url, policy, want)
			}
		}
		if got := w.Header().Get("X-Content-Type-Options"); got != "nosniff" {
			t.Errorf("%s: got X-Content-Type-Options %q, want nosniff", url, got)
		}
	}
}

// TestPageHasNothingInline checks the template for code the security policy would
// silently block.
func TestPageHasNothingInline(t *testing.T) {
	page, err := os.ReadFile("templates/index.html")
	if err != nil {
		t.Fatal(err)
	}
	inline := regexp.MustCompile(`(?i)<style|\sstyle=|\son[a-z]+=|javascript:|https?://|<script[^>]*>[^<]`)
	if found := inline.FindAllString(string(page), -1); found != nil {
		t.Errorf("found %q, which the security policy blocks", found)
	}
	if !strings.Contains(string(page), `<script type="module" src="/static/app.js"></script>`) {
		t.Error("page does not load its script")
	}
}

// TestAxis checks the gridline spacing and labels from small to the largest amounts.
func TestAxis(t *testing.T) {
	for largest, want := range map[float64]string{
		0.3: "$1", 844.27: "$200", 5000: "$1000", 60000: "$20K", maxAmount: "$20M",
	} {
		if got := axisLabel(tickStep(largest)); got != want {
			t.Errorf("largest %v: got step %s, want %s", largest, got, want)
		}
	}
}

// TestHistoryIsShown checks the chart appears on the page once there is data.
func TestHistoryIsShown(t *testing.T) {
	setupDB(t)
	if home := getHome(); !strings.Contains(home, "Nothing to show yet") || strings.Contains(home, `class="plot"`) {
		t.Error("empty page should show a message instead of the chart")
	}
	post(addExpenseItemHandler, url.Values{
		"name": {"Gum"}, "timestamp": {currentMonth() + "-01T00:00"}, "amount": {"30"}, "category_id": {"1"},
	})
	if home := getHome(); !strings.Contains(home, `<path class="no-budget"`) || strings.Contains(home, `class="budget-line"`) {
		t.Error("a month without a budget should have a gray bar and no budget line")
	} else if !strings.Contains(home, "<td>–</td>") || strings.Contains(home, "<td>$30.00</td>\n                        </tr>") {
		t.Error("a month without a budget should show a dash as its deficit")
	}
	post(setBudgetHandler, url.Values{"amount": {"20"}})
	home := getHome()
	for _, want := range []string{`<path class="spent"`, `<path class="over"`, `class="budget-line"`, `<i class="over"></i>Deficit</span> <span>$10.00</span>`, "<td>$10.00</td>"} {
		if !strings.Contains(home, want) {
			t.Errorf("page is missing %s", want)
		}
	}
}

// TestEditCategoryFormIsFilledIn checks the edit page shows the saved values.
func TestEditCategoryFormIsFilledIn(t *testing.T) {
	setupDB(t)
	for id, wantStatus := range map[string]int{"2": http.StatusOK, "999": http.StatusNotFound, "x": http.StatusBadRequest} {
		w := httptest.NewRecorder()
		editCategoryHandler(w, httptest.NewRequest(http.MethodGet, "/edit-category?id="+id, nil))
		if w.Code != wantStatus {
			t.Errorf("id %s: got status %d, want %d", id, w.Code, wantStatus)
		}
		if shown := strings.Contains(w.Body.String(), `id="edit-category-form"`) && strings.Contains(w.Body.String(), `value="Food"`); shown != (id == "2") {
			t.Errorf("id %s: got form shown %v", id, shown)
		}
	}
}

// TestEditCategory checks which edits are saved and which are rejected.
func TestEditCategory(t *testing.T) {
	for name, tc := range map[string]struct {
		id, name, wantName string
		wantStatus         int
		wantError          string
	}{
		"renamed":        {"2", "Meals", "Meals", http.StatusSeeOther, ""},
		"same name":      {"2", "Food", "Food", http.StatusSeeOther, ""},
		"blank name":     {"2", " ", "Food", http.StatusUnprocessableEntity, "This field is required."},
		"name taken":     {"2", "Uncategorized", "Food", http.StatusUnprocessableEntity, "A category with this name already exists."},
		"unknown ID":     {"999", "Meals", "Food", http.StatusNotFound, ""},
		"non-numeric ID": {"x", "Meals", "Food", http.StatusBadRequest, ""},
	} {
		t.Run(name, func(t *testing.T) {
			setupDB(t)
			w := post(editCategoryHandler, url.Values{"id": {tc.id}, "name": {tc.name}, "description": {"Eating"}})
			if w.Code != tc.wantStatus || !strings.Contains(w.Body.String(), tc.wantError) {
				t.Errorf("got status %d, want %d with %q", w.Code, tc.wantStatus, tc.wantError)
			}
			want := CategoryForm{ID: 2, Name: tc.wantName}
			if tc.wantStatus == http.StatusSeeOther {
				want.Description = "Eating"
			}
			if got, err := loadCategoryForm(2); err != nil || !reflect.DeepEqual(got, want) {
				t.Errorf("got %+v, %v, want %+v", got, err, want)
			}
		})
	}
}

// TestDeleteCategory checks expenses from every month move to the default category,
// even after it is renamed, and that balances do not change.
func TestDeleteCategory(t *testing.T) {
	setupDB(t)
	post(editCategoryHandler, url.Values{"id": {"1"}, "name": {"Other"}})
	for _, month := range []string{currentMonth(), earlierMonth()} {
		post(addExpenseItemHandler, url.Values{
			"name": {"Lunch"}, "timestamp": {month + "-01T00:00"}, "amount": {"5"}, "category_id": {"2"},
		})
	}
	if want := "Move 2 expenses from all months to &quot;Other&quot; and delete &quot;Food&quot;?"; !strings.Contains(getHome(), want) {
		t.Errorf("page is missing %s", want)
	}

	if w := post(deleteCategoryHandler, url.Values{"id": {"2"}}); w.Code != http.StatusSeeOther {
		t.Errorf("got status %d, want %d", w.Code, http.StatusSeeOther)
	}
	if n := countRows(t, "categories"); n != 1 {
		t.Errorf("got %d categories, want 1", n)
	}
	if n := countRows(t, "expense_items WHERE category_id = 1"); n != 2 {
		t.Errorf("got %d expenses in the default category, want 2", n)
	}
	checkBalance(t, "delete category", currentMonth(), 0, 5)
	checkBalance(t, "delete category", earlierMonth(), 0, 5)
}

// TestDeleteCategoryIsRefused checks requests that must not delete anything.
func TestDeleteCategoryIsRefused(t *testing.T) {
	for id, wantStatus := range map[string]int{
		"1": http.StatusBadRequest, "x": http.StatusBadRequest, "": http.StatusBadRequest, "999": http.StatusSeeOther,
	} {
		setupDB(t)
		if w := post(deleteCategoryHandler, url.Values{"id": {id}}); w.Code != wantStatus {
			t.Errorf("id %q: got status %d, want %d", id, w.Code, wantStatus)
		}
		deleteCategoryHandler(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/delete-category?id=2", nil))
		if n := countRows(t, "categories"); n != 2 {
			t.Errorf("id %q: got %d categories, want 2", id, n)
		}
	}
	if n := strings.Count(getHome(), `action="/delete-category"`); n != 1 {
		t.Errorf("got %d delete buttons, want 1, for Food only", n)
	}
}

// TestDefaultCategoryIsEnsured checks databases from before the default category
// gain one, reusing a category already called that, and only once.
func TestDefaultCategoryIsEnsured(t *testing.T) {
	for existing, want := range map[string]string{"Food": "Uncategorized", "uncategorized": "uncategorized"} {
		path := filepath.Join(t.TempDir(), "old.db")
		old, err := openDB(path)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := old.Exec("DELETE FROM categories; INSERT INTO categories (name) VALUES (?)", existing); err != nil {
			t.Fatal(err)
		}
		old.Close()

		for range 2 {
			conn, err := openDB(path)
			if err != nil {
				t.Fatal(err)
			}
			var name string
			err = conn.QueryRow("SELECT name FROM categories WHERE slug = ?", defaultCategorySlug).Scan(&name)
			conn.Close()
			if err != nil || name != want {
				t.Errorf("existing %s: got default %q, %v, want %s", existing, name, err, want)
			}
		}
	}
}

// TestDeleteExpenseItem checks only the requested item is deleted.
func TestDeleteExpenseItem(t *testing.T) {
	for name, tc := range map[string]struct {
		id         string
		wantStatus int
		wantRows   int
	}{
		"existing":     {"1", http.StatusSeeOther, 1},
		"already gone": {"999", http.StatusSeeOther, 2},
		"missing ID":   {"", http.StatusBadRequest, 2},
		"non-numeric":  {"1 OR 1=1", http.StatusBadRequest, 2},
	} {
		t.Run(name, func(t *testing.T) {
			setupDB(t)
			for _, item := range []string{"Lunch", "Dinner"} {
				post(addExpenseItemHandler, url.Values{
					"name": {item}, "timestamp": {time.Now().Format("2006-01-02T15:04")}, "amount": {"5"}, "category_id": {"1"},
				})
			}
			if w := post(deleteExpenseItemHandler, url.Values{"id": {tc.id}}); w.Code != tc.wantStatus {
				t.Errorf("got status %d, want %d", w.Code, tc.wantStatus)
			}
			if n := countRows(t, "expense_items"); n != tc.wantRows {
				t.Errorf("got %d expense items, want %d", n, tc.wantRows)
			}
			if home := getHome(); !strings.Contains(home, "Dinner") || strings.Contains(home, "Lunch") != (tc.wantRows == 2) {
				t.Error("home page does not match the remaining items")
			}
		})
	}
}

// TestEditCannotMoveExpenseOutOfRange checks an edit to an old date is refused, and
// that the date inputs are limited to the same range.
func TestEditCannotMoveExpenseOutOfRange(t *testing.T) {
	setupDB(t)
	saved := url.Values{
		"id": {"1"}, "name": {"Lunch"}, "timestamp": {currentMonth() + "-01T10:00"}, "amount": {"5"}, "category_id": {"2"},
	}
	post(addExpenseItemHandler, saved)
	moved := maps.Clone(saved)
	moved.Set("timestamp", "2024-05-01T10:00")
	w := post(editExpenseItemHandler, moved)
	if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), `<small id="edit-timestamp-error">Enter a date from `) {
		t.Errorf("got status %d, want %d with a date error", w.Code, http.StatusUnprocessableEntity)
	}
	if form, err := loadExpenseForm(1); err != nil || form.Timestamp != saved.Get("timestamp") {
		t.Errorf("got date %s, %v, want it unchanged", form.Timestamp, err)
	}
	earliest, latest := dateRange(time.Now())
	limits := `min="` + earliest.Format("2006-01-02T15:04") + `" max="` + latest.Format("2006-01-02T15:04") + `"`
	if n := strings.Count(w.Body.String(), limits); n != 2 {
		t.Errorf("got %d date inputs with %s, want 2", n, limits)
	}
}

// TestDeleteIgnoresGet checks that following a link cannot delete an item.
func TestDeleteIgnoresGet(t *testing.T) {
	setupDB(t)
	post(addExpenseItemHandler, url.Values{
		"name": {"Lunch"}, "timestamp": {earlierMonth() + "-28T12:48"}, "amount": {"5"}, "category_id": {"1"},
	})
	deleteExpenseItemHandler(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/delete-expense-item?id=1", nil))
	if n := countRows(t, "expense_items"); n != 1 {
		t.Errorf("got %d expense items, want 1", n)
	}
}

// TestEditFormIsFilledIn checks the edit page shows the saved values.
func TestEditFormIsFilledIn(t *testing.T) {
	setupDB(t)
	timestamp := time.Now().Format("2006-01-02T15:04")
	post(addExpenseItemHandler, url.Values{
		"name": {"Lunch"}, "description": {"Soup"}, "timestamp": {timestamp}, "amount": {"5.5"}, "category_id": {"1"},
	})
	for id, wantStatus := range map[string]int{"1": http.StatusOK, "999": http.StatusNotFound, "x": http.StatusBadRequest} {
		w := httptest.NewRecorder()
		editExpenseItemHandler(w, httptest.NewRequest(http.MethodGet, "/edit-expense-item?id="+id, nil))
		if w.Code != wantStatus {
			t.Errorf("id %s: got status %d, want %d", id, w.Code, wantStatus)
		}
		if wantStatus != http.StatusOK {
			continue
		}
		for _, want := range []string{
			`class="editing" id="expense-1"`, `action="/edit-expense-item#expense-1"`, `name="id" value="1"`, `value="Lunch"`,
			`value="Soup"`, `value="` + timestamp + `"`, `value="5.50"`, `<option value="1" selected>`,
		} {
			if !strings.Contains(w.Body.String(), want) {
				t.Errorf("page is missing %s", want)
			}
		}
	}
	if home := getHome(); strings.Contains(home, `class="editing"`) {
		t.Error("home page shows a row being edited")
	}
}

// TestEditExpenseItem checks edits change only the requested item, and only if valid.
func TestEditExpenseItem(t *testing.T) {
	for name, tc := range map[string]struct {
		id, amount string
		wantStatus int
	}{
		"valid":          {"1", "9.99", http.StatusSeeOther},
		"invalid amount": {"1", "-1", http.StatusUnprocessableEntity},
		"unknown ID":     {"999", "9.99", http.StatusNotFound},
		"non-numeric ID": {"x", "9.99", http.StatusBadRequest},
	} {
		t.Run(name, func(t *testing.T) {
			setupDB(t)
			timestamp := time.Now().Format("2006-01-02T15:04")
			if _, err := db.Exec("INSERT INTO categories (name) VALUES ('Travel')"); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				post(addExpenseItemHandler, url.Values{
					"name": {"Lunch"}, "timestamp": {timestamp}, "amount": {"5"}, "category_id": {"1"},
				})
			}
			w := post(editExpenseItemHandler, url.Values{
				"id": {tc.id}, "name": {"Train"}, "description": {"Return"}, "timestamp": {earlierMonth() + "-27T08:00"},
				"amount": {tc.amount}, "category_id": {"2"},
			})
			if w.Code != tc.wantStatus {
				t.Errorf("got status %d, want %d", w.Code, tc.wantStatus)
			}
			if tc.wantStatus == http.StatusUnprocessableEntity {
				for _, want := range []string{`class="editing" id="expense-1"`, `<small id="edit-amount-error">`, `value="-1"`} {
					if !strings.Contains(w.Body.String(), want) {
						t.Errorf("page is missing %s", want)
					}
				}
			}
			original := ExpenseForm{ID: 1, Name: "Lunch", Timestamp: timestamp, Amount: "5.00", CategoryID: 1}
			want := original
			if tc.wantStatus == http.StatusSeeOther {
				want = ExpenseForm{ID: 1, Name: "Train", Description: "Return", Timestamp: earlierMonth() + "-27T08:00", Amount: "9.99", CategoryID: 2}
			}
			other := original
			other.ID = 2
			for _, want := range []ExpenseForm{want, other} {
				got, err := loadExpenseForm(want.ID)
				if err != nil || !reflect.DeepEqual(got, want) {
					t.Errorf("got %+v, %v, want %+v", got, err, want)
				}
			}
		})
	}
}
