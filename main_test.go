package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// setupDB points the global db at a temporary database with one category, ID 1.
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
			wantStatus, wantRows := http.StatusSeeOther, 2
			if tc.wantError != "" {
				wantStatus, wantRows = http.StatusUnprocessableEntity, 1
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
	for name, tc := range map[string]struct {
		field, value, wantError string
	}{
		"valid":                {"amount", "12.50", ""},
		"zero amount":          {"amount", "0", ""},
		"largest amount":       {"amount", "99999999.99", ""},
		"no leading zero":      {"amount", ".5", ""},
		"date with seconds":    {"timestamp", "2026-11-28T12:48:30", ""},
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
		"half-typed year":      {"timestamp", "0026-11-28T12:48", "Enter a year from 2000 to 2099."},
		"non-numeric category": {"category_id", "x", "Choose a category."},
		"unknown category":     {"category_id", "999", "Choose an existing category."},
	} {
		t.Run(name, func(t *testing.T) {
			setupDB(t)
			values := url.Values{
				"name": {"Lunch"}, "description": {""}, "timestamp": {"2026-11-28T12:48"},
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
		"name": {`"><script>`}, "timestamp": {"2026-11-28T12:48"}, "amount": {"-5"}, "category_id": {"1"},
	}).Body.String()
	for _, want := range []string{
		`value="2026-11-28T12:48"`, `value="-5"`, `<option value="1" selected>`,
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
