//go:build browser

package internal

import (
	"net/http"
	"sync/atomic"
	"testing"

	"github.com/chromedp/chromedp"
)

// TestBrowserExpenseEditing checks that editing and cancelling preserve other form inputs.
func TestBrowserExpenseEditing(t *testing.T) {
	b := newBrowser(t)
	b.do(chromedp.Navigate(b.url))
	b.addLunch()
	b.do(chromedp.SendKeys(chromedp.CSS(addExpense+" [name=name]"), "Unfinished"),
		chromedp.Click(chromedp.CSS("#expense-1 a")))
	b.wait(`document.querySelector('#edit-form') !== null`)
	b.do(chromedp.SetValue(chromedp.CSS("#expense-1 [name=amount]"), "99"),
		chromedp.Click(chromedp.CSS("#expense-1 a")))
	b.wait(`document.querySelector('#expense-1 .amount')?.textContent === '$12.50'`)
	b.do(chromedp.Click(chromedp.CSS("#expense-1 a")))
	b.wait(`document.querySelector('#edit-form') !== null`)
	b.do(chromedp.SetValue(chromedp.CSS("#expense-1 [name=amount]"), "13.51"),
		chromedp.Click(chromedp.CSS("#edit-form button")))
	b.wait(`document.querySelector('#expense-1 .amount')?.textContent === '$13.51'`)
	b.wait(`document.querySelector('#month-total').textContent.includes('$13.51') &&
		document.querySelector('#history .month:last-child .tip').textContent.includes('$13.51') &&
		document.querySelector('#category-history .month:last-child .tip').textContent.includes('$13.51') &&
		document.querySelector('form[action="/add-expense-item"] [name=name]').value === "Unfinished"`)
}

// TestBrowserFailedEdit ensures only an explicit retry can submit the edit again.
func TestBrowserFailedEdit(t *testing.T) {
	app := newTestApp(t).newHandler()
	var attempts atomic.Int32
	b := browserForHandler(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/edit-expense-item" && attempts.Add(1) == 1 {
			http.Error(w, "Unavailable", http.StatusServiceUnavailable)
			return
		}
		app.ServeHTTP(w, r)
	}))
	b.do(chromedp.Navigate(b.url))
	b.addLunch()
	b.do(chromedp.Click(chromedp.CSS("#expense-1 a")))
	b.wait("!!document.querySelector('#edit-form')")
	b.do(chromedp.SetValue(chromedp.CSS("#expense-1 [name=amount]"), "17.25"),
		chromedp.Click(chromedp.CSS("#edit-form button")))
	b.wait(`!!document.querySelector('#edit-form [role=alert]')`)
	if n := attempts.Load(); n != 1 {
		t.Fatalf("one click sent %d edit requests", n)
	}
	b.wait(`document.querySelector('#expense-1 [name=amount]')?.value === '17.25'`)
	b.do(chromedp.Click(chromedp.CSS("#edit-form button")))
	b.wait(`document.querySelector('#expense-1 .amount')?.textContent === '$17.25'`)
}
