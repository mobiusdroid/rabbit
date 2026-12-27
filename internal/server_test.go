package internal

import (
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// TestStylesheetIsServed checks the page links to a stylesheet that can be loaded.
func TestStylesheetIsServed(t *testing.T) {
	app := newTestApp(t)
	if !strings.Contains(app.getHome(), `<link rel="stylesheet" href="/static/style.css">`) {
		t.Error("page does not link to the stylesheet")
	}
	for path, wantStatus := range map[string]int{"/static/style.css": http.StatusOK, "/static/missing.css": http.StatusNotFound} {
		w := httptest.NewRecorder()
		staticHandler(w, httptest.NewRequest(http.MethodGet, path, nil))
		if w.Code != wantStatus {
			t.Errorf("%s: got status %d, want %d", path, w.Code, wantStatus)
		}
		if got := w.Header().Get("Content-Type"); wantStatus == http.StatusOK && !strings.HasPrefix(got, "text/css") {
			t.Errorf("%s: got type %s, want text/css", path, got)
		}
	}
}

// TestServerIsLocalOnly checks the server cannot be reached from other devices.
func TestServerIsLocalOnly(t *testing.T) {
	host, _, err := net.SplitHostPort(listenAddress)
	if err != nil {
		t.Fatal(err)
	}
	if !net.ParseIP(host).IsLoopback() {
		t.Errorf("listening on %q, want a loopback address", host)
	}
}

// TestUnknownHostsAreRefused checks pages are only served under this computer's names.
func TestUnknownHostsAreRefused(t *testing.T) {
	app := newTestApp(t)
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
			w := httptest.NewRecorder()
			app.newHandler().ServeHTTP(w, r)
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
			submit := func(path string, values url.Values) int {
				r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(values.Encode()))
				r.Host = "localhost:8080"
				r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
				r.Header.Set("Origin", tc.origin)
				if tc.fetchSite != "" {
					r.Header.Set("Sec-Fetch-Site", tc.fetchSite)
				}
				w := httptest.NewRecorder()
				app.newHandler().ServeHTTP(w, r)
				return w.Code
			}

			wantStatus, wantRows := http.StatusForbidden, 2
			if tc.allowed {
				wantStatus, wantRows = http.StatusSeeOther, 3
			}
			if got := submit("/add-category", url.Values{"name": {"Travel"}}); got != wantStatus {
				t.Errorf("got status %d, want %d", got, wantStatus)
			}
			if n := app.countRows(t, "categories"); n != wantRows {
				t.Errorf("got %d categories, want %d", n, wantRows)
			}
			if tc.allowed {
				return
			}
			for _, path := range []string{
				"/edit-category", "/delete-category", "/add-expense-item",
				"/edit-expense-item", "/delete-expense-item", "/set-budget",
			} {
				if got := submit(path, url.Values{"id": {"2"}}); got != http.StatusForbidden {
					t.Errorf("%s: got status %d, want %d", path, got, http.StatusForbidden)
				}
			}
		})
	}
}

// TestUploadsAreRefused checks that no route accepts a body other than a plain form.
func TestUploadsAreRefused(t *testing.T) {
	app := newTestApp(t)
	const upload = "--x\r\nContent-Disposition: form-data; name=\"name\"; filename=\"a.txt\"\r\n\r\nhello\r\n--x--\r\n"
	for _, contentType := range []string{"multipart/form-data; boundary=x", "application/octet-stream", "invalid/", ""} {
		for _, path := range []string{
			"/", "/unknown", "/static/style.css", "/add-category", "/edit-category", "/delete-category",
			"/add-expense-item", "/edit-expense-item", "/delete-expense-item", "/set-budget",
		} {
			for _, method := range []string{http.MethodGet, http.MethodPost} {
				for _, length := range []int64{int64(len(upload)), -1} {
					body := strings.NewReader(upload)
					r := httptest.NewRequest(method, path, body)
					r.Host = "localhost:8080"
					r.ContentLength = length
					r.Header.Set("Content-Type", contentType)
					w := httptest.NewRecorder()
					app.newHandler().ServeHTTP(w, r)
					if w.Code != http.StatusUnsupportedMediaType || body.Len() != len(upload) {
						t.Errorf("%s %s, type %q, length %d: got status %d with %d bytes read, want %d with none",
							method, path, contentType, length, w.Code, len(upload)-body.Len(), http.StatusUnsupportedMediaType)
					}
				}
			}
		}
	}
}

// TestSecurityHeadersAreSent checks every kind of response has them, even refusals.
func TestSecurityHeadersAreSent(t *testing.T) {
	app := newTestApp(t)
	for url, wantStatus := range map[string]int{
		"http://localhost:8080/":                  http.StatusOK,
		"http://localhost:8080/static/app.js":     http.StatusOK,
		"http://localhost:8080/static/missing.js": http.StatusNotFound,
		"http://evil.example/":                    http.StatusForbidden,
	} {
		w := httptest.NewRecorder()
		app.newHandler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, url, nil))
		if w.Code != wantStatus {
			t.Errorf("%s: got status %d, want %d", url, w.Code, wantStatus)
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

// TestAppIsolation checks that two live routers read and write only their own databases.
func TestAppIsolation(t *testing.T) {
	for _, tc := range []struct{ own, other string }{
		{"Rail tickets", "Hotel stay"},
		{"Hotel stay", "Rail tickets"},
	} {
		app := newTestApp(t)
		handler := app.newHandler()
		t.Run(tc.own, func(t *testing.T) {
			t.Parallel()
			values := url.Values{"name": {tc.own}, "amount": {"12"}, "category_id": {"2"}, "timestamp": {currentMonth() + "-01T12:00"}}
			r := httptest.NewRequest(http.MethodPost, "http://localhost/add-expense-item", strings.NewReader(values.Encode()))
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, r)
			if w.Code != http.StatusSeeOther {
				t.Fatalf("add expense: got status %d, %s", w.Code, w.Body.String())
			}

			var saved string
			if err := app.db.QueryRow("SELECT name FROM expense_items WHERE id = 1").Scan(&saved); err != nil || saved != tc.own {
				t.Fatalf("got expense %q, %v, want %q in this database", saved, err, tc.own)
			}

			w = httptest.NewRecorder()
			handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "http://localhost/", nil))
			body := w.Body.String()
			if w.Code != http.StatusOK || !strings.Contains(body, tc.own) || strings.Contains(body, tc.other) {
				t.Errorf("expected only %q on the home page, got status %d", tc.own, w.Code)
			}
		})
	}
}

// TestServerErrors checks that failed database operations log their cause and return a safe response.
func TestServerErrors(t *testing.T) {
	app := newTestApp(t)
	handler := app.newHandler()
	if err := app.db.Close(); err != nil {
		t.Fatal(err)
	}
	logged := captureLogs(t)
	for _, tc := range []struct{ path, operation string }{
		{"/", "load categories and expenses"},
		{"/add-category", "add category"},
		{"/edit-category", "load category"},
		{"/delete-category", "delete category"},
		{"/add-expense-item", "validate new expense"},
		{"/edit-expense-item", "load expense"},
		{"/delete-expense-item", "delete expense"},
		{"/set-budget", "save budget"},
	} {
		t.Run(tc.operation, func(t *testing.T) {
			logged.Reset()
			values := url.Values{
				"id": {"2"}, "name": {"private-form-value"}, "category_id": {"2"},
				"month": {currentMonth()}, "timestamp": {currentMonth() + "-01T12:00"}, "amount": {"10"},
			}
			target := "http://localhost" + tc.path + "?note=private-query-value"
			r := httptest.NewRequest(http.MethodPost, target, strings.NewReader(values.Encode()))
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			if tc.path == "/" {
				r = httptest.NewRequest(http.MethodGet, target, nil)
			}
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, r)
			if w.Code != http.StatusInternalServerError || w.Body.String() != "Something went wrong. Please try again.\n" {
				t.Errorf("unexpected response: %d %q", w.Code, w.Body.String())
			}
			if !strings.Contains(logged.String(), tc.operation+": sql: database is closed") || strings.Contains(logged.String(), "private-") {
				t.Errorf("unexpected server log: %q", logged.String())
			}
		})
	}
}

// TestClientErrorsStayPublic checks expected input errors bypass internal error reporting.
func TestClientErrorsStayPublic(t *testing.T) {
	app := newTestApp(t)
	logged := captureLogs(t)
	for _, tc := range []struct {
		handler http.HandlerFunc
		values  url.Values
		status  int
		message string
	}{
		{app.setBudgetHandler, url.Values{"amount": {"10"}}, http.StatusBadRequest, "Choose one of the last 12 months"},
		{app.editExpenseItemHandler, url.Values{"id": {"999"}}, http.StatusNotFound, "Expense item not found"},
		{app.addCategoryHandler, url.Values{"name": {"Food"}}, http.StatusUnprocessableEntity, "A category with this name already exists."},
	} {
		w := post(tc.handler, tc.values)
		if w.Code != tc.status || !strings.Contains(w.Body.String(), tc.message) {
			t.Errorf("got status %d, want %d with %q", w.Code, tc.status, tc.message)
		}
	}
	if logged.Len() != 0 {
		t.Errorf("unexpected server log: %q", logged.String())
	}
}
