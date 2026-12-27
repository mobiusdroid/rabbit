package internal

import (
	"database/sql"
	"errors"
	"net/http"
	"strings"
)

// BudgetForm holds a submitted monthly budget and any validation errors.
type BudgetForm struct {
	Amount string
	Errors FormErrors
}

// loadBudget queries db for the budget for month, given as YYYY-MM. The result is
// invalid if the month has no explicit budget, and the error is non-nil only if the query fails.
func loadBudget(db dbReader, month string) (sql.Null[Money], error) {
	var budget sql.Null[Money]
	err := db.QueryRow("SELECT amount_cents FROM monthly_budget WHERE month = ? AND has_budget", month).Scan(&budget)
	if errors.Is(err, sql.ErrNoRows) {
		return budget, nil
	}
	return budget, err
}

// setBudgetHandler saves the submitted amount from r as the budget of the
// submitted month, replacing any earlier one, and redirects home through w. An
// invalid amount redisplays the form with errors instead, and a month that cannot
// be viewed is answered with status 400.
func (app *App) setBudgetHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	if !parsePostForm(w, r) {
		return
	}

	// Falling back to the current month here would overwrite the wrong budget.
	value := r.PostFormValue("month")
	month, ok := selectMonth(value)
	if value == "" || !ok {
		http.Error(w, "Choose one of the last 12 months", http.StatusBadRequest)
		return
	}

	form := BudgetForm{Amount: strings.TrimSpace(r.PostFormValue("amount")), Errors: FormErrors{}}
	amount, msg := parseAmount(form.Amount)
	if msg != "" {
		form.Errors["amount"] = msg
		app.renderHome(w, r, http.StatusUnprocessableEntity, HomePage{Month: month, BudgetForm: form})
		return
	}

	err := app.execAndUpdateBalances(nil, value, `INSERT INTO monthly_budget (month, amount_cents) VALUES (?, ?)
		ON CONFLICT (month) DO UPDATE SET amount_cents = excluded.amount_cents, has_budget = 1`,
		value, amount)
	if err != nil {
		serverError(w, "save budget", err)
		return
	}

	http.Redirect(w, r, homeURL(value), http.StatusSeeOther)
}
