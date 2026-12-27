package internal

import (
	"bytes"
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestServerIsLocalOnly checks the default port and the binding of a custom port.
func TestServerIsLocalOnly(t *testing.T) {
	if DefaultPort != 8080 {
		t.Fatalf("default port changed to %d", DefaultPort)
	}
	port := availablePort(t)
	app, listener, err := start(filepath.Join(t.TempDir(), "test.db"), port)
	if err != nil {
		t.Fatal(err)
	}
	defer app.db.Close()
	defer func() { _ = listener.Close() }()
	addr := listener.Addr().(*net.TCPAddr)
	if !addr.IP.IsLoopback() || addr.Port != port {
		t.Errorf("listening on %s, want loopback port %d", addr, port)
	}
}

// availablePort returns a free loopback port for startup tests, failing t on errors.
func availablePort(t *testing.T) int {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	return port
}

// TestBusyPortLeavesDatabaseUntouched checks a second launch cannot migrate a
// legacy database or replace its previous backup when the port is occupied.
func TestBusyPortLeavesDatabaseUntouched(t *testing.T) {
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = busy.Close() }()
	path := legacyDatabase(t)
	backup := path + ".pre-migration.bak"
	if err := os.WriteFile(backup, []byte("previous backup"), 0600); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = start(path, busy.Addr().(*net.TCPAddr).Port)
	if err == nil || !strings.Contains(err.Error(), "-port") {
		t.Fatalf("expected port conflict with recovery hint, got %v", err)
	}
	if after, err := os.ReadFile(path); err != nil || !bytes.Equal(before, after) {
		t.Errorf("database changed after bind failure: %v", err)
	}
	if data, err := os.ReadFile(backup); err != nil || string(data) != "previous backup" {
		t.Errorf("backup changed after bind failure: %v", err)
	}
}

// TestInvalidPort checks unsupported ports fail before creating a database.
func TestInvalidPort(t *testing.T) {
	path := filepath.Join(t.TempDir(), "unused.db")
	for _, port := range []int{-1, 0, 65536} {
		if _, _, err := start(path, port); err == nil || !strings.Contains(err.Error(), "invalid port") {
			t.Errorf("port %d: %v", port, err)
		}
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("unexpected database after invalid port: %v", err)
	}
}

// TestDatabaseFailureReleasesPort checks a failed open leaves the port available for a retry.
func TestDatabaseFailureReleasesPort(t *testing.T) {
	port := availablePort(t)
	dir := t.TempDir()
	if _, _, err := start(dir, port); err == nil || !strings.Contains(err.Error(), "open database") {
		t.Fatalf("expected database error, got %v", err)
	}
	app, listener, err := start(filepath.Join(dir, "retry.db"), port)
	if err != nil {
		t.Fatal(err)
	}
	app.db.Close()
	if err := listener.Close(); err != nil {
		t.Fatal(err)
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
