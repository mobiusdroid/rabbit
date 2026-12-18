package main

import (
	"bytes"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"log"
	"math"
	"mime"
	"net"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

const (
	// There is no login, so the app must not be reachable from other devices.
	listenAddress = "127.0.0.1:8080"
	// Inline scripts and styles stay blocked, so text that slipped past the template's
	// escaping still could not run. The data: images are icons in Pico's stylesheet.
	contentSecurityPolicy = "default-src 'none'; script-src 'self'; style-src 'self'; " +
		"img-src 'self' data:; connect-src 'self'; form-action 'self'; " +
		"base-uri 'none'; frame-ancestors 'none'"

	maxNameLength        = 100
	maxDescriptionLength = 500
	// Matches the DECIMAL(10, 2) column, whose precision SQLite does not enforce.
	maxAmount    = 99999999.99
	maxFormBytes = 64 << 10

	// Identifies the default category, which can be renamed but not deleted.
	defaultCategorySlug = "uncategorized"

	historyMonths = 12
	// Colors get hard to tell apart beyond this many lines.
	maxTrendLines = 8
	// Vertical positions in the chart, in pixels. Horizontal ones are percentages, so
	// the chart fits any screen without shrinking its text.
	chartTop    = 10.0
	chartBottom = 180.0
)

// strconv.ParseFloat alone would also accept NaN, Inf, hex and exponents.
var amountPattern = regexp.MustCompile(`^(\d+(\.\d{1,2})?|\.\d{1,2})$`)

// Recomputing every month, rather than adjusting one, keeps the saved balances
// right when an edit moves an expense from one month to another. Months with
// expenses but no budget get a budget of 0, so their spending is still recorded.
const updateBalancesSQL = `
	INSERT INTO monthly_budget (month, amount)
	SELECT DISTINCT substr(timestamp, 1, 7), 0 FROM expense_items
	WHERE substr(timestamp, 1, 7) NOT IN (SELECT month FROM monthly_budget);
	UPDATE monthly_budget
	SET surplus = MAX(balances.balance, 0), deficit = MAX(-balances.balance, 0)
	FROM (
		SELECT b.id, ROUND(b.amount - COALESCE(SUM(e.amount), 0), 2) AS balance
		FROM monthly_budget b
		LEFT JOIN expense_items e ON substr(e.timestamp, 1, 7) = b.month
		GROUP BY b.id
	) AS balances
	WHERE monthly_budget.id = balances.id`

var errDefaultCategory = errors.New("the default category cannot be deleted")

var db *sql.DB

// Built into the binary so it runs from any directory and ships as a single file.
//
//go:embed templates static
var assets embed.FS

var homeTemplate = template.Must(template.New("index.html").Funcs(template.FuncMap{
	"prettyDate": formatTime,
	"abs":        math.Abs,
}).ParseFS(assets, "templates/index.html"))

// fs.Sub only fails on an invalid path, and this one is fixed.
var staticFiles, _ = fs.Sub(assets, "static")

// Category is an expense category. Items and Total cover the viewed month only,
// while ItemCount covers every month. IsDefault marks the one category that cannot
// be deleted.
type Category struct {
	ID          int
	Name        string
	Description string
	HexColor    string
	Slug        string
	IsDefault   bool
	ItemCount   int
	Items       []ExpenseItem
	Total       float64
}

// ExpenseItem is a single saved expense belonging to the category CategoryID.
type ExpenseItem struct {
	ID          int
	Name        string
	Description string
	Timestamp   string
	Amount      float64
	CategoryID  int
}

// FormErrors maps a form field name to the message shown beside that field.
type FormErrors map[string]string

// CategoryForm holds a submitted category and any validation errors. ID is the
// category being edited, or 0 when adding a new one.
type CategoryForm struct {
	ID          int
	Name        string
	Description string
	Errors      FormErrors
}

// ExpenseForm holds a submitted expense item and any validation errors.
// Timestamp and Amount stay as text so rejected input can be shown again.
// ID is the item being edited, or 0 when adding a new one.
type ExpenseForm struct {
	ID          int
	Name        string
	Description string
	Timestamp   string
	Amount      string
	CategoryID  int
	Errors      FormErrors
}

// BudgetForm holds a submitted monthly budget and any validation errors.
type BudgetForm struct {
	Amount string
	Errors FormErrors
}

// MonthSlot is the strip of a chart belonging to the month beginning at Start. X is
// its left edge and Width its width, both in percent. ShowYear is true if the year
// belongs under the month's name.
type MonthSlot struct {
	Start    time.Time
	X        float64
	Width    float64
	ShowYear bool
}

// HistoryMonth is one month of the spending chart. Recorded is false if the month
// has no monthly_budget row, which leaves the amounts at 0. BudgetY is in pixels, and
// SpentPath, SurplusPath and OverPath are SVG paths, empty when there is nothing
// to draw.
type HistoryMonth struct {
	MonthSlot
	Recorded    bool
	Budget      float64
	Spent       float64
	Surplus     float64
	Deficit     float64
	BudgetY     float64
	SpentPath   string
	SurplusPath string
	OverPath    string
}

// ChartTick is a labelled horizontal gridline, Y pixels from the top of the chart.
type ChartTick struct {
	Y     float64
	Label string
}

// HistoryChart is the spending chart. Ticks is empty if there is nothing to plot.
type HistoryChart struct {
	Months []HistoryMonth
	Ticks  []ChartTick
}

// TrendSegment is a straight piece of a line. X positions are in percent and Y
// positions in pixels.
type TrendSegment struct {
	X1, Y1, X2, Y2 float64
}

// CategoryTrend is one category's line. Spent has an amount for every month of the
// chart and Total is their sum. Color numbers the line's color, and EndX and EndY
// place the dot at its latest month.
type CategoryTrend struct {
	Name     string
	Spent    []float64
	Total    float64
	Color    int
	Segments []TrendSegment
	EndX     float64
	EndY     float64
}

// TrendChart is the spending by category chart. First is the index of the month
// where the lines start. Ticks is empty if there is nothing to plot.
type TrendChart struct {
	Months     []MonthSlot
	First      int
	Categories []CategoryTrend
	Ticks      []ChartTick
}

// HomePage is the data rendered by templates/index.html. Month is the start of the
// month being viewed, which callers of renderHome must set, and Months lists the
// ones that can be chosen, newest first. MinDate and MaxDate limit the date inputs to
// those months. Budget is invalid when Month has neither a budget nor expenses, and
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
func homeHandler(w http.ResponseWriter, r *http.Request) {
	month, _ := selectMonth(r.URL.Query().Get("month"))
	renderHome(w, http.StatusOK, HomePage{Month: month})
}

// staticHandler writes the file in the static directory named by the path of r to w,
// or a 404 response if there is none.
func staticHandler(w http.ResponseWriter, r *http.Request) {
	// Browsers would otherwise keep using an old stylesheet with a newer page.
	w.Header().Set("Cache-Control", "no-cache")
	http.StripPrefix("/static/", http.FileServerFS(staticFiles)).ServeHTTP(w, r)
}

// renderHome loads the categories and budget into page and writes it to w with
// the given HTTP status. Callers set the form fields of page to redisplay
// rejected input. If loading or rendering fails, it writes a 500 response.
func renderHome(w http.ResponseWriter, status int, page HomePage) {
	categories, err := loadCategoriesWithItems(page.Month)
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

	page.Budget, err = loadBudget(page.Month.Format("2006-01"))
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

	months, err := loadHistory(slots)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	page.History = newHistoryChart(months)

	trends, first, err := loadCategoryTrends(slots)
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
func loadCategoriesWithItems(monthStart time.Time) ([]Category, error) {
	rows, err := db.Query(`SELECT id, name, COALESCE(description, ''), COALESCE(slug, '') = ?,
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

// dateRange returns the first and last second of the historyMonths months ending with
// the one containing now.
func dateRange(now time.Time) (time.Time, time.Time) {
	slots := monthSlots(now)
	return slots[0].Start, slots[len(slots)-1].Start.AddDate(0, 1, 0).Add(-time.Second)
}

// selectMonth returns the start of the month given as YYYY-MM, or of the current
// month if value is empty. If value is not one of the months offered on the page, it
// returns the current month and false.
func selectMonth(value string) (time.Time, bool) {
	slots := monthSlots(time.Now())
	for _, slot := range slots {
		if slot.Start.Format("2006-01") == value {
			return slot.Start, true
		}
	}
	return slots[len(slots)-1].Start, value == ""
}

// homeURL returns the address of the home page showing the month given as YYYY-MM,
// or the current one if that month cannot be viewed.
func homeURL(month string) string {
	start, _ := selectMonth(month)
	return "/?month=" + start.Format("2006-01")
}

// loadBudget returns the budget for month, given as YYYY-MM. The result is
// invalid if the month has no row, and the error is non-nil only if the query fails.
func loadBudget(month string) (sql.NullFloat64, error) {
	var budget sql.NullFloat64
	err := db.QueryRow("SELECT amount FROM monthly_budget WHERE month = ?", month).Scan(&budget)
	if errors.Is(err, sql.ErrNoRows) {
		return budget, nil
	}
	return budget, err
}

// monthSlots returns the historyMonths months ending with the one containing now,
// oldest first, spread evenly across a chart.
func monthSlots(now time.Time) []MonthSlot {
	slots := make([]MonthSlot, historyMonths)
	for i := range slots {
		// Counted from the 1st because stepping back from the 31st can skip a month.
		start := time.Date(now.Year(), now.Month()-time.Month(historyMonths-1-i), 1, 0, 0, 0, 0, time.UTC)
		slots[i] = MonthSlot{
			Start: start,
			X:     float64(i) * 100 / historyMonths,
			Width: 100.0 / historyMonths,
			// A year on both the first month and the January beside it would overlap on phones.
			ShowYear: start.Month() == time.January || i == 0 && start.Month() != time.December,
		}
	}
	return slots
}

// loadHistory returns the months in slots with their saved amounts. The error is
// non-nil if the query fails.
func loadHistory(slots []MonthSlot) ([]HistoryMonth, error) {
	months := make([]HistoryMonth, len(slots))
	indexByMonth := map[string]int{}
	for i := range months {
		months[i].MonthSlot = slots[i]
		indexByMonth[months[i].Start.Format("2006-01")] = i
	}

	rows, err := db.Query("SELECT month, amount, surplus, deficit FROM monthly_budget WHERE month BETWEEN ? AND ?",
		months[0].Start.Format("2006-01"), months[len(months)-1].Start.Format("2006-01"))
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	for rows.Next() {
		var month string
		var budget, surplus, deficit float64
		if err := rows.Scan(&month, &budget, &surplus, &deficit); err != nil {
			return nil, err
		}
		if i, ok := indexByMonth[month]; ok {
			m := &months[i]
			m.Recorded, m.Budget, m.Surplus, m.Deficit = true, budget, surplus, deficit
			m.Spent = math.Round((budget-surplus+deficit)*100) / 100
		}
	}
	return months, rows.Err()
}

// newHistoryChart returns a chart of months with every bar, budget line and
// gridline positioned on a scale that fits the largest budget or total.
func newHistoryChart(months []HistoryMonth) HistoryChart {
	chart := HistoryChart{Months: months}
	var largest float64
	for _, m := range months {
		largest = max(largest, m.Budget, m.Spent)
	}
	if largest == 0 {
		return chart
	}

	ticks, y := newScale(largest)
	chart.Ticks = ticks
	for i := range months {
		m := &months[i]
		m.BudgetY = y(m.Budget)
		if m.Budget > 0 && m.Spent > m.Budget {
			m.SpentPath = barPath(chartBottom, m.BudgetY, false)
			m.OverPath = barPath(m.BudgetY, y(m.Spent), true)
			continue
		}
		underBudget := m.Budget > m.Spent
		if m.Spent > 0 {
			m.SpentPath = barPath(chartBottom, y(m.Spent), !underBudget)
		}
		if underBudget {
			m.SurplusPath = barPath(y(m.Spent), m.BudgetY, false)
		}
	}
	return chart
}

// loadCategoryTrends returns what was spent in each month of slots for every
// category, oldest category first, and the index of the first month since expenses
// were first recorded, or len(slots) if there are none. The error is non-nil if the
// query fails.
func loadCategoryTrends(slots []MonthSlot) ([]CategoryTrend, int, error) {
	indexByMonth := map[string]int{}
	for i, slot := range slots {
		indexByMonth[slot.Start.Format("2006-01")] = i
	}

	rows, err := db.Query(`SELECT c.id, c.name, COALESCE(substr(e.timestamp, 1, 7), '') AS month, COALESCE(SUM(e.amount), 0)
		FROM categories c
		LEFT JOIN expense_items e ON e.category_id = c.id AND substr(e.timestamp, 1, 7) <= ?
		GROUP BY c.id, month
		ORDER BY c.id`, slots[len(slots)-1].Start.Format("2006-01"))
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	var trends []CategoryTrend
	first, lastID := len(slots), 0
	for rows.Next() {
		var id int
		var name, month string
		var spent float64
		if err := rows.Scan(&id, &name, &month, &spent); err != nil {
			return nil, 0, err
		}
		if len(trends) == 0 || id != lastID {
			trends = append(trends, CategoryTrend{Name: name, Spent: make([]float64, len(slots))})
			lastID = id
		}
		if month == "" {
			continue
		}
		i, ok := indexByMonth[month]
		if !ok {
			// Older than the chart, so its first month already counts as recorded.
			first = 0
			continue
		}
		first = min(first, i)
		trend := &trends[len(trends)-1]
		trend.Spent[i] = math.Round(spent*100) / 100
		trend.Total += trend.Spent[i]
	}
	return trends, first, rows.Err()
}

// limitTrends colors trends and returns those with any spending. If there are more
// than maxTrendLines, the smallest are combined into a single gray one at the end.
func limitTrends(trends []CategoryTrend) []CategoryTrend {
	// Colored by age, not by amount, so a category keeps its color as spending changes.
	var others *CategoryTrend
	if len(trends) > maxTrendLines {
		totals := make([]float64, len(trends))
		for i, trend := range trends {
			totals[i] = trend.Total
		}
		slices.Sort(totals)
		slices.Reverse(totals)
		smallestKept := totals[maxTrendLines-2]

		var kept []CategoryTrend
		others = &CategoryTrend{Name: "All other categories", Color: maxTrendLines, Spent: make([]float64, len(trends[0].Spent))}
		for _, trend := range trends {
			if trend.Total >= smallestKept && len(kept) < maxTrendLines-1 {
				kept = append(kept, trend)
				continue
			}
			others.Total += trend.Total
			for i, spent := range trend.Spent {
				others.Spent[i] = math.Round((others.Spent[i]+spent)*100) / 100
			}
		}
		trends = kept
	}

	var shown []CategoryTrend
	for i, trend := range trends {
		trend.Color = i
		if trend.Total > 0 {
			shown = append(shown, trend)
		}
	}
	if others != nil && others.Total > 0 {
		shown = append(shown, *others)
	}
	return shown
}

// newTrendChart returns a chart of trends over the months in slots, with every line
// starting at the month with index first.
func newTrendChart(slots []MonthSlot, trends []CategoryTrend, first int) TrendChart {
	chart := TrendChart{Months: slots, First: first, Categories: trends}
	var largest float64
	for _, trend := range trends {
		largest = max(largest, slices.Max(trend.Spent))
	}
	if largest == 0 {
		return chart
	}

	ticks, y := newScale(largest)
	chart.Ticks = ticks
	x := func(i int) float64 {
		return slots[i].X + slots[i].Width/2
	}
	last := len(slots) - 1
	for i := range trends {
		trend := &trends[i]
		for j := first; j < last; j++ {
			trend.Segments = append(trend.Segments, TrendSegment{X1: x(j), Y1: y(trend.Spent[j]), X2: x(j + 1), Y2: y(trend.Spent[j+1])})
		}
		trend.EndX, trend.EndY = x(last), y(trend.Spent[last])
	}
	return chart
}

// newScale returns the gridlines of a chart whose highest amount is largest, which
// must be above 0, and a function converting an amount to its Y position.
func newScale(largest float64) ([]ChartTick, func(float64) float64) {
	step := tickStep(largest)
	tickCount := math.Ceil(largest / step)
	y := func(amount float64) float64 {
		return chartBottom - amount/(step*tickCount)*(chartBottom-chartTop)
	}
	var ticks []ChartTick
	for i := 0.0; i <= tickCount; i++ {
		ticks = append(ticks, ChartTick{Y: y(i * step), Label: axisLabel(i * step)})
	}
	return ticks, y
}

// tickStep returns a round gap between gridlines, at least 1, that splits largest
// into at most five parts.
func tickStep(largest float64) float64 {
	for magnitude := 1.0; ; magnitude *= 10 {
		for _, multiple := range []float64{1, 2, 5} {
			if step := multiple * magnitude; largest <= step*5 {
				return step
			}
		}
	}
}

// axisLabel returns amount, a whole number of dollars, as a short label such as
// $500, $20K or $5M.
func axisLabel(amount float64) string {
	switch {
	case amount >= 1e6:
		return fmt.Sprintf("$%gM", amount/1e6)
	case amount >= 1e4:
		return fmt.Sprintf("$%gK", amount/1e3)
	}
	return fmt.Sprintf("$%.0f", amount)
}

// barPath returns an SVG path for a bar centered on x = 0 between the y positions
// bottom and top. The upper corners are rounded if rounded is true.
func barPath(bottom, top float64, rounded bool) string {
	const halfWidth = 8.0
	radius := 0.0
	if rounded {
		radius = min(4, bottom-top)
	}
	return fmt.Sprintf("M%.2f %.2fV%.2fQ%.2f %.2f %.2f %.2fH%.2fQ%.2f %.2f %.2f %.2fV%.2fZ",
		-halfWidth, bottom, top+radius, -halfWidth, top, -halfWidth+radius, top,
		halfWidth-radius, halfWidth, top, halfWidth, top+radius, bottom)
}

// execAndUpdateBalances runs query, a write to expense_items or monthly_budget,
// with args and then updates the surplus and deficit of every month, adding a
// budget of 0 for any month that has expenses but no budget.
// If either step fails, neither is saved and the error is returned.
func execAndUpdateBalances(query string, args ...any) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := tx.Exec(query, args...); err != nil {
		return err
	}
	if _, err := tx.Exec(updateBalancesSQL); err != nil {
		return err
	}
	return tx.Commit()
}

// parsePostForm reads the size-limited form body of r and returns true on
// success. If the body is malformed or too large, it writes an error response
// to w and returns false.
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

// validateTimestamp returns an error message if value is not a datetime-local
// date within the months that can be viewed, or "" if it is valid.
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
	if earliest, latest := dateRange(time.Now()); t.Before(earliest) || t.After(latest) {
		return fmt.Sprintf("Enter a date from %s to %s.", earliest.Format("January 2006"), latest.Format("January 2006"))
	}
	return ""
}

// validateAmount returns an error message if value is not a non-negative amount
// of at most maxAmount with up to two decimals, or "" if it is valid.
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

// addCategoryHandler saves the category submitted in r and redirects home
// through w. Invalid input redisplays the form with errors instead.
func addCategoryHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	if !parsePostForm(w, r) {
		return
	}
	month, _ := selectMonth(r.FormValue("month"))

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
		renderHome(w, http.StatusUnprocessableEntity, HomePage{Month: month, CategoryForm: form})
		return
	}

	http.Redirect(w, r, homeURL(r.FormValue("month")), http.StatusSeeOther)
}

// loadCategoryForm returns a form filled in with the saved category id. The error
// is sql.ErrNoRows if there is no such category, or any other query failure.
func loadCategoryForm(id int) (CategoryForm, error) {
	form := CategoryForm{ID: id}
	err := db.QueryRow("SELECT name, COALESCE(description, '') FROM categories WHERE id = ?", id).
		Scan(&form.Name, &form.Description)
	return form, err
}

// editCategoryHandler edits the category whose ID is given in r. A GET writes the
// home page to w with the category's heading as a form, and a POST saves the
// submitted changes and redirects home. Invalid input redisplays the form with
// errors, a non-numeric ID gets status 400, and an unknown one 404.
func editCategoryHandler(w http.ResponseWriter, r *http.Request) {
	if !parsePostForm(w, r) {
		return
	}
	month, _ := selectMonth(r.FormValue("month"))
	id, err := strconv.Atoi(r.FormValue("id"))
	if err != nil {
		http.Error(w, "Invalid category", http.StatusBadRequest)
		return
	}

	saved, err := loadCategoryForm(id)
	if errors.Is(err, sql.ErrNoRows) {
		http.Error(w, "Category not found", http.StatusNotFound)
		return
	} else if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if r.Method != http.MethodPost {
		renderHome(w, http.StatusOK, HomePage{Month: month, CategoryEditForm: saved})
		return
	}

	form := newCategoryForm(r)
	form.ID = id
	if len(form.Errors) == 0 {
		_, err := db.Exec("UPDATE categories SET name = ?, description = ? WHERE id = ?", form.Name, form.Description, id)
		if isUniqueViolation(err) {
			form.Errors["name"] = "A category with this name already exists."
		} else if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	}
	if len(form.Errors) > 0 {
		renderHome(w, http.StatusUnprocessableEntity, HomePage{Month: month, CategoryEditForm: form})
		return
	}

	http.Redirect(w, r, homeURL(r.FormValue("month")), http.StatusSeeOther)
}

// deleteCategory moves every expense item of category id to the default category
// and deletes the category. If either step fails, neither is saved. The error is
// errDefaultCategory if id is the default category, or any query failure.
func deleteCategory(id int) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var defaultID int
	if err := tx.QueryRow("SELECT id FROM categories WHERE slug = ?", defaultCategorySlug).Scan(&defaultID); err != nil {
		return err
	}
	if id == defaultID {
		return errDefaultCategory
	}
	if _, err := tx.Exec("UPDATE expense_items SET category_id = ? WHERE category_id = ?", defaultID, id); err != nil {
		return err
	}
	if _, err := tx.Exec("DELETE FROM categories WHERE id = ?", id); err != nil {
		return err
	}
	return tx.Commit()
}

// deleteCategoryHandler deletes the category whose ID is submitted in r, keeping
// its expense items, and redirects home through w. A non-numeric ID or that of the
// default category is answered with status 400.
func deleteCategoryHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	if !parsePostForm(w, r) {
		return
	}

	id, err := strconv.Atoi(r.PostFormValue("id"))
	if err != nil {
		http.Error(w, "Invalid category", http.StatusBadRequest)
		return
	}

	if err := deleteCategory(id); errors.Is(err, errDefaultCategory) {
		http.Error(w, "The default category cannot be deleted", http.StatusBadRequest)
		return
	} else if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	http.Redirect(w, r, homeURL(r.FormValue("month")), http.StatusSeeOther)
}

// addExpenseItemHandler saves the expense item submitted in r and redirects
// through w to the month it is dated in, so the new item is visible. Invalid input
// redisplays the form with errors instead.
func addExpenseItemHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	if !parsePostForm(w, r) {
		return
	}
	month, _ := selectMonth(r.FormValue("month"))

	form, err := newExpenseForm(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if len(form.Errors) > 0 {
		renderHome(w, http.StatusUnprocessableEntity, HomePage{Month: month, ExpenseForm: form})
		return
	}

	err = execAndUpdateBalances("INSERT INTO expense_items (name, description, timestamp, amount, category_id) VALUES (?, ?, ?, ?, ?)",
		form.Name, form.Description, form.Timestamp, form.Amount, form.CategoryID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	http.Redirect(w, r, homeURL(form.Timestamp[:len("2006-01")]), http.StatusSeeOther)
}

// loadExpenseForm returns a form filled in with the saved expense item id. The
// error is sql.ErrNoRows if there is no such item, or any other query failure.
func loadExpenseForm(id int) (ExpenseForm, error) {
	form := ExpenseForm{ID: id}
	var amount float64
	err := db.QueryRow(`SELECT name, COALESCE(description, ''), timestamp, amount, COALESCE(category_id, 0)
		FROM expense_items WHERE id = ?`, id).
		Scan(&form.Name, &form.Description, &form.Timestamp, &amount, &form.CategoryID)
	if err != nil {
		return form, err
	}

	// The driver returns RFC 3339, which datetime-local inputs show as blank.
	if t, err := time.Parse(time.RFC3339, form.Timestamp); err == nil {
		form.Timestamp = t.Format("2006-01-02T15:04")
	}
	form.Amount = fmt.Sprintf("%.2f", amount)
	return form, nil
}

// editExpenseItemHandler edits the expense item whose ID is given in r. A GET
// writes the home page to w with the item's row as a form, and a POST saves the
// submitted changes and redirects home. Invalid input redisplays the form with
// errors, a non-numeric ID gets status 400, and an unknown one 404.
func editExpenseItemHandler(w http.ResponseWriter, r *http.Request) {
	if !parsePostForm(w, r) {
		return
	}
	month, _ := selectMonth(r.FormValue("month"))
	id, err := strconv.Atoi(r.FormValue("id"))
	if err != nil {
		http.Error(w, "Invalid expense item", http.StatusBadRequest)
		return
	}

	saved, err := loadExpenseForm(id)
	if errors.Is(err, sql.ErrNoRows) {
		http.Error(w, "Expense item not found", http.StatusNotFound)
		return
	} else if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if r.Method != http.MethodPost {
		renderHome(w, http.StatusOK, HomePage{Month: month, EditForm: saved})
		return
	}

	form, err := newExpenseForm(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	form.ID = id
	if len(form.Errors) > 0 {
		renderHome(w, http.StatusUnprocessableEntity, HomePage{Month: month, EditForm: form})
		return
	}

	err = execAndUpdateBalances("UPDATE expense_items SET name = ?, description = ?, timestamp = ?, amount = ?, category_id = ? WHERE id = ?",
		form.Name, form.Description, form.Timestamp, form.Amount, form.CategoryID, id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	http.Redirect(w, r, homeURL(r.FormValue("month")), http.StatusSeeOther)
}

// deleteExpenseItemHandler deletes the expense item whose ID is submitted in r
// and redirects home through w. A non-numeric ID is answered with status 400.
func deleteExpenseItemHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	if !parsePostForm(w, r) {
		return
	}

	id, err := strconv.Atoi(r.PostFormValue("id"))
	if err != nil {
		http.Error(w, "Invalid expense item", http.StatusBadRequest)
		return
	}

	// A missing row is not an error: a double click or stale tab already got its wish.
	if err := execAndUpdateBalances("DELETE FROM expense_items WHERE id = ?", id); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	http.Redirect(w, r, homeURL(r.FormValue("month")), http.StatusSeeOther)
}

// setBudgetHandler saves the submitted amount from r as the budget of the
// submitted month, replacing any earlier one, and redirects home through w. An
// invalid amount redisplays the form with errors instead, and a month that cannot
// be viewed is answered with status 400.
func setBudgetHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	if !parsePostForm(w, r) {
		return
	}

	// Falling back to the current month here would overwrite the wrong budget.
	month, ok := selectMonth(r.PostFormValue("month"))
	if !ok {
		http.Error(w, "Choose one of the last 12 months", http.StatusBadRequest)
		return
	}

	form := BudgetForm{Amount: strings.TrimSpace(r.PostFormValue("amount")), Errors: FormErrors{}}
	if msg := validateAmount(form.Amount); msg != "" {
		form.Errors["amount"] = msg
		renderHome(w, http.StatusUnprocessableEntity, HomePage{Month: month, BudgetForm: form})
		return
	}

	err := execAndUpdateBalances(`INSERT INTO monthly_budget (month, amount) VALUES (?, ?)
		ON CONFLICT (month) DO UPDATE SET amount = excluded.amount`,
		month.Format("2006-01"), form.Amount)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	http.Redirect(w, r, homeURL(r.FormValue("month")), http.StatusSeeOther)
}

// addBalanceColumns adds the surplus and deficit columns to the monthly_budget
// table of conn if they are missing, and fills them in for every month that has
// a budget or expenses.
// The error is non-nil if a query fails.
func addBalanceColumns(conn *sql.DB) error {
	for _, column := range []string{"surplus", "deficit"} {
		var exists bool
		err := conn.QueryRow("SELECT EXISTS(SELECT 1 FROM pragma_table_info('monthly_budget') WHERE name = ?)", column).Scan(&exists)
		if err != nil {
			return err
		}
		if exists {
			continue
		}
		if _, err := conn.Exec("ALTER TABLE monthly_budget ADD COLUMN " + column + " DECIMAL(10, 2) NOT NULL DEFAULT 0"); err != nil {
			return err
		}
	}
	_, err := conn.Exec(updateBalancesSQL)
	return err
}

// ensureDefaultCategory adds the default category to conn if it is missing. An
// existing category named Uncategorized becomes the default instead of getting a
// near duplicate. The error is non-nil if a query fails.
func ensureDefaultCategory(conn *sql.DB) error {
	_, err := conn.Exec(`
	UPDATE categories SET slug = ?1
	WHERE id = (SELECT MIN(id) FROM categories WHERE LOWER(name) = 'uncategorized')
		AND NOT EXISTS (SELECT 1 FROM categories WHERE slug = ?1)`, defaultCategorySlug)
	if err != nil {
		return err
	}
	_, err = conn.Exec(`
	INSERT INTO categories (name, slug)
	SELECT 'Uncategorized', ?1
	WHERE NOT EXISTS (SELECT 1 FROM categories WHERE slug = ?1)`, defaultCategorySlug)
	return err
}

// openDB opens the SQLite database at path, creating the file and any missing
// tables, columns or default category, and returns the connection. The error is non-nil if any
// of this fails.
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
	);
	CREATE TABLE IF NOT EXISTS monthly_budget (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		month TEXT UNIQUE NOT NULL,
		amount DECIMAL(10, 2) NOT NULL,
		surplus DECIMAL(10, 2) NOT NULL DEFAULT 0,
		deficit DECIMAL(10, 2) NOT NULL DEFAULT 0
	);`); err != nil {
		conn.Close()
		return nil, err
	}
	if err := addBalanceColumns(conn); err != nil {
		conn.Close()
		return nil, err
	}
	if err := ensureDefaultCategory(conn); err != nil {
		conn.Close()
		return nil, err
	}
	return conn, nil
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

// addSecurityHeaders returns a handler that tells browsers to limit what the responses
// of next can do, and then passes every request to next.
func addSecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", contentSecurityPolicy)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		next.ServeHTTP(w, r)
	})
}

// newHandler returns the handler for the whole app: every route, behind the checks
// that keep other websites from reading or changing the data and that refuse uploads,
// with security headers on every response.
func newHandler() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("/", homeHandler)
	mux.HandleFunc("/static/", staticHandler)
	mux.HandleFunc("/add-category", addCategoryHandler)
	mux.HandleFunc("/edit-category", editCategoryHandler)
	mux.HandleFunc("/delete-category", deleteCategoryHandler)
	mux.HandleFunc("/add-expense-item", addExpenseItemHandler)
	mux.HandleFunc("/edit-expense-item", editExpenseItemHandler)
	mux.HandleFunc("/delete-expense-item", deleteExpenseItemHandler)
	mux.HandleFunc("/set-budget", setBudgetHandler)

	return addSecurityHeaders(allowLocalhostOnly(http.NewCrossOriginProtection().Handler(refuseUploads(mux))))
}

// main opens the database and starts the web server.
func main() {
	var err error
	db, err = openDB("expenses.db")
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()

	log.Println("Server running on http://" + listenAddress)
	log.Fatal(http.ListenAndServe(listenAddress, newHandler()))
}
