//go:build browser

package internal

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/page"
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
	t.Run("unavailable", func(t *testing.T) { checkFailedEdit(t, false) })
	t.Run("lost response", func(t *testing.T) { checkFailedEdit(t, true) })
}

// checkFailedEdit verifies the draft and retry behavior for t. If committed,
// the server saves the edit before cutting the connection without sending headers.
func checkFailedEdit(t *testing.T, committed bool) {
	app := newTestApp(t)
	handler := app.newHandler()
	var attempts atomic.Int32
	b := browserForHandler(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/edit-expense-item" && attempts.Add(1) == 1 {
			if committed {
				handler.ServeHTTP(httptest.NewRecorder(), r)
				panic(http.ErrAbortHandler)
			}
			http.Error(w, "Unavailable", http.StatusServiceUnavailable)
			return
		}
		handler.ServeHTTP(w, r)
	}))
	b.do(chromedp.Navigate(b.url))
	b.addLunch()
	b.do(chromedp.Click(chromedp.CSS("#expense-1 a")))
	b.wait("!!document.querySelector('#edit-form')")
	b.do(chromedp.SetValue(chromedp.CSS("#expense-1 [name=amount]"), "17.25"),
		chromedp.Click(chromedp.CSS("#edit-form button")))
	b.wait(`!!document.querySelector('#edit-form [role=alert]') || !document.querySelector('#edit-form')`)
	if n := attempts.Load(); n != 1 {
		t.Fatalf("one click sent %d edit requests", n)
	}
	if saved := app.countRows(t, "expense_items WHERE amount_cents=1725") == 1; saved != committed {
		t.Fatalf("first edit saved = %v, want %v", saved, committed)
	}
	b.wait(`document.querySelector('#expense-1 [name=amount]')?.value === '17.25'`)
	b.do(chromedp.Click(chromedp.CSS("#edit-form button")))
	b.wait(`document.querySelector('#expense-1 .amount')?.textContent === '$17.25'`)
	if n := attempts.Load(); n != 2 {
		t.Fatalf("got %d requests after explicit retry, want 2", n)
	}
}

// TestBrowserLatestEditWins holds an already received response until the newer edit is visible.
func TestBrowserLatestEditWins(t *testing.T) {
	b := newBrowser(t)
	b.do(chromedp.Navigate(b.url))
	b.addLunch()
	// Even an aborted fetch can have finished reading its body before cancellation.
	b.do(chromedp.Evaluate[chromedp.Void](`
		const originalFetch = window.fetch;
		window.fetch = async (...args) => {
			window.fetch = originalFetch;
			const response = await originalFetch(...args);
			const body = await response.text();
			response.text = () => new Promise(resolve => {
				window.releaseFirst = () => resolve(body);
			});
			return response;
		};`), chromedp.Click(chromedp.CSS("#expense-1 a")))
	b.wait("typeof window.releaseFirst === 'function'")
	b.do(chromedp.Click(chromedp.CSS("#category-2 header a")))
	b.wait("!!document.querySelector('#edit-category-form')")
	b.do(chromedp.SetValue(chromedp.CSS("#edit-category-form [name=name]"), "Draft"))
	kept, err := chromedp.Run(b.ctx, chromedp.Evaluate[bool](`
		window.releaseFirst();
		new Promise(resolve => requestAnimationFrame(() => resolve(
			document.querySelector('#edit-category-form [name=name]')?.value === 'Draft' &&
			!document.querySelector('#edit-form'))))`, chromedp.EvalAwaitPromise))
	if err != nil || !kept {
		t.Fatalf("late edit replaced the newer draft: kept=%v, err=%v", kept, err)
	}
}

// TestBrowserSingleInlineSave submits twice and opens another editor before the save completes.
func TestBrowserSingleInlineSave(t *testing.T) {
	b := newBrowser(t)
	b.do(chromedp.Navigate(b.url))
	b.addLunch()
	b.do(chromedp.Click(chromedp.CSS("#expense-1 a")))
	b.wait("!!document.querySelector('#edit-form')")
	b.do(chromedp.SetValue(chromedp.CSS("#expense-1 [name=amount]"), "44.21"))
	requests, err := chromedp.Run(b.ctx, chromedp.Evaluate[int](`
		const fetchRequest = window.fetch;
		let requests = 0;
		window.fetch = (...args) => { requests++; return fetchRequest(...args); };
		const edit = document.querySelector('#edit-form');
		edit.requestSubmit();
		edit.requestSubmit();
		document.querySelector('#category-2 header a').click();
		requests`))
	if err != nil || requests != 1 {
		t.Fatalf("expected one save and no competing edit, got %d requests: %v", requests, err)
	}
	b.wait(`document.querySelector('#expense-1 .amount')?.textContent === '$44.21'`)
	b.do(chromedp.Click(chromedp.CSS("#category-2 header a")))
	b.wait("!!document.querySelector('#edit-category-form')")
}

// TestBrowserSingleExpenseSubmit checks a second submit is blocked even when it bypasses the button.
func TestBrowserSingleExpenseSubmit(t *testing.T) {
	b := newBrowser(t)
	b.do(chromedp.Navigate(b.url))
	b.fillLunch()
	// The redirected page shares session storage, so we can inspect both events after navigation.
	res, err := chromedp.RunResponse(b.ctx, chromedp.Evaluate[chromedp.Void](`
		const expense = document.querySelector('form[action="/add-expense-item"]');
		sessionStorage.submits = "";
		window.addEventListener("submit", event => {
			sessionStorage.submits += event.defaultPrevented ? "blocked" : "sent";
		});
		expense.requestSubmit();
		expense.requestSubmit();
	`))
	if err != nil || res == nil || res.Status != http.StatusOK {
		t.Fatalf("expense submit: %+v, %v", res, err)
	}
	b.wait(`sessionStorage.submits === 'sentblocked' &&
		document.querySelector('#month-total strong').textContent === '$12.50'`)
	b.moveHistory(-1)
	b.wait(`document.querySelector('form[action="/add-expense-item"] button')?.disabled === false &&
		!document.querySelector('#month-form select').disabled`)
}

// TestBrowserStoppedSubmission checks that stopping a pending page load allows a retry.
func TestBrowserStoppedSubmission(t *testing.T) {
	app := newTestApp(t).newHandler()
	started := make(chan struct{})
	release := make(chan struct{})
	var attempts atomic.Int32
	b := browserForHandler(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/add-expense-item" && attempts.Add(1) == 1 {
			close(started)
			select {
			case <-r.Context().Done():
			case <-release:
			}
			return
		}
		app.ServeHTTP(w, r)
	}))
	defer close(release)
	b.do(chromedp.Navigate(b.url))
	b.fillLunch()
	b.do(chromedp.Click(chromedp.CSS(addExpense + " button")))
	select {
	case <-started:
	case <-b.ctx.Done():
		t.Fatal(b.ctx.Err())
	}
	if _, err := chromedp.Call(b.ctx, page.StopLoading, cdp.Empty{}); err != nil {
		t.Fatal(err)
	}
	b.wait(`!document.querySelector('form[action="/add-expense-item"] button').disabled`)
	b.submit(addExpense + " button")
	b.wait(`document.querySelector('#month-total strong').textContent === '$12.50'`)
}

// TestBrowserExpenseSeconds checks both forms accept the last second of the month.
func TestBrowserExpenseSeconds(t *testing.T) {
	b := newBrowser(t)
	b.do(chromedp.Navigate(b.url))
	b.fillLunch()
	_, latest := dateRange(time.Now())
	stamp := latest.Format("2006-01-02T15:04:05")
	b.do(chromedp.SetValue(chromedp.CSS(addExpense+" [name=timestamp]"), stamp))
	b.wait(`document.querySelector('form[action="/add-expense-item"] [name=timestamp]').validity.valid`)
	b.submit(addExpense + " button")
	b.checkTimestampAfterEdit(stamp, "11:59:59 PM")
}

// TestBrowserLegacyFraction checks a stored microsecond value opens and saves as whole seconds.
func TestBrowserLegacyFraction(t *testing.T) {
	app := newTestApp(t)
	stamp := currentMonth() + "-02T12:34:07"
	mustExec(t, app.db, `INSERT INTO expense_items (name, timestamp, amount_cents, category_id)
		VALUES ('Lunch', ?, 1250, 2)`, stamp+".123456")
	b := browserForHandler(t, app.newHandler())
	b.do(chromedp.Navigate(b.url))
	b.checkTimestampAfterEdit(stamp, "12:34:07 PM")
	var saved string
	if err := app.db.QueryRow("SELECT CAST(timestamp AS TEXT) FROM expense_items WHERE id=1").Scan(&saved); err != nil {
		t.Fatal(err)
	}
	if saved != stamp {
		t.Errorf("saved %q, want %q", saved, stamp)
	}
}

// checkTimestampAfterEdit changes only the amount and checks the input stamp and displayed time.
func (b browserTest) checkTimestampAfterEdit(stamp, display string) {
	b.t.Helper()
	b.do(chromedp.Click(chromedp.CSS("#expense-1 a")))
	validStamp := `document.querySelector('#expense-1 [name=timestamp]')?.value === '` + stamp + `' &&
		document.querySelector('#expense-1 [name=timestamp]').validity.valid`
	b.wait(validStamp)
	b.do(chromedp.SetValue(chromedp.CSS("#expense-1 [name=amount]"), "13.50"),
		chromedp.Click(chromedp.CSS("#edit-form button")))
	b.wait(`document.querySelector('#expense-1 .amount')?.textContent === '$13.50' &&
		document.querySelector('#expense-1 .date').textContent.includes('` + display + `')`)
	b.do(chromedp.Click(chromedp.CSS("#expense-1 a")))
	b.wait(validStamp)
}
