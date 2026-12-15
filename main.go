package main

import (
	"bytes"
	"database/sql"
	"errors"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

const (
	maxNameLength        = 100
	maxDescriptionLength = 500
	// Matches the DECIMAL(10, 2) column, whose precision SQLite does not enforce.
	maxAmount = 99999999.99
	// Catches half-typed years such as 0026, which date inputs happily submit.
	minYear      = 2000
	maxYear      = 2099
	maxFormBytes = 64 << 10
)

// strconv.ParseFloat alone would also accept NaN, Inf, hex and exponents.
var amountPattern = regexp.MustCompile(`^(\d+(\.\d{1,2})?|\.\d{1,2})$`)

type Category struct {
	ID          int
	Name        string
	Description string
	HexColor    string
	Slug        string
	Items       []ExpenseItem
	Total       float64
}

type ExpenseItem struct {
	ID          int
	Name        string
	Description string
	Timestamp   string
	Amount      float64
	CategoryID  int
}

var db *sql.DB

// FormErrors maps a form field name to the message shown beside that field.
type FormErrors map[string]string

// CategoryForm holds a submitted category and any validation errors.
type CategoryForm struct {
	Name        string
	Description string
	Errors      FormErrors
}

// ExpenseForm holds a submitted expense item and any validation errors.
// Timestamp and Amount stay as text so rejected input can be shown again.
type ExpenseForm struct {
	Name        string
	Description string
	Timestamp   string
	Amount      string
	CategoryID  int
	Errors      FormErrors
}

// HomePage is the data rendered by templates/index.html.
type HomePage struct {
	Categories   []Category
	MonthTotal   float64
	CategoryForm CategoryForm
	ExpenseForm  ExpenseForm
}

// formatTime converts an RFC 3339 timestamp to a readable date. It returns
// "N/A" for an empty ts, and ts unchanged if it cannot be parsed.
func formatTime(ts string) string {
	if ts == "" {
		return "N/A"
	}

	t, err := time.Parse(time.RFC3339, ts)
	if err != nil {
		return ts
	}

	return t.Format("Jan 2, 2006 @ 3:04 PM")
}

// homeHandler serves the home page with empty forms.
func homeHandler(w http.ResponseWriter, r *http.Request) {
	renderHome(w, http.StatusOK, HomePage{})
}

// renderHome loads the categories into page and writes it to w with the given
// HTTP status. Callers set the form fields of page to redisplay rejected input.
func renderHome(w http.ResponseWriter, status int, page HomePage) {
	categories, err := loadCategoriesWithItems()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	page.Categories = categories
	for _, c := range categories {
		page.MonthTotal += c.Total
	}

	funcMap := template.FuncMap{
		"prettyDate": formatTime,
	}

	tmpl := template.Must(template.New("index.html").Funcs(funcMap).ParseFiles("templates/index.html"))

	// Buffered so a template failure can still be reported as a 500.
	var body bytes.Buffer
	if err := tmpl.Execute(&body, page); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	body.WriteTo(w)
}

// loadCategoriesWithItems returns all categories sorted by name, each with its
// expense items and total for the current month.
func loadCategoriesWithItems() ([]Category, error) {
	rows, err := db.Query("SELECT id, name, COALESCE(description, '') FROM categories ORDER BY LOWER(name) ASC")
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var categories []Category
	indexByID := map[int]int{}
	for rows.Next() {
		var c Category
		if err := rows.Scan(&c.ID, &c.Name, &c.Description); err != nil {
			return nil, err
		}
		indexByID[c.ID] = len(categories)
		categories = append(categories, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	now := time.Now()
	monthStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location())
	nextMonthStart := monthStart.AddDate(0, 1, 0)

	itemRows, err := db.Query(`SELECT id, name, COALESCE(description, ''), timestamp, amount, category_id
		FROM expense_items
		WHERE timestamp >= ? AND timestamp < ?
		ORDER BY timestamp DESC`,
		monthStart.Format("2006-01-02"), nextMonthStart.Format("2006-01-02"))
	if err != nil {
		return nil, err
	}
	defer itemRows.Close()

	for itemRows.Next() {
		var item ExpenseItem
		if err := itemRows.Scan(&item.ID, &item.Name, &item.Description, &item.Timestamp, &item.Amount, &item.CategoryID); err != nil {
			return nil, err
		}
		if i, ok := indexByID[item.CategoryID]; ok {
			categories[i].Items = append(categories[i].Items, item)
			categories[i].Total += item.Amount
		}
	}
	return categories, itemRows.Err()
}

// parsePostForm reads the size-limited form body of r. It writes an error
// response to w and returns false if the body is malformed or too large.
func parsePostForm(w http.ResponseWriter, r *http.Request) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxFormBytes)
	err := r.ParseForm()
	if err == nil {
		return true
	}

	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		http.Error(w, "Form submission is too large", http.StatusRequestEntityTooLarge)
	} else {
		http.Error(w, "Invalid form submission", http.StatusBadRequest)
	}
	return false
}

// validateText records an error in errs under field if value is not valid
// UTF-8, is longer than maxLength characters, or is empty while required.
func validateText(errs FormErrors, field, value string, maxLength int, required bool) {
	switch {
	case required && value == "":
		errs[field] = "This field is required."
	case !utf8.ValidString(value):
		errs[field] = "This contains invalid characters."
	case utf8.RuneCountInString(value) > maxLength:
		errs[field] = fmt.Sprintf("Use %d characters or fewer.", maxLength)
	}
}

// validateTimestamp returns an error message for a value that is not a
// datetime-local date within the supported years, or "" if it is valid.
func validateTimestamp(value string) string {
	if value == "" {
		return "This field is required."
	}
	t, err := time.Parse("2006-01-02T15:04", value)
	if err != nil {
		// Browsers include seconds when the user's picker sets them.
		t, err = time.Parse("2006-01-02T15:04:05", value)
	}
	if err != nil {
		return "Enter a valid date and time."
	}
	if t.Year() < minYear || t.Year() > maxYear {
		return fmt.Sprintf("Enter a year from %d to %d.", minYear, maxYear)
	}
	return ""
}

// validateAmount returns an error message for a value that is not a
// non-negative amount with at most two decimals, or "" if it is valid.
func validateAmount(value string) string {
	if value == "" {
		return "This field is required."
	}
	if !amountPattern.MatchString(value) {
		return "Enter an amount of 0 or more with up to two decimals, such as 12.50."
	}
	if amount, err := strconv.ParseFloat(value, 64); err != nil || amount > maxAmount {
		return fmt.Sprintf("Enter an amount no greater than %.2f.", maxAmount)
	}
	return ""
}

// newCategoryForm reads a category from the parsed form of r and returns it
// with any validation errors.
func newCategoryForm(r *http.Request) CategoryForm {
	form := CategoryForm{
		Name:        strings.TrimSpace(r.PostFormValue("name")),
		Description: strings.TrimSpace(r.PostFormValue("description")),
		Errors:      FormErrors{},
	}
	validateText(form.Errors, "name", form.Name, maxNameLength, true)
	validateText(form.Errors, "description", form.Description, maxDescriptionLength, false)
	return form
}

// newExpenseForm reads an expense item from the parsed form of r and returns
// it with any validation errors. The error is non-nil only if the category
// lookup fails.
func newExpenseForm(r *http.Request) (ExpenseForm, error) {
	form := ExpenseForm{
		Name:        strings.TrimSpace(r.PostFormValue("name")),
		Description: strings.TrimSpace(r.PostFormValue("description")),
		Timestamp:   strings.TrimSpace(r.PostFormValue("timestamp")),
		Amount:      strings.TrimSpace(r.PostFormValue("amount")),
		Errors:      FormErrors{},
	}
	validateText(form.Errors, "name", form.Name, maxNameLength, true)
	validateText(form.Errors, "description", form.Description, maxDescriptionLength, false)
	if msg := validateTimestamp(form.Timestamp); msg != "" {
		form.Errors["timestamp"] = msg
	}
	if msg := validateAmount(form.Amount); msg != "" {
		form.Errors["amount"] = msg
	}

	id, err := strconv.Atoi(r.PostFormValue("category_id"))
	if err != nil {
		form.Errors["category_id"] = "Choose a category."
		return form, nil
	}
	form.CategoryID = id

	// SQLite ignores foreign keys by default, so the insert would not catch this.
	var exists bool
	if err := db.QueryRow("SELECT EXISTS(SELECT 1 FROM categories WHERE id = ?)", id).Scan(&exists); err != nil {
		return form, err
	}
	if !exists {
		form.Errors["category_id"] = "Choose an existing category."
	}
	return form, nil
}

// isUniqueViolation reports whether err is a SQLite UNIQUE constraint failure.
func isUniqueViolation(err error) bool {
	var sqliteErr *sqlite.Error
	return errors.As(err, &sqliteErr) && sqliteErr.Code() == sqlite3.SQLITE_CONSTRAINT_UNIQUE
}

// addCategoryHandler saves a submitted category and redirects home, or
// redisplays the form with errors if the input is invalid.
func addCategoryHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	if !parsePostForm(w, r) {
		return
	}

	form := newCategoryForm(r)
	if len(form.Errors) == 0 {
		_, err := db.Exec("INSERT INTO categories (name, description) VALUES (?, ?)", form.Name, form.Description)
		if isUniqueViolation(err) {
			form.Errors["name"] = "A category with this name already exists."
		} else if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	}
	if len(form.Errors) > 0 {
		renderHome(w, http.StatusUnprocessableEntity, HomePage{CategoryForm: form})
		return
	}

	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// addExpenseItemHandler saves a submitted expense item and redirects home, or
// redisplays the form with errors if the input is invalid.
func addExpenseItemHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	if !parsePostForm(w, r) {
		return
	}

	form, err := newExpenseForm(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if len(form.Errors) > 0 {
		renderHome(w, http.StatusUnprocessableEntity, HomePage{ExpenseForm: form})
		return
	}

	_, err = db.Exec("INSERT INTO expense_items (name, description, timestamp, amount, category_id) VALUES (?, ?, ?, ?, ?)",
		form.Name, form.Description, form.Timestamp, form.Amount, form.CategoryID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// openDB opens the SQLite database at path, creating the file and tables if
// they do not exist, and returns the connection.
func openDB(path string) (*sql.DB, error) {
	conn, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	if _, err := conn.Exec(`
	CREATE TABLE IF NOT EXISTS categories (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		name TEXT UNIQUE NOT NULL,
		description TEXT,
		hex_color TEXT,
		slug TEXT UNIQUE
	);
	CREATE TABLE IF NOT EXISTS expense_items (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		name TEXT NOT NULL,
		description TEXT,
		timestamp DATETIME NOT NULL,
		amount DECIMAL(10, 2) NOT NULL,
		category_id INTEGER,
		FOREIGN KEY (category_id) REFERENCES categories(id)
	);`); err != nil {
		conn.Close()
		return nil, err
	}
	return conn, nil
}

// main opens the database and starts the web server.
func main() {
	var err error
	db, err = openDB("notes.db")
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()

	http.HandleFunc("/", homeHandler)
	http.HandleFunc("/add-category", addCategoryHandler)
	http.HandleFunc("/add-expense-item", addExpenseItemHandler)
	log.Println("Server running on http://localhost:8080")
	log.Fatal(http.ListenAndServe(":8080", nil))
}
