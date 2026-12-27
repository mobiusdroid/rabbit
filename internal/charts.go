package internal

import (
	"fmt"
	"math"
	"slices"
)

const (
	// Vertical positions in the chart, in pixels. Horizontal ones are percentages, so
	// the chart fits any screen without shrinking its text.
	chartTop    = 10.0
	chartBottom = 180.0
)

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

// TrendChart is the spending by category chart. First is the index of the month
// where the lines start. Ticks is empty if there is nothing to plot.
type TrendChart struct {
	Months     []MonthSlot
	First      int
	Categories []CategoryTrend
	Ticks      []ChartTick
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
