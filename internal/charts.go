package internal

import (
	"cmp"
	"fmt"
	"math"
	"slices"
)

const (
	// Colors get hard to tell apart beyond this many lines.
	maxTrendLines = 8
	// Vertical positions in the chart, in pixels. Horizontal ones are percentages, so
	// the chart fits any screen without shrinking its text.
	chartTop    = 10.0
	chartBottom = 180.0
)

// HistoryMonth is one month of the spending chart. Recorded is false if the month
// has no monthly_budget row, and HasBudget distinguishes a saved zero from an unset budget.
// BudgetY is in pixels, and
// SpentPath, SurplusPath and OverPath are SVG paths, empty when there is nothing
// to draw.
type HistoryMonth struct {
	MonthSlot
	Recorded    bool
	HasBudget   bool
	Budget      Money
	Spent       Money
	Surplus     Money
	Deficit     Money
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
	Spent    []Money
	Total    Money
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

// loadHistory returns the months in slots with their saved amounts. The error is
// non-nil if the query fails.
func (app *App) loadHistory(slots []MonthSlot) ([]HistoryMonth, error) {
	months := make([]HistoryMonth, len(slots))
	indexByMonth := map[string]int{}
	for i := range months {
		months[i].MonthSlot = slots[i]
		indexByMonth[months[i].Start.Format("2006-01")] = i
	}

	rows, err := app.db.Query("SELECT month, has_budget, amount_cents, spent_cents, surplus_cents, deficit_cents FROM monthly_budget WHERE month BETWEEN ? AND ?",
		months[0].Start.Format("2006-01"), months[len(months)-1].Start.Format("2006-01"))
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	for rows.Next() {
		var month string
		var m HistoryMonth
		if err := rows.Scan(&month, &m.HasBudget, &m.Budget, &m.Spent, &m.Surplus, &m.Deficit); err != nil {
			return nil, err
		}
		if i, ok := indexByMonth[month]; ok {
			m.MonthSlot = slots[i]
			m.Recorded = true
			months[i] = m
		}
	}
	return months, rows.Err()
}

// newHistoryChart returns a chart of months with every bar, budget line and
// gridline positioned on a scale that fits the largest budget or total.
func newHistoryChart(months []HistoryMonth) HistoryChart {
	chart := HistoryChart{Months: months}
	var largest Money
	for _, m := range months {
		if m.HasBudget {
			// Even a zero budget with no spending needs a visible baseline and table row.
			largest = max(largest, 100)
		}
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
		if m.HasBudget && m.Spent > m.Budget {
			if m.Budget > 0 {
				m.SpentPath = barPath(chartBottom, m.BudgetY, false)
			}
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
func (app *App) loadCategoryTrends(slots []MonthSlot) ([]CategoryTrend, int, error) {
	indexByMonth := map[string]int{}
	for i, slot := range slots {
		indexByMonth[slot.Start.Format("2006-01")] = i
	}

	rows, err := app.db.Query(`SELECT c.id, c.name, COALESCE(substr(e.timestamp, 1, 7), '') AS month, COALESCE(SUM(e.amount_cents), 0)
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
		var spent Money
		if err := rows.Scan(&id, &name, &month, &spent); err != nil {
			return nil, 0, err
		}
		if len(trends) == 0 || id != lastID {
			trends = append(trends, CategoryTrend{Name: name, Spent: make([]Money, len(slots))})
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
		trend.Spent[i] = spent
		trend.Total += trend.Spent[i]
	}
	return trends, first, rows.Err()
}

// limitTrends colors trends and returns those with any spending. If there are more
// than maxTrendLines, the smallest are combined into a single gray one at the end.
func limitTrends(trends []CategoryTrend) []CategoryTrend {
	var active []int
	for i, trend := range trends {
		if trend.Total > 0 {
			active = append(active, i)
		}
	}

	var grouped []int
	if len(active) > maxTrendLines {
		slices.SortStableFunc(active, func(a, b int) int {
			return cmp.Compare(trends[b].Total, trends[a].Total)
		})
		active, grouped = active[:maxTrendLines-1], active[maxTrendLines-1:]
		slices.Sort(active)
	}

	var shown []CategoryTrend
	for _, i := range active {
		trend := trends[i]
		// Reserve colors for inactive categories only when the palette fits every category.
		trend.Color = i
		if len(trends) > maxTrendLines {
			trend.Color = len(shown)
		}
		shown = append(shown, trend)
	}
	if len(grouped) > 0 {
		others := CategoryTrend{Name: "All other categories", Color: maxTrendLines, Spent: make([]Money, len(trends[0].Spent))}
		for _, i := range grouped {
			others.Total += trends[i].Total
			for month, spent := range trends[i].Spent {
				others.Spent[month] += spent
			}
		}
		shown = append(shown, others)
	}
	return shown
}

// newTrendChart returns a chart of trends over the months in slots, with every line
// starting at the month with index first.
func newTrendChart(slots []MonthSlot, trends []CategoryTrend, first int) TrendChart {
	chart := TrendChart{Months: slots, First: first, Categories: trends}
	var largest Money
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

// newScale returns dollar gridlines and a function mapping cents to pixel heights
// for a chart with a positive maximum of largest cents.
func newScale(largest Money) ([]ChartTick, func(Money) float64) {
	dollars := float64(largest) / 100
	step := tickStep(dollars)
	tickCount := math.Ceil(dollars / step)
	y := func(amount Money) float64 {
		return chartBottom - float64(amount)/(100*step*tickCount)*(chartBottom-chartTop)
	}
	var ticks []ChartTick
	for i := 0.0; i <= tickCount; i++ {
		ticks = append(ticks, ChartTick{Y: chartBottom - i/tickCount*(chartBottom-chartTop), Label: axisLabel(i * step)})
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
