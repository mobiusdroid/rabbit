package internal

import (
	"bytes"
	"database/sql"
	"embed"
	"fmt"
	"html/template"
	"math"
	"net/http"
	"slices"
	"time"
)

// Built into the binary so it runs from any directory and ships as a single file.
//
//go:embed templates static
var assets embed.FS

var homeTemplate = template.Must(template.New("index.html").Funcs(template.FuncMap{
	"prettyDate": formatTime,
	"abs":        math.Abs,
}).ParseFS(assets, "templates/index.html"))

// HomePage is the data rendered by templates/index.html. Month is the start of the
// month being viewed, which callers of renderHome must set, and Months lists the
// ones that can be chosen, newest first. MinDate and MaxDate limit the date inputs to
// those months. Budget is invalid when Month has no explicit budget, and
// Remaining is negative when overspent.
// EditForm replaces the table row of the item it edits, if its ID is set, and
// CategoryEditForm does the same for a category's heading. DefaultCategory is the
// name of the category that takes over the expenses of deleted ones.
type HomePage struct {
	Categories   []Category
	MonthTotal   float64
	Month        time.Time
	Months       []MonthSlot
	MinDate      string
	MaxDate      string
	Budget       sql.NullFloat64
	Remaining    float64
	BudgetForm   BudgetForm
	CategoryForm CategoryForm
	ExpenseForm  ExpenseForm
	EditForm     ExpenseForm
	History      HistoryChart
	Trends       TrendChart

	CategoryEditForm CategoryForm
	DefaultCategory  string
}

// formatTime converts ts, an RFC 3339 timestamp, to a readable date. It returns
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

// homeHandler writes the home page with empty forms to w, showing the month given
// in the address of r or the current one if that is missing or invalid.
func (app *App) homeHandler(w http.ResponseWriter, r *http.Request) {
	month, _ := selectMonth(r.URL.Query().Get("month"))
	app.renderHome(w, http.StatusOK, HomePage{Month: month})
}

// renderHome loads the categories and budget into page and writes it to w with
// the given HTTP status. Callers set the form fields of page to redisplay
// rejected input. If loading or rendering fails, it writes a 500 response.
func (app *App) renderHome(w http.ResponseWriter, status int, page HomePage) {
	categories, err := app.loadCategoriesWithItems(page.Month)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	page.Categories = categories
	for _, c := range categories {
		page.MonthTotal += c.Total
		if c.IsDefault {
			page.DefaultCategory = c.Name
		}
	}

	page.Budget, err = app.loadBudget(page.Month.Format("2006-01"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if page.Budget.Valid {
		// Summed floats drift, which could report a fully spent budget as overspent.
		page.Remaining = (math.Round(page.Budget.Float64*100) - math.Round(page.MonthTotal*100)) / 100
		if page.BudgetForm.Errors == nil {
			page.BudgetForm.Amount = fmt.Sprintf("%.2f", page.Budget.Float64)
		}
	}

	slots := monthSlots(time.Now())
	page.Months = slices.Clone(slots)
	slices.Reverse(page.Months)
	earliest, latest := dateRange(time.Now())
	page.MinDate, page.MaxDate = earliest.Format("2006-01-02T15:04"), latest.Format("2006-01-02T15:04")
	if page.ExpenseForm.Errors == nil && !page.Month.Equal(page.Months[0].Start) {
		// An empty date input opens its calendar on today, far from the month being filled in.
		page.ExpenseForm.Timestamp = page.Month.Format("2006-01-02") + "T12:00"
	}

	months, err := app.loadHistory(slots)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	page.History = newHistoryChart(months)

	trends, first, err := app.loadCategoryTrends(slots)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	page.Trends = newTrendChart(slots, limitTrends(trends), first)

	// Buffered so a template failure can still be reported as a 500.
	var body bytes.Buffer
	if err := homeTemplate.Execute(&body, page); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	// Headers are already sent, so a failed write (usually the client hanging up)
	// cannot be reported to anyone.
	_, _ = body.WriteTo(w)
}

// loadCategoriesWithItems returns all categories sorted by name, each with its
// expense items and total for the month beginning at monthStart. The error is
// non-nil if a query fails.
func (app *App) loadCategoriesWithItems(monthStart time.Time) ([]Category, error) {
	rows, err := app.db.Query(`SELECT id, name, COALESCE(description, ''), COALESCE(slug, '') = ?,
			(SELECT COUNT(*) FROM expense_items WHERE category_id = categories.id)
		FROM categories ORDER BY LOWER(name) ASC`, defaultCategorySlug)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var categories []Category
	indexByID := map[int]int{}
	for rows.Next() {
		var c Category
		if err := rows.Scan(&c.ID, &c.Name, &c.Description, &c.IsDefault, &c.ItemCount); err != nil {
			return nil, err
		}
		indexByID[c.ID] = len(categories)
		categories = append(categories, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	nextMonthStart := monthStart.AddDate(0, 1, 0)

	itemRows, err := app.db.Query(`SELECT id, name, COALESCE(description, ''), timestamp, amount, category_id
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
