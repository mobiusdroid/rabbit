package internal

import (
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

// TestDateRange checks the local month wins even when UTC has reached March.
func TestDateRange(t *testing.T) {
	now := time.Date(2024, time.February, 29, 23, 30, 0, 0, time.FixedZone("UTC-5", -5*60*60))
	first, last := dateRange(now)
	if first.Format(localSecond) != "2023-03-01T00:00:00" || last.Format(localSecond) != "2024-02-29T23:59:59" {
		t.Fatalf("unexpected date range %v to %v", first, last)
	}
	slots := monthSlots(now)
	if !slots[0].Start.Equal(first) || !slots[len(slots)-1].Start.Equal(time.Date(2024, time.February, 1, 0, 0, 0, 0, time.UTC)) {
		t.Error("chart months disagree with the date limits")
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
		current.Format("2006-01-02"):               {current, false},
		"2026-13":                                  {current, false},
		"x":                                        {current, false},
	} {
		if start, ok := selectMonth(value); !start.Equal(want.start) || ok != want.ok {
			t.Errorf("%q: got %v, %v, want %v, %v", value, start, ok, want.start, want.ok)
		}
	}
}

// TestPreviousMonth checks every change made while viewing an earlier month saves
// that month's balance, leaves the current one alone, and returns to that month.
func TestPreviousMonth(t *testing.T) {
	app := newTestApp(t)
	start := monthSlots(time.Now())[8].Start
	month, home := start.Format("2006-01"), "/?month="+start.Format("2006-01")
	post(app.setBudgetHandler, url.Values{"month": {currentMonth()}, "amount": {"500"}})

	expense := url.Values{
		"id": {"1"}, "name": {"Old lunch"}, "timestamp": {month + "-28T10:00"}, "amount": {"30"}, "category_id": {"2"}, "month": {month},
	}
	edited := maps.Clone(expense)
	edited.Set("amount", "120")
	for _, tc := range []struct {
		step             string
		handler          http.HandlerFunc
		values           url.Values
		surplus, deficit Money
	}{
		{"budget", app.setBudgetHandler, url.Values{"amount": {"100"}, "month": {month}}, 10000, 0},
		{"add", app.addExpenseItemHandler, expense, 7000, 0},
		{"edit", app.editExpenseItemHandler, edited, 0, 2000},
		{"edit category", app.editCategoryHandler, url.Values{"id": {"2"}, "name": {"Meals"}, "month": {month}}, 0, 2000},
		{"delete category", app.deleteCategoryHandler, url.Values{"id": {"2"}, "month": {month}}, 0, 2000},
		{"add category", app.addCategoryHandler, url.Values{"name": {"Pets"}, "month": {month}}, 0, 2000},
		{"delete", app.deleteExpenseItemHandler, url.Values{"id": {"1"}, "month": {month}}, 10000, 0},
	} {
		w := post(tc.handler, tc.values)
		if got := w.Header().Get("Location"); w.Code != http.StatusSeeOther || got != home {
			t.Errorf("%s: got status %d to %q, want a redirect to %s", tc.step, w.Code, got, home)
		}
		app.checkBalance(t, tc.step, month, tc.surplus, tc.deficit)
		app.checkBalance(t, tc.step, currentMonth(), 50000, 0)
	}
}

// TestPreviousMonthIsShown checks the page shows only the chosen month.
func TestPreviousMonthIsShown(t *testing.T) {
	app := newTestApp(t)
	start := monthSlots(time.Now())[8].Start
	month := start.Format("2006-01")
	for name, date := range map[string]string{"Old lunch": month, "New lunch": currentMonth()} {
		post(app.addExpenseItemHandler, url.Values{
			"name": {name}, "timestamp": {date + "-01T10:00"}, "amount": {"30"}, "category_id": {"2"},
		})
	}
	post(app.setBudgetHandler, url.Values{"amount": {"75"}, "month": {month}})

	w := httptest.NewRecorder()
	app.homeHandler(w, httptest.NewRequest(http.MethodGet, "/?month="+month, nil))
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
	if home := app.getHome(); strings.Contains(home, "Old lunch") || !strings.Contains(home, "New lunch") || strings.Contains(home, "-01T12:00") {
		t.Error("the default page should show the current month, with no date filled in")
	}
}

// TestEveryFormKeepsTheMonth checks no form or link drops the month being viewed.
func TestEveryFormKeepsTheMonth(t *testing.T) {
	app := newTestApp(t)
	month := monthSlots(time.Now())[8].Start.Format("2006-01")
	for range 2 {
		post(app.addExpenseItemHandler, url.Values{
			"name": {"Lunch"}, "timestamp": {month + "-01T10:00"}, "amount": {"30"}, "category_id": {"2"},
		})
	}
	for path, handler := range map[string]http.HandlerFunc{
		"/?": app.homeHandler, "/edit-expense-item?id=1&": app.editExpenseItemHandler, "/edit-category?id=2&": app.editCategoryHandler,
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
