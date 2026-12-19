package internal

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// TestPageHasNothingInline checks the template for code the security policy would
// silently block.
func TestPageHasNothingInline(t *testing.T) {
	page, err := os.ReadFile("templates/index.html")
	if err != nil {
		t.Fatal(err)
	}
	inline := regexp.MustCompile(`(?i)<style|\sstyle=|\son[a-z]+=|javascript:|https?://|<script[^>]*>[^<]`)
	if found := inline.FindAllString(string(page), -1); found != nil {
		t.Errorf("found %q, which the security policy blocks", found)
	}
	if !strings.Contains(string(page), `<script type="module" src="/static/app.js"></script>`) {
		t.Error("page does not load its script")
	}
}
