// Package internal is the expense tracker: its web pages, database and charts.
package internal

import (
	"database/sql"
	"fmt"
	"io/fs"
	"log"
	"mime"
	"net"
	"net/http"
	"strings"
)

// There is no login, so the app must not be reachable from other devices.
const listenAddress = "127.0.0.1:8080"

// Inline scripts and styles stay blocked, so text that slipped past the template's
// escaping still could not run. The data: images are icons in Pico's stylesheet.
const contentSecurityPolicy = "default-src 'none'; script-src 'self'; style-src 'self'; " +
	"img-src 'self' data:; connect-src 'self'; form-action 'self'; " +
	"base-uri 'none'; frame-ancestors 'none'"

// fs.Sub only fails on an invalid path, and this one is fixed.
var staticFiles, _ = fs.Sub(assets, "static")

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

// newHandler returns the handler for the whole app: every route, behind the checks
// that keep other websites from reading or changing the data and that refuse uploads,
// with security headers on every response.
func (app *App) newHandler() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("/", app.homeHandler)
	mux.HandleFunc("/static/", staticHandler)
	mux.HandleFunc("/add-category", app.addCategoryHandler)
	mux.HandleFunc("/edit-category", app.editCategoryHandler)
	mux.HandleFunc("/delete-category", app.deleteCategoryHandler)
	mux.HandleFunc("/add-expense-item", app.addExpenseItemHandler)
	mux.HandleFunc("/edit-expense-item", app.editExpenseItemHandler)
	mux.HandleFunc("/delete-expense-item", app.deleteExpenseItemHandler)
	mux.HandleFunc("/set-budget", app.setBudgetHandler)

	return addSecurityHeaders(allowLocalhostOnly(http.NewCrossOriginProtection().Handler(refuseUploads(mux))))
}

// serverError logs the failed operation and its cause err, then writes a generic
// 500 response to w. Callers supply a fixed operation name to keep request data out of logs.
func serverError(w http.ResponseWriter, operation string, err error) {
	log.Printf("%s: %v", operation, err)
	http.Error(w, "Something went wrong. Please try again.", http.StatusInternalServerError)
}

// addSecurityHeaders returns a handler that tells browsers to limit what the responses
// of next can do, and then passes every request to next.
func addSecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", contentSecurityPolicy)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		next.ServeHTTP(w, r)
	})
}

// allowLocalhostOnly returns a handler that passes requests addressed to localhost or
// 127.0.0.1, on any port, to next and answers all others with status 403.
func allowLocalhostOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := r.Host
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}

		// A website can point its own domain at 127.0.0.1 (DNS rebinding), and browsers
		// would then let it read this app's pages. The Host header still names that domain.
		switch strings.ToLower(host) {
		case "localhost", "127.0.0.1":
			next.ServeHTTP(w, r)
		default:
			http.Error(w, "Forbidden: invalid host", http.StatusForbidden)
		}
	})
}

// refuseUploads returns a handler that passes requests with no body, or with a plain
// form as the body, to next and answers all others with status 415.
func refuseUploads(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Reading a form value would otherwise save uploaded files to disk, even though
		// no page asks for any. An unparsable type is left empty, so it is refused too.
		mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if r.ContentLength != 0 && mediaType != "application/x-www-form-urlencoded" {
			http.Error(w, "File uploads are not accepted", http.StatusUnsupportedMediaType)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// staticHandler writes the file in the static directory named by the path of r to w,
// or a 404 response if there is none.
func staticHandler(w http.ResponseWriter, r *http.Request) {
	// Browsers would otherwise keep using an old stylesheet with a newer page.
	w.Header().Set("Cache-Control", "no-cache")
	http.StripPrefix("/static/", http.FileServerFS(staticFiles)).ServeHTTP(w, r)
}
