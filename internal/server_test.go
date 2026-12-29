package internal

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// TestStylesheetIsServed checks the page links to a stylesheet that can be loaded.
func TestStylesheetIsServed(t *testing.T) {
	app := newTestApp(t)
	if !strings.Contains(app.getHome(), `<link rel="stylesheet" href="/static/style.css">`) {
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

// TestServerErrors checks that failed database operations log their cause and return a safe response.
func TestServerErrors(t *testing.T) {
	app := newTestApp(t)
	handler := app.newHandler()
	if err := app.db.Close(); err != nil {
		t.Fatal(err)
	}
	logged := captureLogs(t)
	for _, tc := range []struct{ path, operation string }{
		{"/", "begin page snapshot"},
		{"/add-category", "add category"},
		{"/edit-category", "edit category"},
		{"/delete-category", "delete category"},
		{"/add-expense-item", "validate new expense"},
		{"/edit-expense-item", "validate edited expense"},
		{"/delete-expense-item", "delete expense"},
		{"/set-budget", "save budget"},
	} {
		t.Run(tc.operation, func(t *testing.T) {
			logged.Reset()
			values := url.Values{
				"id": {"2"}, "name": {"private-form-value"}, "category_id": {"2"},
				"month": {currentMonth()}, "timestamp": {currentMonth() + "-01T12:00"}, "amount": {"10"},
			}
			target := "http://localhost" + tc.path + "?note=private-query-value"
			r := httptest.NewRequest(http.MethodPost, target, strings.NewReader(values.Encode()))
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			if tc.path == "/" {
				r = httptest.NewRequest(http.MethodGet, target, nil)
			}
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, r)
			if w.Code != http.StatusInternalServerError || w.Body.String() != "Something went wrong. Please try again.\n" {
				t.Errorf("unexpected response: %d %q", w.Code, w.Body.String())
			}
			if !strings.Contains(logged.String(), tc.operation+": sql: database is closed") || strings.Contains(logged.String(), "private-") {
				t.Errorf("unexpected server log: %q", logged.String())
			}
		})
	}
}

// TestClientErrorsStayPublic checks expected input errors bypass internal error reporting.
func TestClientErrorsStayPublic(t *testing.T) {
	app := newTestApp(t)
	logged := captureLogs(t)
	for _, tc := range []struct {
		handler http.HandlerFunc
		values  url.Values
		status  int
		message string
	}{
		{app.setBudgetHandler, url.Values{"amount": {"10"}}, http.StatusBadRequest, "Choose one of the last 12 months"},
		{app.editExpenseItemHandler, url.Values{"id": {"999"}}, http.StatusNotFound, "Expense item not found"},
		{app.addCategoryHandler, url.Values{"name": {"Food"}}, http.StatusUnprocessableEntity, "A category with this name already exists."},
	} {
		w := post(tc.handler, tc.values)
		if w.Code != tc.status || !strings.Contains(w.Body.String(), tc.message) {
			t.Errorf("got status %d, want %d with %q", w.Code, tc.status, tc.message)
		}
	}
	if logged.Len() != 0 {
		t.Errorf("unexpected server log: %q", logged.String())
	}
}
