// Package internal is the expense tracker: its web pages, database and charts.
package internal

import (
	"database/sql"
	"fmt"
	"log"
	"net/http"
)

// There is no login, so the app must not be reachable from other devices.
const listenAddress = "127.0.0.1:8080"

// App shares one SQLite connection pool across the handlers of a single server.
type App struct {
	db *sql.DB
}

// Run opens the database at dbPath, or at the default location if dbPath is empty, and
// serves the app until the server fails. The error is never nil.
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

	log.Println("Server running on http://" + listenAddress)
	return http.ListenAndServe(listenAddress, app.newHandler())
}
