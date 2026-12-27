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
const listenAddress = "127.0.0.1:8080"

const shutdownTimeout = 10 * time.Second

// App shares one SQLite connection pool across the handlers of a single server.
type App struct {
	db *sql.DB
}

// Run opens the database at dbPath, or at the default location if dbPath is empty, and
// serves until an interrupt or SIGTERM. It returns nil after a clean shutdown
// or the error that prevented startup, serving or shutdown.
func Run(dbPath string) error {
	dbPath, err := locateDB(dbPath)
	if err != nil {
		return err
	}
	conn, err := openDB(dbPath)
	if err != nil {
		return fmt.Errorf("open database %s: %w", dbPath, err)
	}
	defer conn.Close()
	app := &App{db: conn}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	listener, err := net.Listen("tcp", listenAddress)
	if err != nil {
		return err
	}
	log.Println("Server running on http://" + listenAddress)
	return serve(ctx, &http.Server{Handler: app.newHandler()}, listener, shutdownTimeout)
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
