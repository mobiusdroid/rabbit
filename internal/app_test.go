package internal

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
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

// TestGracefulShutdown holds an expense submission until shutdown starts and checks it commits.
func TestGracefulShutdown(t *testing.T) {
	app := newTestApp(t)
	handler := app.newHandler()
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	draining := make(chan struct{})
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		stop()
		select {
		case <-draining:
			handler.ServeHTTP(w, r)
		case <-r.Context().Done():
			t.Error("request canceled before the expense could be saved")
		}
	})}
	server.RegisterOnShutdown(func() { close(draining) })
	addr, done := startTestServer(t, ctx, server, 5*time.Second)
	client := &http.Client{
		Timeout:       5 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	response, err := client.PostForm("http://"+addr+"/add-expense-item", url.Values{
		"name": {"Dinner"}, "timestamp": {currentMonth() + "-01T18:30"}, "amount": {"12.50"}, "category_id": {"2"},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusSeeOther {
		t.Fatalf("save returned %d", response.StatusCode)
	}
	if err := waitForServer(t, done); err != nil {
		t.Fatal(err)
	}
	if app.countRows(t, "expense_items WHERE amount_cents=1250") != 1 {
		t.Fatal("expense not committed during shutdown")
	}
	if conn, err := net.DialTimeout("tcp", addr, time.Second); err == nil {
		_ = conn.Close()
		t.Fatal("server still accepting connections")
	}
}

// TestShutdownDeadline checks a stuck request loses its connection when the grace period expires.
func TestShutdownDeadline(t *testing.T) {
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	canceled := make(chan struct{})
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		stop()
		<-r.Context().Done()
		close(canceled)
	})}
	addr, done := startTestServer(t, ctx, server, 20*time.Millisecond)
	client := &http.Client{Timeout: 5 * time.Second}
	if response, err := client.Get("http://" + addr); err == nil {
		_ = response.Body.Close()
		t.Fatal("unexpected response from stuck handler")
	} else if errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("client timed out before the server closed the connection")
	}
	if err := waitForServer(t, done); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected shutdown deadline, got %v", err)
	}
	select {
	case <-canceled:
	case <-time.After(5 * time.Second):
		t.Fatal("handler did not see cancellation")
	}
}

// TestServeFailure checks unexpected listener failures reach the caller without waiting for a signal.
func TestServeFailure(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	err = serve(ctx, &http.Server{}, listener, time.Second)
	if !errors.Is(err, net.ErrClosed) || ctx.Err() != nil {
		t.Fatalf("unexpected server result: %v, context: %v", err, ctx.Err())
	}
}

// startTestServer runs server on a temporary loopback port until ctx ends, with
// grace for pending requests. It returns the address and result channel for t.
func startTestServer(t *testing.T, ctx context.Context, server *http.Server, grace time.Duration) (string, <-chan error) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := server.Close(); err != nil {
			t.Error(err)
		}
	})
	done := make(chan error, 1)
	go func() { done <- serve(ctx, server, listener, grace) }()
	return listener.Addr().String(), done
}

// waitForServer returns the result from done or fails t if shutdown stalls.
func waitForServer(t *testing.T, done <-chan error) error {
	t.Helper()
	select {
	case err := <-done:
		return err
	case <-time.After(5 * time.Second):
		t.Fatal("server did not exit")
		return nil
	}
}
