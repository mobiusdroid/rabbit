package internal

// HistoryMonth is one month of the spending chart. Recorded includes months
// emptied by edits. HasBudget distinguishes a saved zero from an unset budget.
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

// loadHistory combines budgets from db with spending across all ungrouped
// trends for slots. It returns one balance per slot or a query error.
func loadHistory(db dbReader, slots []MonthSlot, trends []CategoryTrend) ([]HistoryMonth, error) {
	months := make([]HistoryMonth, len(slots))
	indexByMonth := map[string]int{}
	for i, slot := range slots {
		indexByMonth[slot.Start.Format("2006-01")] = i
		m := &months[i]
		m.MonthSlot = slot
		for _, trend := range trends {
			m.Spent += trend.Spent[i]
		}
		m.Recorded = m.Spent > 0
	}

	rows, err := db.Query("SELECT month, has_budget, amount_cents FROM monthly_budget WHERE month BETWEEN ? AND ?",
		months[0].Start.Format("2006-01"), months[len(months)-1].Start.Format("2006-01"))
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	for rows.Next() {
		var month string
		var set bool
		var budget Money
		if err := rows.Scan(&month, &set, &budget); err != nil {
			return nil, err
		}
		if i, ok := indexByMonth[month]; ok {
			m := &months[i]
			m.Recorded, m.HasBudget, m.Budget = true, set, budget
			if set {
				m.Surplus = max(budget-m.Spent, 0)
				m.Deficit = max(m.Spent-budget, 0)
			}
		}
	}
	return months, rows.Err()
}
