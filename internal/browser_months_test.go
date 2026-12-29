//go:build browser

package internal

import (
	"context"
	"testing"
	"time"

	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"
)

// TestBrowserMonthHistory verifies that history navigation keeps the selector and expenses in sync.
func TestBrowserMonthHistory(t *testing.T) {
	b := newBrowser(t)
	b.do(chromedp.Navigate(b.url))
	b.addLunch()
	b.do(chromedp.Focus(chromedp.CSS("#month-form select")))
	if _, err := chromedp.RunResponse(b.ctx, chromedp.KeyEvent(kb.ArrowDown)); err != nil {
		t.Fatal(err)
	}
	const previous = `document.querySelector('#month-form select')?.selectedIndex === 1 &&
		document.querySelector('#month-form select').value === new URL(location.href).searchParams.get('month') &&
		!document.querySelector('#expense-1')`
	b.wait(previous)
	b.moveHistory(-1)
	b.wait(`document.querySelector('#month-form select')?.selectedIndex === 0 && !!document.querySelector('#expense-1')`)
	b.moveHistory(1)
	// Chrome can stall an in-page poll after restoring a cached page.
	// Re-evaluate from Go so the timeout stays independent of the page.
	ctx, cancel := context.WithTimeout(b.ctx, 5*time.Second)
	defer cancel()
	for {
		restored, err := chromedp.Run(ctx, chromedp.Evaluate[bool](previous))
		if err == nil && restored {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatalf("forward navigation did not restore the previous month: %s (last evaluation error: %v)", previous, err)
		case <-time.After(25 * time.Millisecond):
		}
	}
}

// TestBrowserNoJavaScript verifies the month selector's manual submit fallback.
func TestBrowserNoJavaScript(t *testing.T) {
	b := newBrowser(t)
	b.do(chromedp.Navigate("about:blank"))
	if _, err := chromedp.Call(b.ctx, emulation.SetScriptExecutionDisabled, emulation.SetScriptExecutionDisabledParams{Value: true}); err != nil {
		t.Fatal(err)
	}
	b.do(chromedp.Navigate(b.url), chromedp.Focus(chromedp.CSS("#month-form select")), chromedp.KeyEvent(kb.ArrowDown))
	res, err := chromedp.RunResponse(b.ctx, chromedp.Click(chromedp.CSS("#month-form button")))
	if err != nil {
		t.Fatal(err)
	}
	if res == nil || res.Status != 200 || res.URL != b.url+"/?month="+monthSlots(time.Now())[historyMonths-2].Start.Format("2006-01") {
		t.Fatalf("unexpected month response %+v", res)
	}
}

// moveHistory travels offset entries relative to the current page.
func (b browserTest) moveHistory(offset int) {
	b.t.Helper()
	history, err := chromedp.Run(b.ctx, chromedp.NavigationEntries())
	if err != nil {
		b.t.Fatal(err)
	}
	index := int(history.CurrentIndex) + offset
	if index < 0 || index >= len(history.Entries) {
		b.t.Fatalf("missing history entry %d", index)
	}
	// Restores from Chrome's back/forward cache can skip the load event waited for by NavigateBack.
	events := chromedp.Events(b.ctx, page.FrameNavigated)
	if _, err := chromedp.Call(b.ctx, page.NavigateToHistoryEntry, page.NavigateToHistoryEntryParams{EntryID: history.Entries[index].ID}); err != nil {
		b.t.Fatal(err)
	}
	for _, err := range events {
		if err != nil {
			b.t.Fatal(err)
		}
		return
	}
	b.t.Fatal("history navigation did not complete")
}
