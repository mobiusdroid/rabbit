package internal

import (
	"io/fs"
	"log"
	"net/http"
)

// fs.Sub only fails on an invalid path, and this one is fixed.
var staticFiles, _ = fs.Sub(assets, "static")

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

// staticHandler writes the file in the static directory named by the path of r to w,
// or a 404 response if there is none.
func staticHandler(w http.ResponseWriter, r *http.Request) {
	// Browsers would otherwise keep using an old stylesheet with a newer page.
	w.Header().Set("Cache-Control", "no-cache")
	http.StripPrefix("/static/", http.FileServerFS(staticFiles)).ServeHTTP(w, r)
}
