package internal

import (
	"path"
	"regexp"
	"strings"
	"testing"
)

// TestPageHasNothingInline checks every embedded template, including branches
// that only render while editing or displaying validation errors.
func TestPageHasNothingInline(t *testing.T) {
	inline := regexp.MustCompile(`(?i)<style|\sstyle=|\son[a-z]+=|javascript:|https?://|<script[^>]*>[^<]`)
	for name := range assetFacts(t, assets) {
		if !strings.HasPrefix(name, "templates/") || path.Ext(name) != ".html" {
			continue
		}
		if homeTemplate.Lookup(path.Base(name)) == nil {
			t.Errorf("%s is embedded but missing from the parsed templates", name)
		}
		page, err := assets.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if found := inline.FindAllString(string(page), -1); found != nil {
			t.Errorf("%s contains inline code %q", name, found)
		}
	}
}

// TestHomeSections checks that the forms and in-place update targets appear
// exactly once, even when the page has no expenses or chart data.
func TestHomeSections(t *testing.T) {
	app := newTestApp(t)
	page := app.getHome()
	for _, marker := range []string{
		`id="month-form"`, `action="/add-category"`, `action="/set-budget"`,
		`action="/add-expense-item"`, `id="expense-category"`, `id="expenses"`,
		`id="month-total"`, `id="history"`, `id="category-history"`,
		`<script type="module" src="/static/app.js"></script>`,
	} {
		if count := strings.Count(page, marker); count != 1 {
			t.Errorf("found %s %d times, want once", marker, count)
		}
	}
}
