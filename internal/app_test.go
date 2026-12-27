package internal

import (
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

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
