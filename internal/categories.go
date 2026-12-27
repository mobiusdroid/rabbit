package internal

import (
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"strings"
)

var errDefaultCategory = errors.New("the default category cannot be deleted")

// Category is an expense category. Items and Total cover the viewed month only,
// while ItemCount covers every month. IsDefault marks the one category that cannot
// be deleted.
type Category struct {
	ID          int
	Name        string
	Description string
	HexColor    string
	Slug        string
	IsDefault   bool
	ItemCount   int
	Items       []ExpenseItem
	Total       Money
}

// CategoryForm holds a submitted category and any validation errors. ID is the
// category being edited, or 0 when adding a new one.
type CategoryForm struct {
	ID          int
	Name        string
	Description string
	Errors      FormErrors
}

// newCategoryForm reads a category from the parsed form of r and returns it
// with any validation errors.
func newCategoryForm(r *http.Request) CategoryForm {
	form := CategoryForm{
		Name:        strings.TrimSpace(r.PostFormValue("name")),
		Description: strings.TrimSpace(r.PostFormValue("description")),
		Errors:      FormErrors{},
	}
	validateText(form.Errors, "name", form.Name, maxNameLength, true)
	validateText(form.Errors, "description", form.Description, maxDescriptionLength, false)
	return form
}

// loadCategoryForm returns a form filled in from db for category id. The error
// is sql.ErrNoRows if there is no such category, or any other query failure.
func loadCategoryForm(db dbReader, id int) (CategoryForm, error) {
	form := CategoryForm{ID: id}
	err := db.QueryRow("SELECT name, COALESCE(description, '') FROM categories WHERE id = ?", id).
		Scan(&form.Name, &form.Description)
	return form, err
}

// addCategoryHandler saves the category submitted in r and redirects home
// through w. Invalid input redisplays the form with errors instead.
func (app *App) addCategoryHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	if !parsePostForm(w, r) {
		return
	}
	month, _ := selectMonth(r.FormValue("month"))

	form := newCategoryForm(r)
	if len(form.Errors) == 0 {
		_, err := app.db.Exec("INSERT INTO categories (name, description) VALUES (?, ?)", form.Name, form.Description)
		if isUniqueViolation(err) {
			form.Errors["name"] = "A category with this name already exists."
		} else if err != nil {
			serverError(w, "add category", err)
			return
		}
	}
	if len(form.Errors) > 0 {
		app.renderHome(w, r, http.StatusUnprocessableEntity, HomePage{Month: month, CategoryForm: form})
		return
	}

	http.Redirect(w, r, homeURL(r.FormValue("month")), http.StatusSeeOther)
}

// editCategoryHandler edits the category whose ID is given in r. A GET writes the
// home page to w with the category's heading as a form, and a POST saves the
// submitted changes and redirects home. Invalid input redisplays the form with
// errors, a non-numeric ID gets status 400, and an unknown one 404.
func (app *App) editCategoryHandler(w http.ResponseWriter, r *http.Request) {
	if !parsePostForm(w, r) {
		return
	}
	month, _ := selectMonth(r.FormValue("month"))
	id, err := strconv.Atoi(r.FormValue("id"))
	if err != nil {
		http.Error(w, "Invalid category", http.StatusBadRequest)
		return
	}

	if r.Method != http.MethodPost {
		if id == 0 {
			http.Error(w, "Category not found", http.StatusNotFound)
			return
		}
		app.renderHome(w, r, http.StatusOK, HomePage{Month: month, CategoryEditForm: CategoryForm{ID: id}})
		return
	}
	_, err = loadCategoryForm(app.db, id)
	if errors.Is(err, sql.ErrNoRows) {
		http.Error(w, "Category not found", http.StatusNotFound)
		return
	} else if err != nil {
		serverError(w, "load category", err)
		return
	}

	form := newCategoryForm(r)
	form.ID = id
	if len(form.Errors) == 0 {
		// A concurrent deletion can invalidate the lookup that populated the form.
		err := app.db.QueryRow("UPDATE categories SET name = ?, description = ? WHERE id = ? RETURNING id",
			form.Name, form.Description, id).Scan(&form.ID)
		if errors.Is(err, sql.ErrNoRows) {
			http.Error(w, "Category not found", http.StatusNotFound)
			return
		}
		if isUniqueViolation(err) {
			form.Errors["name"] = "A category with this name already exists."
		} else if err != nil {
			serverError(w, "edit category", err)
			return
		}
	}
	if len(form.Errors) > 0 {
		app.renderHome(w, r, http.StatusUnprocessableEntity, HomePage{Month: month, CategoryEditForm: form})
		return
	}

	http.Redirect(w, r, homeURL(r.FormValue("month")), http.StatusSeeOther)
}

// deleteCategory moves every expense item of category id to the default category
// and deletes the category. If either step fails, neither is saved. The error is
// errDefaultCategory if id is the default category, or any query failure.
func (app *App) deleteCategory(id int) error {
	tx, err := app.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var defaultID int
	if err := tx.QueryRow("SELECT id FROM categories WHERE slug = ?", defaultCategorySlug).Scan(&defaultID); err != nil {
		return err
	}
	if id == defaultID {
		return errDefaultCategory
	}
	if _, err := tx.Exec("UPDATE expense_items SET category_id = ? WHERE category_id = ?", defaultID, id); err != nil {
		return err
	}
	if _, err := tx.Exec("DELETE FROM categories WHERE id = ?", id); err != nil {
		return err
	}
	return tx.Commit()
}

// deleteCategoryHandler deletes the category whose ID is submitted in r, keeping
// its expense items, and redirects home through w. A non-numeric ID or that of the
// default category is answered with status 400.
func (app *App) deleteCategoryHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	if !parsePostForm(w, r) {
		return
	}

	id, err := strconv.Atoi(r.PostFormValue("id"))
	if err != nil {
		http.Error(w, "Invalid category", http.StatusBadRequest)
		return
	}

	if err := app.deleteCategory(id); errors.Is(err, errDefaultCategory) {
		http.Error(w, "The default category cannot be deleted", http.StatusBadRequest)
		return
	} else if err != nil {
		serverError(w, "delete category", err)
		return
	}

	http.Redirect(w, r, homeURL(r.FormValue("month")), http.StatusSeeOther)
}
