package internal

import (
	"bytes"
	"database/sql"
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

// mustOpenDB opens and initializes path, failing t on error. The returned pool
// closes at cleanup unless the caller closes it earlier to test a restart.
func mustOpenDB(t testing.TB, path string) *sql.DB {
	t.Helper()
	db, err := openDB(path)
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	return db
}

// mustExec runs setup SQL on db with args and fails t if the statement fails.
func mustExec(t testing.TB, db *sql.DB, query string, args ...any) {
	t.Helper()
	if _, err := db.Exec(query, args...); err != nil {
		t.Fatal(err)
	}
}

// newTestApp returns an isolated app with the default category (ID 1) and Food
// (ID 2). The pool closes automatically when t finishes.
func newTestApp(t *testing.T) *App {
	t.Helper()
	conn := mustOpenDB(t, filepath.Join(t.TempDir(), "test.db"))
	mustExec(t, conn, "INSERT INTO categories (name) VALUES ('Food')")
	return &App{db: conn}
}

// formRequest returns a POST to target with values encoded as a browser form.
func formRequest(target string, values url.Values) *http.Request {
	r := httptest.NewRequest(http.MethodPost, target, strings.NewReader(values.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return r
}

// serveRequest runs r through handler and returns the recorded response.
func serveRequest(handler http.Handler, r *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	return w
}

// post submits values to handler and returns the recorded response.
func post(handler http.HandlerFunc, values url.Values) *httptest.ResponseRecorder {
	return serveRequest(handler, formRequest("/", values))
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

// assertContains reports each expected fragment missing from body at the test call site.
func assertContains(t *testing.T, body string, expected ...string) {
	t.Helper()
	for _, fragment := range expected {
		if !strings.Contains(body, fragment) {
			t.Errorf("page is missing %q", fragment)
		}
	}
}

// getPage returns the body for a GET to path on handler and fails t on an unexpected status.
func getPage(t *testing.T, handler http.HandlerFunc, path string, wantStatus int) string {
	t.Helper()
	w := serveRequest(handler, httptest.NewRequest(http.MethodGet, path, nil))
	if w.Code != wantStatus {
		t.Fatalf("GET %s returned %d, want %d", path, w.Code, wantStatus)
	}
	return w.Body.String()
}

// getHome returns the home page body or fails t if the request did not succeed.
func (app *App) getHome(t *testing.T) string {
	t.Helper()
	return getPage(t, app.homeHandler, "/", http.StatusOK)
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
