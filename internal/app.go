// Package internal is the expense tracker: its web pages, database and charts.
package internal

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
)

// There is no login, so the app must not be reachable from other devices.
const listenHost = "127.0.0.1"

// DefaultPort is the local HTTP port used when -port is omitted.
const DefaultPort = 8080

const shutdownTimeout = 10 * time.Second

// App shares one SQLite connection pool across the handlers of a single server.
type App struct {
	db *sql.DB
}

// Run serves rabbit on the local port using dbPath or the default database if
// empty. It returns nil after a clean interrupt or SIGTERM, or a startup,
// serving or shutdown error.
func Run(dbPath string, port int) error {
	app, listener, err := start(dbPath, port)
	if err != nil {
		return err
	}
	defer app.db.Close()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	log.Printf("Server running on http://%s", listener.Addr())
	return serve(ctx, &http.Server{Handler: app.newHandler()}, listener, shutdownTimeout)
}

// start reserves port on loopback before opening dbPath (empty selects the
// default). It returns the app and listener for the caller to close, or an error.
func start(dbPath string, port int) (*App, net.Listener, error) {
	if port < 1 || port > 65535 {
		return nil, nil, fmt.Errorf("invalid port %d: choose a port from 1 to 65535", port)
	}
	// Keep this listener through startup so another process cannot claim the
	// port between a successful check and a database migration.
	listener, err := net.Listen("tcp", fmt.Sprintf("%s:%d", listenHost, port))
	if err != nil {
		return nil, nil, fmt.Errorf("%w (use -port to choose another port)", err)
	}
	dbPath, err = locateDB(dbPath)
	if err != nil {
		_ = listener.Close()
		return nil, nil, err
	}
	conn, err := openDB(dbPath)
	if err != nil {
		_ = listener.Close()
		return nil, nil, fmt.Errorf("open database %s: %w", dbPath, err)
	}
	return &App{db: conn}, listener, nil
}

// serve runs server on listener until ctx is canceled or serving fails. It waits
// up to grace for active requests and returns any serving or shutdown error.
func serve(ctx context.Context, server *http.Server, listener net.Listener, grace time.Duration) error {
	var serveErr error
	stopped := make(chan struct{})
	go func() {
		serveErr = server.Serve(listener)
		close(stopped)
	}()

	select {
	case <-stopped:
	case <-ctx.Done():
		log.Println("Stopping server, waiting for active requests")
	}

	// The signal context is already canceled. Give in-flight saves their own deadline.
	drain, cancel := context.WithTimeout(context.Background(), grace)
	defer cancel()
	shutdownErr := server.Shutdown(drain)
	if shutdownErr != nil {
		shutdownErr = errors.Join(fmt.Errorf("shut down server: %w", shutdownErr), server.Close())
	}
	<-stopped
	if errors.Is(serveErr, http.ErrServerClosed) {
		serveErr = nil
	}
	return errors.Join(serveErr, shutdownErr)
}
