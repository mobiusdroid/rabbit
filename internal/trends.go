package internal

import (
	"cmp"
	"slices"
)

// Colors get hard to tell apart beyond this many lines.
const maxTrendLines = 8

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

// loadCategoryTrends queries db for what was spent in each month of slots for every
// category, oldest category first, and the index of the first month since expenses
// were first recorded, or len(slots) if there are none. The error is non-nil if the
// query fails.
func loadCategoryTrends(db dbReader, slots []MonthSlot) ([]CategoryTrend, int, error) {
	indexByMonth := map[string]int{}
	for i, slot := range slots {
		indexByMonth[slot.Start.Format("2006-01")] = i
	}

	rows, err := db.Query(`SELECT c.id, c.name, COALESCE(substr(e.timestamp, 1, 7), '') AS month, COALESCE(SUM(e.amount_cents), 0)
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
