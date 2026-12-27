//go:build browser

package internal

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
)

// TestBrowserCategoryRename checks validation focus and synchronization of the draft and chart.
func TestBrowserCategoryRename(t *testing.T) {
	b := newBrowser(t)
	b.do(chromedp.Navigate(b.url))
	b.addLunch()
	b.do(chromedp.SetValue(chromedp.CSS("#expense-category"), "2"),
		chromedp.Click(chromedp.CSS("#category-2 header a")))
	const name = "#edit-category-form [name=name]"
	b.wait(`document.activeElement.matches('#edit-category-form [name=name]')`)
	b.do(chromedp.SetValue(chromedp.CSS(name), "Uncategorized"),
		chromedp.Click(chromedp.CSS("#edit-category-form button")))
	b.wait(`document.activeElement.getAttribute('aria-describedby') === 'edit-category-name-error' &&
		!!document.querySelector('#edit-category-name-error')?.textContent`)
	b.do(chromedp.SetValue(chromedp.CSS(name), "Travel"),
		chromedp.Click(chromedp.CSS("#edit-category-form button")))
	b.wait(`document.querySelector('#category-2 header strong')?.textContent === 'Travel' &&
		document.querySelector('#expense-category').value === '2' &&
		document.querySelector('#expense-category option:checked').textContent.trim() === 'Travel' &&
		document.querySelector('#category-history .legend').textContent.includes('Travel')`)
}

// confirmDelete clicks selector and answers the native prompt containing want according to accept.
func (b browserTest) confirmDelete(selector, want string, accept bool) {
	b.t.Helper()
	ctx, cancel := context.WithCancel(b.ctx)
	defer cancel()
	dialogs := chromedp.Events(ctx, page.JavascriptDialogOpening)
	result := make(chan error, 1)
	// Chrome blocks the click until another goroutine answers the dialog.
	go func() {
		for event, err := range dialogs {
			if err == nil {
				_, err = chromedp.Call(ctx, page.HandleJavaScriptDialog, page.HandleJavaScriptDialogParams{Accept: accept})
				if err == nil && !strings.Contains(event.Message, want) {
					err = fmt.Errorf("dialog %q missing %q", event.Message, want)
				}
			}
			result <- err
			return
		}
	}()
	if accept {
		b.submit(selector)
	} else {
		b.do(chromedp.Click(chromedp.CSS(selector)))
	}
	select {
	case err := <-result:
		if err != nil {
			b.t.Fatal(err)
		}
	case <-ctx.Done():
		b.t.Fatal("missing confirmation", ctx.Err())
	}
}

// TestBrowserDeletion checks both dialog choices and reassignment of existing expenses.
func TestBrowserDeletion(t *testing.T) {
	b := newBrowser(t)
	b.do(chromedp.Navigate(b.url))
	b.addLunch()
	const category = "#category-2 header button"
	const expense = "#expense-1 button"
	b.confirmDelete(category, "Move 1 expense", false)
	b.wait(`!!document.querySelector('#category-2 #expense-1')`)
	b.confirmDelete(category, "Move 1 expense", true)
	b.wait(`!document.querySelector('#category-2') && !!document.querySelector('#category-1 #expense-1')`)
	b.confirmDelete(expense, "Lunch", false)
	b.wait(`!!document.querySelector('#expense-1')`)
	b.confirmDelete(expense, "Lunch", true)
	b.wait(`!document.querySelector('#expense-1') && document.querySelector('#month-total strong').textContent === '$0.00'`)
}
