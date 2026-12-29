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

// TestOversizedFormIsRejected checks the request body limit.
func TestOversizedFormIsRejected(t *testing.T) {
	app := newTestApp(t)
	w := post(app.addCategoryHandler, url.Values{"name": {strings.Repeat("a", maxFormBytes)}})
	if w.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("got status %d, want %d", w.Code, http.StatusRequestEntityTooLarge)
	}
}

// TestDeleteIgnoresGet checks that following a link cannot delete an item.
func TestDeleteIgnoresGet(t *testing.T) {
	app := newTestApp(t)
	post(app.addExpenseItemHandler, url.Values{
		"name": {"Lunch"}, "timestamp": {earlierMonth() + "-28T12:48"}, "amount": {"5"}, "category_id": {"1"},
	})
	app.deleteExpenseItemHandler(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/delete-expense-item?id=1", nil))
	if n := app.countRows(t, "expense_items"); n != 1 {
		t.Errorf("got %d expense items, want 1", n)
	}
}

// TestWriteRoutesRedirect checks that opening a submission URL returns home.
func TestWriteRoutesRedirect(t *testing.T) {
	handler := newTestApp(t).newHandler()
	for _, path := range []string{"/add-category", "/delete-category", "/add-expense-item", "/delete-expense-item", "/set-budget"} {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "http://localhost"+path, nil))
		if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/" {
			t.Errorf("%s returned %d to %q, want 303 to /", path, w.Code, w.Header().Get("Location"))
		}
	}
}
