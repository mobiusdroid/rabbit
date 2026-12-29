package internal

import (
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"
)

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
		"milliseconds":         {"timestamp", earlierMonth() + "-28T12:48:30.125", "Use whole seconds"},
		"microseconds":         {"timestamp", earlierMonth() + "-28T12:48:30.123456", "Use whole seconds"},
		"comma fraction":       {"timestamp", earlierMonth() + "-28T12:48:30,123", "Use whole seconds"},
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
			app := newTestApp(t)
			values := url.Values{
				"name": {"Lunch"}, "description": {""}, "timestamp": {earlierMonth() + "-28T12:48"},
				"amount": {"14.50"}, "category_id": {"1"},
			}
			values.Set(tc.field, tc.value)
			w := post(app.addExpenseItemHandler, values)
			wantStatus, wantRows := http.StatusSeeOther, 1
			if tc.wantError != "" {
				wantStatus, wantRows = http.StatusUnprocessableEntity, 0
			}
			if w.Code != wantStatus || !strings.Contains(w.Body.String(), tc.wantError) {
				t.Errorf("got status %d, want %d with %q", w.Code, wantStatus, tc.wantError)
			}
			if n := app.countRows(t, "expense_items"); n != wantRows {
				t.Errorf("got %d expense items, want %d", n, wantRows)
			}
		})
	}
}

// TestSavedExpenseIsShown checks a saved item appears on the home page.
func TestSavedExpenseIsShown(t *testing.T) {
	app := newTestApp(t)
	now := time.Now()
	post(app.addExpenseItemHandler, url.Values{
		"name": {"Lunch"}, "timestamp": {now.Format("2006-01-02T15:04")}, "amount": {".5"}, "category_id": {"1"},
	})
	w := httptest.NewRecorder()
	app.homeHandler(w, httptest.NewRequest(http.MethodGet, "/", nil))
	for _, want := range []string{"Lunch", "$0.50", now.Format("Jan 2, 2006 @ 3:04 PM")} {
		if !strings.Contains(w.Body.String(), want) {
			t.Errorf("page is missing %q", want)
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
			app := newTestApp(t)
			for _, item := range []string{"Lunch", "Dinner"} {
				post(app.addExpenseItemHandler, url.Values{
					"name": {item}, "timestamp": {time.Now().Format("2006-01-02T15:04")}, "amount": {"5"}, "category_id": {"1"},
				})
			}
			if w := post(app.deleteExpenseItemHandler, url.Values{"id": {tc.id}}); w.Code != tc.wantStatus {
				t.Errorf("got status %d, want %d", w.Code, tc.wantStatus)
			}
			if n := app.countRows(t, "expense_items"); n != tc.wantRows {
				t.Errorf("got %d expense items, want %d", n, tc.wantRows)
			}
			if home := app.getHome(); !strings.Contains(home, "Dinner") || strings.Contains(home, "Lunch") != (tc.wantRows == 2) {
				t.Error("home page does not match the remaining items")
			}
		})
	}
}

// TestEditCannotMoveExpenseOutOfRange checks an edit to an old date is refused, and
// that the date inputs are limited to the same range.
func TestEditCannotMoveExpenseOutOfRange(t *testing.T) {
	app := newTestApp(t)
	saved := url.Values{
		"id": {"1"}, "name": {"Lunch"}, "timestamp": {currentMonth() + "-01T10:00"}, "amount": {"5"}, "category_id": {"2"},
	}
	post(app.addExpenseItemHandler, saved)
	moved := maps.Clone(saved)
	moved.Set("timestamp", "2024-05-01T10:00")
	w := post(app.editExpenseItemHandler, moved)
	if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), `<small id="edit-timestamp-error">Enter a date from `) {
		t.Errorf("got status %d, want %d with a date error", w.Code, http.StatusUnprocessableEntity)
	}
	if form, err := loadExpenseForm(app.db, 1); err != nil || form.Timestamp != saved.Get("timestamp") {
		t.Errorf("got date %s, %v, want it unchanged", form.Timestamp, err)
	}
	earliest, latest := dateRange(time.Now())
	limits := `step="1" min="` + earliest.Format("2006-01-02T15:04:05") + `" max="` + latest.Format("2006-01-02T15:04:05") + `"`
	if n := strings.Count(w.Body.String(), limits); n != 2 {
		t.Errorf("got %d date inputs with %s, want 2", n, limits)
	}
}

// TestEditFormIsFilledIn checks the edit page shows the saved values.
func TestEditFormIsFilledIn(t *testing.T) {
	app := newTestApp(t)
	timestamp := time.Now().Format("2006-01-02T15:04")
	post(app.addExpenseItemHandler, url.Values{
		"name": {"Lunch"}, "description": {"Soup"}, "timestamp": {timestamp}, "amount": {"5.5"}, "category_id": {"1"},
	})
	for id, wantStatus := range map[string]int{"1": http.StatusOK, "999": http.StatusNotFound, "x": http.StatusBadRequest} {
		w := httptest.NewRecorder()
		app.editExpenseItemHandler(w, httptest.NewRequest(http.MethodGet, "/edit-expense-item?id="+id, nil))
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
	if home := app.getHome(); strings.Contains(home, `class="editing"`) {
		t.Error("home page shows a row being edited")
	}
}

// TestEditExpenseItem checks edits change only the requested item, and only if valid.
func TestEditExpenseItem(t *testing.T) {
	for name, tc := range map[string]struct {
		id, amount string
		wantStatus int
	}{
		"valid":               {"1", "9.99", http.StatusSeeOther},
		"invalid amount":      {"1", "-1", http.StatusUnprocessableEntity},
		"missing and invalid": {"999", "-1", http.StatusNotFound},
		"unknown ID":          {"999", "9.99", http.StatusNotFound},
		"non-numeric ID":      {"x", "9.99", http.StatusBadRequest},
	} {
		t.Run(name, func(t *testing.T) {
			app := newTestApp(t)
			timestamp := time.Now().Format("2006-01-02T15:04")
			if _, err := app.db.Exec("INSERT INTO categories (name) VALUES ('Travel')"); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				post(app.addExpenseItemHandler, url.Values{
					"name": {"Lunch"}, "timestamp": {timestamp}, "amount": {"5"}, "category_id": {"1"},
				})
			}
			w := post(app.editExpenseItemHandler, url.Values{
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
				got, err := loadExpenseForm(app.db, want.ID)
				if err != nil || !reflect.DeepEqual(got, want) {
					t.Errorf("got %+v, %v, want %+v", got, err, want)
				}
			}
		})
	}
}

// TestCategoryDisappearsDuringSave checks that a stale category rejects both adds and edits without changing balances.
func TestCategoryDisappearsDuringSave(t *testing.T) {
	for _, operation := range []string{"INSERT", "UPDATE"} {
		t.Run(operation, func(t *testing.T) {
			app := newTestApp(t)
			values := url.Values{
				"name": {"Lunch"}, "timestamp": {currentMonth() + "-01T12:00"}, "amount": {"5"}, "category_id": {"1"},
			}
			if w := post(app.addExpenseItemHandler, values); w.Code != http.StatusSeeOther {
				t.Fatal(w.Code)
			}
			post(app.setBudgetHandler, url.Values{"month": {currentMonth()}, "amount": {"10"}})
			handler := app.addExpenseItemHandler
			if operation == "UPDATE" {
				handler = app.editExpenseItemHandler
				values.Set("id", "1")
			}
			// A trigger makes the category disappear after validation without relying on goroutine timing.
			if _, err := app.db.Exec(`CREATE TRIGGER remove_category BEFORE ` + operation + ` ON expense_items
				BEGIN DELETE FROM categories WHERE id = NEW.category_id; END`); err != nil {
				t.Fatal(err)
			}
			values.Set("category_id", "2")
			values.Set("amount", "20")
			w := post(handler, values)
			if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "Choose an existing category.") ||
				!strings.Contains(w.Body.String(), `value="20"`) {
				t.Errorf("expected category error and submitted amount, got status %d", w.Code)
			}
			form, err := loadExpenseForm(app.db, 1)
			if err != nil || form.Amount != "5.00" || form.CategoryID != 1 || app.countRows(t, "expense_items") != 1 {
				t.Errorf("expenses changed after rejected save: %+v, %v", form, err)
			}
			app.checkBalance(t, operation, currentMonth(), 500, 0)
		})
	}
}

// TestExpenseTimestampRoundTrip checks an amount-only edit retains the original local time.
func TestExpenseTimestampRoundTrip(t *testing.T) {
	for _, clock := range []string{"12:34", "12:34:07"} {
		t.Run(clock, func(t *testing.T) {
			app := newTestApp(t)
			stamp := currentMonth() + "-02T" + clock
			values := url.Values{
				"name": {"Lunch"}, "timestamp": {stamp}, "amount": {"5"}, "category_id": {"2"},
			}
			if w := post(app.addExpenseItemHandler, values); w.Code != http.StatusSeeOther {
				t.Fatalf("add returned %d", w.Code)
			}
			form, err := loadExpenseForm(app.db, 1)
			if err != nil {
				t.Fatal(err)
			}
			values.Set("id", "1")
			values.Set("timestamp", form.Timestamp)
			values.Set("amount", "6")
			if w := post(app.editExpenseItemHandler, values); w.Code != http.StatusSeeOther {
				t.Fatalf("edit returned %d", w.Code)
			}
			var saved string
			if err := app.db.QueryRow("SELECT CAST(timestamp AS TEXT) FROM expense_items WHERE id=1").Scan(&saved); err != nil {
				t.Fatal(err)
			}
			if saved != stamp {
				t.Errorf("edit changed timestamp from %q to %q", stamp, saved)
			}
		})
	}
}

// TestLegacyExpenseFractions checks that reading old expenses drops fractions only for display.
func TestLegacyExpenseFractions(t *testing.T) {
	for _, tc := range []struct{ stored, input, display string }{
		{"12:34:00.125", "12:34", "12:34 PM"},
		{"12:34:07.123456", "12:34:07", "12:34:07 PM"},
		{"23:59:59.999999999", "23:59:59", "11:59:59 PM"},
	} {
		t.Run(tc.stored, func(t *testing.T) {
			app := newTestApp(t)
			date := currentMonth() + "-02T"
			if _, err := app.db.Exec(`INSERT INTO expense_items (name, timestamp, amount_cents, category_id)
				VALUES ('Lunch', ?, 1250, 2)`, date+tc.stored); err != nil {
				t.Fatal(err)
			}
			form, err := loadExpenseForm(app.db, 1)
			if err != nil || form.Timestamp != date+tc.input {
				t.Fatalf("got %q, %v, want %q", form.Timestamp, err, date+tc.input)
			}
			if !strings.Contains(app.getHome(), "@ "+tc.display) {
				t.Errorf("missing displayed time %q", tc.display)
			}
			w := post(app.editExpenseItemHandler, url.Values{
				"id": {"1"}, "name": {"Lunch"}, "timestamp": {date + tc.stored}, "amount": {"10"}, "category_id": {"2"},
			})
			if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "Use whole seconds") {
				t.Errorf("expected fractional edit to be rejected, got %d", w.Code)
			}
			var saved string
			if err := app.db.QueryRow("SELECT CAST(timestamp AS TEXT) FROM expense_items WHERE id=1").Scan(&saved); err != nil || saved != date+tc.stored {
				t.Errorf("original timestamp changed: %q, %v", saved, err)
			}
		})
	}
}
