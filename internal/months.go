package internal

import "time"

const historyMonths = 12

// monthRange returns the first day of the oldest and current months for now.
// UTC preserves local calendar dates when comparing them with zone-free form inputs.
func monthRange(now time.Time) (time.Time, time.Time) {
	current := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	return current.AddDate(0, 1-historyMonths, 0), current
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

// monthSlots returns the historyMonths months ending with the one containing now,
// oldest first, spread evenly across a chart.
func monthSlots(now time.Time) []MonthSlot {
	first, _ := monthRange(now)
	slots := make([]MonthSlot, historyMonths)
	for i := range slots {
		start := first.AddDate(0, i, 0)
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

// dateRange returns the first and last second of the historyMonths months ending with
// the one containing now.
func dateRange(now time.Time) (time.Time, time.Time) {
	first, current := monthRange(now)
	return first, current.AddDate(0, 1, 0).Add(-time.Second)
}

// selectMonth returns the start of the month given as YYYY-MM, or of the current
// month if value is empty. If value is not one of the months offered on the page, it
// returns the current month and false.
func selectMonth(value string) (time.Time, bool) {
	first, current := monthRange(time.Now())
	if value == "" {
		return current, true
	}
	month, err := time.Parse("2006-01", value)
	if err != nil || month.Before(first) || month.After(current) {
		return current, false
	}
	return month, true
}

// homeURL returns the address of the home page showing the month given as YYYY-MM,
// or the current one if that month cannot be viewed.
func homeURL(month string) string {
	start, _ := selectMonth(month)
	return "/?month=" + start.Format("2006-01")
}
