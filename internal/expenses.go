package internal

import (
	"database/sql"
	"errors"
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
	Amount      Money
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
// it with the amount in cents and any validation errors. The error is non-nil only if the category
// lookup fails.
func (app *App) newExpenseForm(r *http.Request) (ExpenseForm, Money, error) {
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
	amount, msg := parseAmount(form.Amount)
	if msg != "" {
		form.Errors["amount"] = msg
	}

	id, err := strconv.Atoi(r.PostFormValue("category_id"))
	if err != nil {
		form.Errors["category_id"] = "Choose a category."
		return form, amount, nil
	}
	form.CategoryID = id

	// Report a missing category alongside any other field errors before attempting a write.
	var exists bool
	if err := app.db.QueryRow("SELECT EXISTS(SELECT 1 FROM categories WHERE id = ?)", id).Scan(&exists); err != nil {
		return form, 0, err
	}
	if !exists {
		form.Errors["category_id"] = "Choose an existing category."
	}
	return form, amount, nil
}

// loadExpenseForm returns a form filled in from db for expense item id. The
// error is sql.ErrNoRows if there is no such item, or any other query failure.
func loadExpenseForm(db dbReader, id int) (ExpenseForm, error) {
	form := ExpenseForm{ID: id}
	var amount Money
	err := db.QueryRow(`SELECT name, COALESCE(description, ''), timestamp, amount_cents, COALESCE(category_id, 0)
		FROM expense_items WHERE id = ?`, id).
		Scan(&form.Name, &form.Description, &form.Timestamp, &amount, &form.CategoryID)
	if err != nil {
		return form, err
	}

	// The driver returns RFC 3339, which datetime-local inputs show as blank.
	if t, err := time.Parse(time.RFC3339, form.Timestamp); err == nil {
		form.Timestamp = strings.TrimSuffix(t.Format(localSecond), ":00")
	}
	form.Amount = formatAmount(amount)
	return form, nil
}

// addExpenseItemHandler saves the expense item submitted in r and redirects
// through w to the month it is dated in, so the new item is visible. Invalid input
// redisplays the form with errors instead.
func (app *App) addExpenseItemHandler(w http.ResponseWriter, r *http.Request) {
	if !parsePostForm(w, r) {
		return
	}
	app.saveExpense(w, r, 0)
}

// editExpenseItemHandler edits the expense item whose ID is given in r. A GET
// writes the home page to w with the item's row as a form, and a POST saves the
// submitted changes and redirects home. Invalid input redisplays the form with
// errors, a non-numeric ID gets status 400, and an unknown one 404.
func (app *App) editExpenseItemHandler(w http.ResponseWriter, r *http.Request) {
	id := parseEditForm(w, r, "Expense item")
	if id == 0 {
		return
	}
	if r.Method != http.MethodPost {
		month, _ := selectMonth(r.FormValue("month"))
		app.renderHome(w, r, http.StatusOK, HomePage{Month: month, EditForm: ExpenseForm{ID: id}})
		return
	}
	app.saveExpense(w, r, id)
}

// saveExpense validates the parsed form in r and writes a redirect or errors to w.
// An ID of zero creates an expense. Other IDs update the existing expense.
func (app *App) saveExpense(w http.ResponseWriter, r *http.Request, id int) {
	form, amount, err := app.newExpenseForm(r)
	if err != nil {
		serverError(w, "validate expense", err)
		return
	}
	form.ID = id
	if len(form.Errors) == 0 {
		err = app.writeExpense(form, amount, r.PostFormValue("submission_id"))
		switch {
		case err == nil:
			month := r.FormValue("month")
			if id == 0 {
				month = form.Timestamp[:len("2006-01")]
			}
			http.Redirect(w, r, homeURL(month), http.StatusSeeOther)
			return
		case errors.Is(err, sql.ErrNoRows):
			http.Error(w, "Expense item not found", http.StatusNotFound)
			return
		case id == 0 && isUniqueViolation(err):
			form.Errors["submission_id"] = "This form was already used. Check your expenses before saving another copy."
		case isForeignKeyViolation(err):
			form.Errors["category_id"] = "Choose an existing category."
		default:
			serverError(w, "save expense", err)
			return
		}
	}

	month, _ := selectMonth(r.FormValue("month"))
	page := HomePage{Month: month}
	if id == 0 {
		page.ExpenseForm = form
	} else {
		page.EditForm = form
	}
	app.renderHome(w, r, http.StatusUnprocessableEntity, page)
}

// writeExpense saves form with its validated amount and records the destination
// month atomically. submissionID deduplicates inserts. A missing edit returns
// sql.ErrNoRows. Other database failures roll back both changes.
func (app *App) writeExpense(form ExpenseForm, amount Money, submissionID string) error {
	tx, err := app.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if form.ID == 0 {
		// Older forms have no submission ID. NULL lets them save independently.
		_, err = tx.Exec(`INSERT INTO expense_items (name, description, timestamp, amount_cents, category_id, submission_id)
			VALUES (?, ?, ?, ?, ?, NULLIF(?, ''))`,
			form.Name, form.Description, form.Timestamp, amount, form.CategoryID, submissionID)
	} else {
		err = tx.QueryRow(`UPDATE expense_items SET name = ?, description = ?, timestamp = ?, amount_cents = ?, category_id = ?
			WHERE id = ? RETURNING id`, form.Name, form.Description, form.Timestamp, amount, form.CategoryID, form.ID).Scan(&form.ID)
	}
	if err != nil {
		return err
	}
	// Keep the month in history even after its last expense moves or is deleted.
	if _, err := tx.Exec(`INSERT INTO monthly_budget (month, amount_cents, has_budget)
		SELECT ?1, 0, 0 WHERE NOT EXISTS (SELECT 1 FROM monthly_budget WHERE month = ?1)`, form.Timestamp[:len("2006-01")]); err != nil {
		return err
	}
	return tx.Commit()
}

// deleteExpenseItemHandler deletes the expense item whose ID is submitted in r
// and redirects home through w. A non-numeric ID is answered with status 400.
func (app *App) deleteExpenseItemHandler(w http.ResponseWriter, r *http.Request) {
	if !parsePostForm(w, r) {
		return
	}

	id, err := strconv.Atoi(r.PostFormValue("id"))
	if err != nil {
		http.Error(w, "Invalid expense item", http.StatusBadRequest)
		return
	}

	// A missing row is not an error: a double click or stale tab already got its wish.
	if _, err := app.db.Exec("DELETE FROM expense_items WHERE id = ?", id); err != nil {
		serverError(w, "delete expense", err)
		return
	}

	http.Redirect(w, r, homeURL(r.FormValue("month")), http.StatusSeeOther)
}
