//go:build browser

package internal

import (
	"testing"

	"github.com/chromedp/chromedp"
)

// TestBrowserBudget checks validation, decimal accuracy and the change from surplus to deficit.
func TestBrowserBudget(t *testing.T) {
	b := newBrowser(t)
	b.do(chromedp.Navigate(b.url))
	b.addLunch()
	const budget = `form[action="/set-budget"]`
	amount := chromedp.CSS(budget + " [name=amount]")
	b.do(chromedp.SetValue(amount, "-1"), chromedp.Click(chromedp.CSS(budget+" button")))
	b.wait(`document.activeElement.matches('form[action="/set-budget"] :invalid')`)
	b.do(chromedp.SetValue(amount, "12.51"))
	b.submit(budget + " button")
	b.wait(`document.querySelector('#month-total').textContent.includes('$0.01 remaining') &&
		!!document.querySelector('#history path.surplus')`)
	b.do(chromedp.SetValue(amount, "12.49"))
	b.submit(budget + " button")
	b.wait(`document.querySelector('#month-total').textContent.includes('$0.01 over budget') &&
		!!document.querySelector('#history path.over') && !document.querySelector('#history path.surplus')`)
}
