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

// loadBudget returns the budget for month, given as YYYY-MM. The result is
// invalid if the month has no explicit budget, and the error is non-nil only if the query fails.
func (app *App) loadBudget(month string) (sql.NullFloat64, error) {
	var budget sql.NullFloat64
	err := app.db.QueryRow("SELECT amount FROM monthly_budget WHERE month = ? AND has_budget", month).Scan(&budget)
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
	if msg := validateAmount(form.Amount); msg != "" {
		form.Errors["amount"] = msg
		app.renderHome(w, http.StatusUnprocessableEntity, HomePage{Month: month, BudgetForm: form})
		return
	}

	err := app.execAndUpdateBalances(nil, value, `INSERT INTO monthly_budget (month, amount) VALUES (?, ?)
		ON CONFLICT (month) DO UPDATE SET amount = excluded.amount, has_budget = 1`,
		value, form.Amount)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	http.Redirect(w, r, homeURL(value), http.StatusSeeOther)
}
