package internal

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

var formPaths = []string{
	"/add-category", "/edit-category", "/delete-category",
	"/add-expense-item", "/edit-expense-item", "/delete-expense-item", "/set-budget",
}

// TestUnknownHostsAreRefused checks pages are only served under this computer's names.
func TestUnknownHostsAreRefused(t *testing.T) {
	handler := newTestApp(t).newHandler()
	for host, wantStatus := range map[string]int{
		"localhost:8080":              http.StatusOK,
		"127.0.0.1:8080":              http.StatusOK,
		"LOCALHOST":                   http.StatusOK,
		"evil.example":                http.StatusForbidden,
		"evil.example:8080":           http.StatusForbidden,
		"localhost.evil.example:8080": http.StatusForbidden,
		"192.168.1.3:8080":            http.StatusForbidden,
		"":                            http.StatusForbidden,
	} {
		for _, path := range []string{"/", "/static/style.css"} {
			r := httptest.NewRequest(http.MethodGet, path, nil)
			r.Host = host
			w := serveRequest(handler, r)
			if w.Code != wantStatus {
				t.Errorf("host %q, %s: got status %d, want %d", host, path, w.Code, wantStatus)
			}
		}
	}
}

// TestOtherSitesCannotSubmitForms checks that only the app's own pages can change data.
func TestOtherSitesCannotSubmitForms(t *testing.T) {
	for name, tc := range map[string]struct {
		origin, fetchSite string
		allowed           bool
	}{
		"own page":                {"http://localhost:8080", "same-origin", true},
		"own page, old browser":   {"http://localhost:8080", "", true},
		"other site":              {"https://evil.example", "cross-site", false},
		"other site, old browser": {"https://evil.example", "", false},
		"hidden origin":           {"null", "", false},
		"other local app":         {"http://localhost:3000", "same-site", false},
	} {
		t.Run(name, func(t *testing.T) {
			app := newTestApp(t)
			handler := app.newHandler()
			paths, wantStatus, wantRows := formPaths, http.StatusForbidden, 2
			if tc.allowed {
				paths, wantStatus, wantRows = []string{"/add-category"}, http.StatusSeeOther, 3
			}
			for _, path := range paths {
				r := formRequest("http://localhost:8080"+path, url.Values{"id": {"2"}, "name": {"Travel"}})
				r.Header.Set("Origin", tc.origin)
				if tc.fetchSite != "" {
					r.Header.Set("Sec-Fetch-Site", tc.fetchSite)
				}
				if got := serveRequest(handler, r).Code; got != wantStatus {
					t.Errorf("%s: got status %d, want %d", path, got, wantStatus)
				}
			}
			if n := app.countRows(t, "categories"); n != wantRows {
				t.Errorf("got %d categories, want %d", n, wantRows)
			}
		})
	}
}

// TestUploadsAreRefused checks that no route accepts a body other than a plain form.
func TestUploadsAreRefused(t *testing.T) {
	handler := newTestApp(t).newHandler()
	const upload = "--x\r\nContent-Disposition: form-data; name=\"name\"; filename=\"a.txt\"\r\n\r\nhello\r\n--x--\r\n"
	paths := append([]string{"/", "/unknown", "/static/style.css"}, formPaths...)
	for _, contentType := range []string{"multipart/form-data; boundary=x", "application/octet-stream", "invalid/", ""} {
		for _, path := range paths {
			for _, method := range []string{http.MethodGet, http.MethodPost} {
				for _, length := range []int64{int64(len(upload)), -1} {
					body := strings.NewReader(upload)
					r := httptest.NewRequest(method, path, body)
					r.Host = "localhost:8080"
					r.ContentLength = length
					r.Header.Set("Content-Type", contentType)
					w := serveRequest(handler, r)
					if w.Code != http.StatusUnsupportedMediaType || body.Len() != len(upload) {
						t.Errorf("%s %s, type %q, length %d: got status %d with %d bytes read, want %d with none",
							method, path, contentType, length, w.Code, len(upload)-body.Len(), http.StatusUnsupportedMediaType)
					}
				}
			}
		}
	}
}

// TestResponseHeaders checks security and connection settings even on refusals.
func TestResponseHeaders(t *testing.T) {
	handler := newTestApp(t).newHandler()
	for url, wantStatus := range map[string]int{
		"http://localhost:8080/":                  http.StatusOK,
		"http://localhost:8080/static/app.js":     http.StatusOK,
		"http://localhost:8080/static/missing.js": http.StatusNotFound,
		"http://evil.example/":                    http.StatusForbidden,
	} {
		w := serveRequest(handler, httptest.NewRequest(http.MethodGet, url, nil))
		if w.Code != wantStatus {
			t.Errorf("%s: got status %d, want %d", url, w.Code, wantStatus)
		}
		if got := w.Header().Get("Connection"); got != "close" {
			t.Errorf("%s: got Connection %q, want close", url, got)
		}
		policy := w.Header().Get("Content-Security-Policy")
		for _, want := range []string{"default-src 'none'", "script-src 'self';", "style-src 'self';", "frame-ancestors 'none'"} {
			if !strings.Contains(policy, want) {
				t.Errorf("%s: policy %q lacks %q", url, policy, want)
			}
		}
		if got := w.Header().Get("X-Content-Type-Options"); got != "nosniff" {
			t.Errorf("%s: got X-Content-Type-Options %q, want nosniff", url, got)
		}
	}
}
