//go:build browser

package internal

import (
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"
)

// TestBrowserChartTooltips checks pointer and keyboard access to the latest month.
func TestBrowserChartTooltips(t *testing.T) {
	b := newBrowser(t)
	b.do(chromedp.Navigate(b.url))
	b.addLunch()
	b.do(chromedp.Click(chromedp.CSS("#history .month:last-child")))
	b.wait(`Array.from(document.querySelectorAll('#history .tip')).some(tip =>
		getComputedStyle(tip).opacity === '1' && tip.textContent.includes('$12.50'))`)
	b.do(chromedp.Focus(chromedp.CSS("#category-history .month:nth-child(11)")),
		chromedp.KeyEvent(kb.Tab))
	b.wait(`document.activeElement.matches('#category-history .month:last-child') &&
		getComputedStyle(document.activeElement.querySelector('.tip')).opacity === '1' &&
		document.activeElement.innerText.includes('Food') && document.activeElement.innerText.includes('$12.50')`)
}

// TestBrowserMobileLayout checks that editing and chart interactions fit a narrow touch screen.
func TestBrowserMobileLayout(t *testing.T) {
	b := newBrowser(t)
	b.do(chromedp.EmulateViewport(375, 812, chromedp.EmulateMobile, chromedp.EmulateTouch),
		chromedp.Navigate(b.url))
	b.addLunch()
	const fits = `innerWidth === 375 && document.documentElement.scrollWidth <= innerWidth`
	b.wait(fits)
	b.do(chromedp.Tap(chromedp.CSS("#expense-1 a")))
	b.wait(`!!document.querySelector('#edit-form')`)
	b.wait(fits)
	b.do(chromedp.Tap(chromedp.CSS("#category-history .month:last-child")))
	b.wait(`Array.from(document.querySelectorAll('#category-history .tip')).some(tip =>
		getComputedStyle(tip).opacity === '1' && tip.getBoundingClientRect().left >= 0 &&
		tip.getBoundingClientRect().right <= innerWidth && tip.textContent.includes('Food'))`)
}
