//go:build browser

package internal

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
)

// browserTest pairs a fresh headless browser with one temporary Rabbit server.
type browserTest struct {
	t   *testing.T
	ctx context.Context
	url string
}

// newBrowser starts a loopback server backed by a throwaway database and
// returns a browser whose process and temporary profile are cleaned up by t.
func newBrowser(t *testing.T) browserTest {
	t.Helper()
	return browserForHandler(t, newTestApp(t).newHandler())
}

// browserForHandler serves handler on loopback and returns a browser scoped to t.
func browserForHandler(t *testing.T, handler http.Handler) browserTest {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	options := chromedp.DefaultExecAllocatorOptions[:]
	path := os.Getenv("CHROME_BIN")
	if path == "" {
		// Prefer Chrome over distribution wrappers that may require a desktop session.
		path, _ = exec.LookPath("google-chrome")
	}
	if path != "" {
		options = append(options, chromedp.ExecPath(path))
	}
	alloc, stop := chromedp.NewExecAllocator(context.Background(), options...)
	t.Cleanup(stop)
	ctx, closeBrowser := chromedp.NewContext(alloc)
	t.Cleanup(closeBrowser)
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	t.Cleanup(cancel)
	return browserTest{t, ctx, server.URL}
}

// do runs steps in order and fails at the caller if a browser action fails.
func (b browserTest) do(steps ...chromedp.Action[chromedp.Void]) {
	b.t.Helper()
	if err := chromedp.Do(b.ctx, steps...); err != nil {
		b.t.Fatal(err)
	}
}

// wait waits for the DOM condition to become true after an asynchronous update.
func (b browserTest) wait(condition string) {
	b.t.Helper()
	if _, err := chromedp.Run(b.ctx, chromedp.Poll[bool](condition, chromedp.WithPollingTimeout(5*time.Second))); err != nil {
		b.t.Fatalf("waiting for %s: %v", condition, err)
	}
}

// submit clicks selector and waits for the resulting page load, including redirects.
func (b browserTest) submit(selector string) {
	b.t.Helper()
	res, err := chromedp.RunResponse(b.ctx, chromedp.Click(chromedp.CSS(selector)))
	if err != nil {
		b.t.Fatalf("submit %s: %v", selector, err)
	}
	if res == nil || res.Status != 200 {
		b.t.Fatalf("submit %s: unexpected response %+v", selector, res)
	}
}

const addExpense = `form[action="/add-expense-item"]`

// addLunch records a $12.50 Food expense using the form on the current page.
func (b browserTest) addLunch() {
	b.t.Helper()
	b.fillLunch()
	b.submit(addExpense + " button")
	b.wait(`document.querySelector('#category-2 #expense-1 .amount')?.textContent === '$12.50'`)
}

// fillLunch fills a valid expense form without submitting it.
func (b browserTest) fillLunch() {
	b.t.Helper()
	b.do(
		chromedp.SendKeys(chromedp.CSS(addExpense+" [name=name]"), "Lunch"),
		chromedp.SetValue(chromedp.CSS("#expense-category"), "2"),
		chromedp.SetValue(chromedp.CSS(addExpense+" [name=timestamp]"), currentMonth()+"-02T12:00"),
		chromedp.SetValue(chromedp.CSS(addExpense+" [name=amount]"), "12.50"),
	)
}
