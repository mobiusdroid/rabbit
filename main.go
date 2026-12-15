package main

import (
	"database/sql"
	"html/template"
	"log"
	"net/http"
	"time"

	_ "modernc.org/sqlite"
)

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

type HomePage struct {
	Categories []Category
	MonthTotal float64
}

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

func homeHandler(w http.ResponseWriter, r *http.Request) {
	categories, err := loadCategoriesWithItems()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	page := HomePage{Categories: categories}
	for _, c := range categories {
		page.MonthTotal += c.Total
	}

	funcMap := template.FuncMap{
		"prettyDate": formatTime,
	}

	tmpl := template.Must(template.New("index.html").Funcs(funcMap).ParseFiles("templates/index.html"))
	tmpl.Execute(w, page)
}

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

func addCategoryHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}

	name := r.FormValue("name")
	description := r.FormValue("description")
	if name != "" {
		// Use '?' placeholders to prevent SQL injection
		_, err := db.Exec("INSERT INTO categories (name, description) VALUES (?, ?)", name, description)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	}

	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func addExpenseItemHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}

	name := r.FormValue("name")
	description := r.FormValue("description")
	timestamp := r.FormValue("timestamp")
	amount := r.FormValue("amount")
	categoryID := r.FormValue("category_id")
	if name != "" {
		// Use '?' placeholders to prevent SQL injection
		_, err := db.Exec("INSERT INTO expense_items (name, description, timestamp, amount, category_id) VALUES (?, ?, ?, ?, ?)", name, description, timestamp, amount, categoryID)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	}

	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func main() {
	var err error
	// Open (or create) the SQLite database file
	db, err = sql.Open("sqlite", "notes.db")
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()

	// Create the table if it doesn't exist
	_, err = db.Exec(`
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
	);`)
	if err != nil {
		log.Fatal(err)
	}

	http.HandleFunc("/", homeHandler)
	http.HandleFunc("/add-category", addCategoryHandler)
	http.HandleFunc("/add-expense-item", addExpenseItemHandler)
	log.Println("Server running on http://localhost:8080")
	log.Fatal(http.ListenAndServe(":8080", nil))
}
