package internal

import (
	"bytes"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// newTestApp returns an isolated app with the default category (ID 1) and Food
// (ID 2). The pool closes automatically when t finishes.
func newTestApp(t *testing.T) *App {
	t.Helper()
	conn, err := openDB(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	if _, err := conn.Exec("INSERT INTO categories (name) VALUES ('Food')"); err != nil {
		t.Fatal(err)
	}
	return &App{db: conn}
}

// post submits values to handler and returns the recorded response.
func post(handler http.HandlerFunc, values url.Values) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(values.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	handler(w, r)
	return w
}

// mustPost submits values to handler and fails t unless the save redirects.
func mustPost(t *testing.T, handler http.HandlerFunc, values url.Values) {
	t.Helper()
	if w := post(handler, values); w.Code != http.StatusSeeOther {
		t.Fatalf("posting %v returned %d, want 303", values, w.Code)
	}
}

// addExpense records name and amount under categoryID on the first day of month
// (YYYY-MM). It fails t on rejection and returns the form for reuse in edits.
func (app *App) addExpense(t *testing.T, month, name, amount string, categoryID int) url.Values {
	t.Helper()
	values := url.Values{
		"name": {name}, "timestamp": {month + "-01T00:00"},
		"amount": {amount}, "category_id": {strconv.Itoa(categoryID)},
	}
	mustPost(t, app.addExpenseItemHandler, values)
	return values
}

// setBudget saves amount for month (YYYY-MM) and fails t if the form is rejected.
func (app *App) setBudget(t *testing.T, month, amount string) {
	t.Helper()
	mustPost(t, app.setBudgetHandler, url.Values{"month": {month}, "amount": {amount}})
}

// getHome returns the rendered home page.
func (app *App) getHome() string {
	w := httptest.NewRecorder()
	app.homeHandler(w, httptest.NewRequest(http.MethodGet, "/", nil))
	return w.Body.String()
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
func (app *App) countRows(t *testing.T, table string) int {
	t.Helper()
	var n int
	if err := app.db.QueryRow("SELECT COUNT(*) FROM " + table).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// captureLogs returns the standard log output until t finishes. Tests using
// this helper must run sequentially because the standard logger is shared.
func captureLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var logged bytes.Buffer
	previous := log.Writer()
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(previous) })
	return &logged
}
