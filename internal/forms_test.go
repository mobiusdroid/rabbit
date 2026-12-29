package internal

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// TestRejectedInputIsRedisplayed checks submitted values survive, HTML-escaped.
func TestRejectedInputIsRedisplayed(t *testing.T) {
	app := newTestApp(t)
	body := post(app.addExpenseItemHandler, url.Values{
		"name": {`"><script>`}, "timestamp": {earlierMonth() + "-28T12:48"}, "amount": {"-5"}, "category_id": {"1"},
	}).Body.String()
	assertContains(t, body,
		`value="`+earlierMonth()+`-28T12:48"`, `value="-5"`, `<option value="1" selected>`,
		`aria-describedby="expense-amount-error"`, `<small id="expense-amount-error">`,
	)
	if strings.Contains(body, "<script>") {
		t.Error("submitted name was not escaped")
	}
}

// TestOversizedFormIsRejected checks the request body limit.
func TestOversizedFormIsRejected(t *testing.T) {
	app := newTestApp(t)
	w := post(app.addCategoryHandler, url.Values{"name": {strings.Repeat("a", maxFormBytes)}})
	if w.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("got status %d, want %d", w.Code, http.StatusRequestEntityTooLarge)
	}
}

// TestWriteRoutesRedirect checks GET requests redirect home without deleting records.
func TestWriteRoutesRedirect(t *testing.T) {
	app := newTestApp(t)
	app.addExpense(t, earlierMonth(), "Lunch", "5", 2)
	handler := app.newHandler()
	for _, path := range []string{
		"/add-category", "/delete-category", "/delete-category?id=2",
		"/add-expense-item", "/delete-expense-item", "/delete-expense-item?id=1", "/set-budget",
	} {
		w := serveRequest(handler, httptest.NewRequest(http.MethodGet, "http://localhost"+path, nil))
		if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/" {
			t.Errorf("%s returned %d to %q, want 303 to /", path, w.Code, w.Header().Get("Location"))
		}
	}
	if app.countRows(t, "categories") != 2 || app.countRows(t, "expense_items") != 1 {
		t.Error("GET deleted a category or expense")
	}
}
