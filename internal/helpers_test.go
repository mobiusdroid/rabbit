package internal

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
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

// getHome returns the rendered home page.
func getHome() string {
	w := httptest.NewRecorder()
	homeHandler(w, httptest.NewRequest(http.MethodGet, "/", nil))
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
func countRows(t *testing.T, table string) int {
	t.Helper()
	var n int
	if err := db.QueryRow("SELECT COUNT(*) FROM " + table).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}
