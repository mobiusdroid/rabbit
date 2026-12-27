package internal

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// ExpenseItem is a single saved expense belonging to the category CategoryID.
type ExpenseItem struct {
	ID          int
	Name        string
	Description string
	Timestamp   string
	Amount      float64
	CategoryID  int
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

// newExpenseForm reads an expense item from the parsed form of r and returns
// it with any validation errors. The error is non-nil only if the category
// lookup fails.
func (app *App) newExpenseForm(r *http.Request) (ExpenseForm, error) {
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

	// Report a missing category alongside any other field errors before attempting a write.
	var exists bool
	if err := app.db.QueryRow("SELECT EXISTS(SELECT 1 FROM categories WHERE id = ?)", id).Scan(&exists); err != nil {
		return form, err
	}
	if !exists {
		form.Errors["category_id"] = "Choose an existing category."
	}
	return form, nil
}

// loadExpenseForm returns a form filled in with the saved expense item id. The
// error is sql.ErrNoRows if there is no such item, or any other query failure.
func (app *App) loadExpenseForm(id int) (ExpenseForm, error) {
	form := ExpenseForm{ID: id}
	var amount float64
	err := app.db.QueryRow(`SELECT name, COALESCE(description, ''), timestamp, amount, COALESCE(category_id, 0)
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

// addExpenseItemHandler saves the expense item submitted in r and redirects
// through w to the month it is dated in, so the new item is visible. Invalid input
// redisplays the form with errors instead.
func (app *App) addExpenseItemHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	if !parsePostForm(w, r) {
		return
	}
	month, _ := selectMonth(r.FormValue("month"))

	form, err := app.newExpenseForm(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if len(form.Errors) == 0 {
		err = app.execAndUpdateBalances(nil, form.Timestamp[:len("2006-01")],
			"INSERT INTO expense_items (name, description, timestamp, amount, category_id) VALUES (?, ?, ?, ?, ?)",
			form.Name, form.Description, form.Timestamp, form.Amount, form.CategoryID)
		if isForeignKeyViolation(err) {
			form.Errors["category_id"] = "Choose an existing category."
		} else if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	}
	if len(form.Errors) > 0 {
		app.renderHome(w, http.StatusUnprocessableEntity, HomePage{Month: month, ExpenseForm: form})
		return
	}

	http.Redirect(w, r, homeURL(form.Timestamp[:len("2006-01")]), http.StatusSeeOther)
}

// editExpenseItemHandler edits the expense item whose ID is given in r. A GET
// writes the home page to w with the item's row as a form, and a POST saves the
// submitted changes and redirects home. Invalid input redisplays the form with
// errors, a non-numeric ID gets status 400, and an unknown one 404.
func (app *App) editExpenseItemHandler(w http.ResponseWriter, r *http.Request) {
	if !parsePostForm(w, r) {
		return
	}
	month, _ := selectMonth(r.FormValue("month"))
	id, err := strconv.Atoi(r.FormValue("id"))
	if err != nil {
		http.Error(w, "Invalid expense item", http.StatusBadRequest)
		return
	}

	saved, err := app.loadExpenseForm(id)
	if errors.Is(err, sql.ErrNoRows) {
		http.Error(w, "Expense item not found", http.StatusNotFound)
		return
	} else if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if r.Method != http.MethodPost {
		app.renderHome(w, http.StatusOK, HomePage{Month: month, EditForm: saved})
		return
	}

	form, err := app.newExpenseForm(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	form.ID = id
	if len(form.Errors) == 0 {
		err = app.execAndUpdateBalances(&id, form.Timestamp[:len("2006-01")],
			"UPDATE expense_items SET name = ?, description = ?, timestamp = ?, amount = ?, category_id = ? WHERE id = ?",
			form.Name, form.Description, form.Timestamp, form.Amount, form.CategoryID, id)
		if errors.Is(err, sql.ErrNoRows) {
			http.Error(w, "Expense item not found", http.StatusNotFound)
			return
		}
		if isForeignKeyViolation(err) {
			form.Errors["category_id"] = "Choose an existing category."
		} else if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	}
	if len(form.Errors) > 0 {
		app.renderHome(w, http.StatusUnprocessableEntity, HomePage{Month: month, EditForm: form})
		return
	}

	http.Redirect(w, r, homeURL(r.FormValue("month")), http.StatusSeeOther)
}

// deleteExpenseItemHandler deletes the expense item whose ID is submitted in r
// and redirects home through w. A non-numeric ID is answered with status 400.
func (app *App) deleteExpenseItemHandler(w http.ResponseWriter, r *http.Request) {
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
	if err := app.execAndUpdateBalances(&id, "", "DELETE FROM expense_items WHERE id = ?", id); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	http.Redirect(w, r, homeURL(r.FormValue("month")), http.StatusSeeOther)
}
