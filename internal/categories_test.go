package internal

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
)

// TestAddCategory checks which categories are saved and which are rejected.
func TestAddCategory(t *testing.T) {
	for name, tc := range map[string]struct {
		name, description, wantError string
	}{
		"valid":            {"Travel", "", ""},
		"longest name":     {strings.Repeat("é", 100), "", ""},
		"blank name":       {"   ", "", "This field is required."},
		"long name":        {strings.Repeat("a", 101), "", "Use 100 characters or fewer."},
		"long description": {"Travel", strings.Repeat("a", 501), "Use 500 characters or fewer."},
		"invalid UTF-8":    {"\xff", "", "This contains invalid characters."},
		"duplicate":        {" Food ", "", "A category with this name already exists."},
	} {
		t.Run(name, func(t *testing.T) {
			setupDB(t)
			w := post(addCategoryHandler, url.Values{"name": {tc.name}, "description": {tc.description}})
			wantStatus, wantRows := http.StatusSeeOther, 3
			if tc.wantError != "" {
				wantStatus, wantRows = http.StatusUnprocessableEntity, 2
			}
			if w.Code != wantStatus || !strings.Contains(w.Body.String(), tc.wantError) {
				t.Errorf("got status %d, want %d with %q", w.Code, wantStatus, tc.wantError)
			}
			if n := countRows(t, "categories"); n != wantRows {
				t.Errorf("got %d categories, want %d", n, wantRows)
			}
		})
	}
}

// TestEditCategoryFormIsFilledIn checks the edit page shows the saved values.
func TestEditCategoryFormIsFilledIn(t *testing.T) {
	setupDB(t)
	for id, wantStatus := range map[string]int{"2": http.StatusOK, "999": http.StatusNotFound, "x": http.StatusBadRequest} {
		w := httptest.NewRecorder()
		editCategoryHandler(w, httptest.NewRequest(http.MethodGet, "/edit-category?id="+id, nil))
		if w.Code != wantStatus {
			t.Errorf("id %s: got status %d, want %d", id, w.Code, wantStatus)
		}
		if shown := strings.Contains(w.Body.String(), `id="edit-category-form"`) && strings.Contains(w.Body.String(), `value="Food"`); shown != (id == "2") {
			t.Errorf("id %s: got form shown %v", id, shown)
		}
	}
}

// TestEditCategory checks which edits are saved and which are rejected.
func TestEditCategory(t *testing.T) {
	for name, tc := range map[string]struct {
		id, name, wantName string
		wantStatus         int
		wantError          string
	}{
		"renamed":        {"2", "Meals", "Meals", http.StatusSeeOther, ""},
		"same name":      {"2", "Food", "Food", http.StatusSeeOther, ""},
		"blank name":     {"2", " ", "Food", http.StatusUnprocessableEntity, "This field is required."},
		"name taken":     {"2", "Uncategorized", "Food", http.StatusUnprocessableEntity, "A category with this name already exists."},
		"unknown ID":     {"999", "Meals", "Food", http.StatusNotFound, ""},
		"non-numeric ID": {"x", "Meals", "Food", http.StatusBadRequest, ""},
	} {
		t.Run(name, func(t *testing.T) {
			setupDB(t)
			w := post(editCategoryHandler, url.Values{"id": {tc.id}, "name": {tc.name}, "description": {"Eating"}})
			if w.Code != tc.wantStatus || !strings.Contains(w.Body.String(), tc.wantError) {
				t.Errorf("got status %d, want %d with %q", w.Code, tc.wantStatus, tc.wantError)
			}
			want := CategoryForm{ID: 2, Name: tc.wantName}
			if tc.wantStatus == http.StatusSeeOther {
				want.Description = "Eating"
			}
			if got, err := loadCategoryForm(2); err != nil || !reflect.DeepEqual(got, want) {
				t.Errorf("got %+v, %v, want %+v", got, err, want)
			}
		})
	}
}

// TestDeleteCategory checks expenses from every month move to the default category,
// even after it is renamed, and that balances do not change.
func TestDeleteCategory(t *testing.T) {
	setupDB(t)
	post(editCategoryHandler, url.Values{"id": {"1"}, "name": {"Other"}})
	for _, month := range []string{currentMonth(), earlierMonth()} {
		post(setBudgetHandler, url.Values{"month": {month}, "amount": {"0"}})
		post(addExpenseItemHandler, url.Values{
			"name": {"Lunch"}, "timestamp": {month + "-01T00:00"}, "amount": {"5"}, "category_id": {"2"},
		})
	}
	if want := "Move 2 expenses from all months to &quot;Other&quot; and delete &quot;Food&quot;?"; !strings.Contains(getHome(), want) {
		t.Errorf("page is missing %s", want)
	}

	if w := post(deleteCategoryHandler, url.Values{"id": {"2"}}); w.Code != http.StatusSeeOther {
		t.Errorf("got status %d, want %d", w.Code, http.StatusSeeOther)
	}
	if n := countRows(t, "categories"); n != 1 {
		t.Errorf("got %d categories, want 1", n)
	}
	if n := countRows(t, "expense_items WHERE category_id = 1"); n != 2 {
		t.Errorf("got %d expenses in the default category, want 2", n)
	}
	checkBalance(t, "delete category", currentMonth(), 0, 5)
	checkBalance(t, "delete category", earlierMonth(), 0, 5)
}

// TestDeleteCategoryIsRefused checks requests that must not delete anything.
func TestDeleteCategoryIsRefused(t *testing.T) {
	for id, wantStatus := range map[string]int{
		"1": http.StatusBadRequest, "x": http.StatusBadRequest, "": http.StatusBadRequest, "999": http.StatusSeeOther,
	} {
		setupDB(t)
		if w := post(deleteCategoryHandler, url.Values{"id": {id}}); w.Code != wantStatus {
			t.Errorf("id %q: got status %d, want %d", id, w.Code, wantStatus)
		}
		deleteCategoryHandler(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/delete-category?id=2", nil))
		if n := countRows(t, "categories"); n != 2 {
			t.Errorf("id %q: got %d categories, want 2", id, n)
		}
	}
	if n := strings.Count(getHome(), `action="/delete-category"`); n != 1 {
		t.Errorf("got %d delete buttons, want 1, for Food only", n)
	}
}
