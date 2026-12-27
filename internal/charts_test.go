package internal

import (
	"testing"
	"time"
)

// TestNewHistoryChart checks which marks are drawn and that they share one scale.
func TestNewHistoryChart(t *testing.T) {
	chart := newHistoryChart([]HistoryMonth{
		{},
		{HasBudget: true, Budget: 10000, Spent: 5000},
		{HasBudget: true, Budget: 25000, Spent: 50000},
		{Spent: 2000},
		{HasBudget: true, Budget: 10000},
		{HasBudget: true, Budget: 10000, Spent: 10000},
	})
	if n := len(chart.Ticks); n != 6 || chart.Ticks[5].Label != "$500" || chart.Ticks[5].Y != chartTop || chart.Ticks[0].Y != chartBottom {
		t.Errorf("got ticks %v, want $0 to $500 over the full height", chart.Ticks)
	}
	for i, want := range []struct{ spent, surplus, over bool }{
		{false, false, false}, {true, true, false}, {true, false, true}, {true, false, false}, {false, true, false}, {true, false, false},
	} {
		m := chart.Months[i]
		if (m.SpentPath != "") != want.spent || (m.SurplusPath != "") != want.surplus || (m.OverPath != "") != want.over {
			t.Errorf("month %d: got paths %q, %q and %q", i, m.SpentPath, m.SurplusPath, m.OverPath)
		}
	}
	if want := (chartTop + chartBottom) / 2; chart.Months[2].BudgetY != want {
		t.Errorf("got budget line at %v, want %v", chart.Months[2].BudgetY, want)
	}
	if empty := newHistoryChart(make([]HistoryMonth, 12)); len(empty.Ticks) != 0 {
		t.Errorf("got ticks %v for an empty chart, want none", empty.Ticks)
	}
}

// TestNewTrendChart checks lines start at the first recorded month and end in a dot.
func TestNewTrendChart(t *testing.T) {
	slots := monthSlots(time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC))
	spent := make([]Money, 12)
	spent[10] = 500
	for first, want := range map[int]int{9: 2, 11: 0} {
		chart := newTrendChart(slots, []CategoryTrend{{Spent: spent}}, first)
		line := chart.Categories[0]
		if len(line.Segments) != want || line.EndY != chartBottom || line.EndX < 95 {
			t.Errorf("first month %d: got %+v, want %d segments ending at 0 in the last month", first, line, want)
		}
		if want > 0 && (line.Segments[0].Y2 != chartTop || line.Segments[1].X1 != line.Segments[0].X2) {
			t.Errorf("got segments %+v, want them joined at the top", line.Segments)
		}
	}
	if empty := newTrendChart(slots, nil, 12); len(empty.Ticks) != 0 {
		t.Errorf("got ticks %v for an empty chart, want none", empty.Ticks)
	}
}

// TestAxis checks the gridline spacing and labels from small to the largest amounts.
func TestAxis(t *testing.T) {
	for largest, want := range map[float64]string{
		0.3: "$1", 844.27: "$200", 5000: "$1000", 60000: "$20K", float64(maxAmount) / 100: "$20M",
	} {
		if got := axisLabel(tickStep(largest)); got != want {
			t.Errorf("largest %v: got step %s, want %s", largest, got, want)
		}
	}
}
