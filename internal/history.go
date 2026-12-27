package internal

// HistoryMonth is one month of the spending chart. Recorded is false if the month
// has no monthly_budget row, and HasBudget distinguishes a saved zero from an unset budget.
// BudgetY is in pixels. The SVG paths are empty when there is nothing to draw.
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

// loadHistory queries db for the months in slots with their saved amounts. The error is
// non-nil if the query fails.
func loadHistory(db dbReader, slots []MonthSlot) ([]HistoryMonth, error) {
	months := make([]HistoryMonth, len(slots))
	indexByMonth := map[string]int{}
	for i := range months {
		months[i].MonthSlot = slots[i]
		indexByMonth[months[i].Start.Format("2006-01")] = i
	}

	rows, err := db.Query("SELECT month, has_budget, amount_cents, spent_cents, surplus_cents, deficit_cents FROM monthly_budget WHERE month BETWEEN ? AND ?",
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
