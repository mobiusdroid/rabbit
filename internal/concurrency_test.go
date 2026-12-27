package internal

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// submission is one independent form POST to the shared router.
type submission struct {
	path   string
	values url.Values
}

// submitTogether starts all forms on handler behind a common barrier and
// returns response statuses in input order, regardless of commit order.
func submitTogether(handler http.Handler, forms ...submission) []int {
	statuses := make([]int, len(forms))
	start := make(chan struct{})
	var ready, done sync.WaitGroup
	ready.Add(len(forms))
	for i, form := range forms {
		done.Go(func() {
			r := httptest.NewRequest(http.MethodPost, "http://localhost"+form.path, strings.NewReader(form.values.Encode()))
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			w := httptest.NewRecorder()
			ready.Done()
			<-start
			handler.ServeHTTP(w, r)
			statuses[i] = w.Code
		})
	}
	ready.Wait()
	close(start)
	done.Wait()
	return statuses
}

// TestConcurrentExpenses checks distinct expenses and a budget submitted to
// the same month all survive, including when an expense creates the month first.
func TestConcurrentExpenses(t *testing.T) {
	app := newTestApp(t)
	month := currentMonth()
	forms := []submission{{"/set-budget", url.Values{"month": {month}, "amount": {"5.00"}}}}
	for i := range 16 {
		forms = append(forms, submission{"/add-expense-item", url.Values{
			"name": {"Lunch " + strconv.Itoa(i)}, "timestamp": {month + "-01T12:00"},
			"amount": {"0.29"}, "category_id": {"2"},
		}})
	}
	for i, status := range submitTogether(app.newHandler(), forms...) {
		if status != http.StatusSeeOther {
			t.Errorf("submission %d (%s): got %d, want 303", i, forms[i].path, status)
		}
	}
	var rows, names, cents int
	if err := app.db.QueryRow("SELECT COUNT(*), COUNT(DISTINCT name), COALESCE(SUM(amount_cents),0) FROM expense_items").Scan(&rows, &names, &cents); err != nil {
		t.Fatal(err)
	}
	if rows != 16 || names != 16 || cents != 464 {
		t.Errorf("got %d rows, %d distinct names, %d cents", rows, names, cents)
	}
	app.checkBalance(t, "simultaneous saves", month, 36, 0)
}

// TestConcurrentMovesAndDeletes checks transactions that read the old month
// before writing keep both months consistent with the surviving expenses.
func TestConcurrentMovesAndDeletes(t *testing.T) {
	app := newTestApp(t)
	source, destination := currentMonth(), earlierMonth()
	for _, month := range []string{source, destination} {
		if w := post(app.setBudgetHandler, url.Values{"month": {month}, "amount": {"1"}}); w.Code != http.StatusSeeOther {
			t.Fatal(w.Code)
		}
	}
	var forms []submission
	for i := 1; i <= 8; i++ {
		values := url.Values{"name": {"Bus"}, "amount": {"1"}, "category_id": {"2"}, "timestamp": {source + "-01T12:00"}}
		if w := post(app.addExpenseItemHandler, values); w.Code != http.StatusSeeOther {
			t.Fatal(w.Code)
		}
		id := strconv.Itoa(i)
		if i%2 == 0 {
			forms = append(forms, submission{"/delete-expense-item", url.Values{"id": {id}}})
			continue
		}
		values.Set("id", id)
		values.Set("timestamp", destination+"-01T12:00")
		values.Set("amount", "0.33")
		forms = append(forms, submission{"/edit-expense-item", values})
	}
	for i, status := range submitTogether(app.newHandler(), forms...) {
		if status != http.StatusSeeOther {
			t.Errorf("submission %d (%s): got %d, want 303", i, forms[i].path, status)
		}
	}
	if n := app.countRows(t, "expense_items"); n != 4 {
		t.Errorf("got %d surviving expenses, want 4", n)
	}
	app.checkBalance(t, "moved or deleted", source, 100, 0)
	app.checkBalance(t, "moved in", destination, 0, 32)
}

// TestConcurrentCategoryCreation checks duplicate names produce one save and
// one field error whichever request reaches SQLite first.
func TestConcurrentCategoryCreation(t *testing.T) {
	app := newTestApp(t)
	form := submission{"/add-category", url.Values{"name": {"Travel"}}}
	status := submitTogether(app.newHandler(), form, form)
	if status[0] == http.StatusUnprocessableEntity {
		status[0], status[1] = status[1], status[0]
	}
	if status[0] != http.StatusSeeOther || status[1] != http.StatusUnprocessableEntity || app.countRows(t, "categories WHERE name='Travel'") != 1 {
		t.Errorf("expected one category and one duplicate error, got statuses %v", status)
	}
}

// TestConcurrentCategoryDeletion checks both serial outcomes of deleting a
// category while a new expense is being submitted against it.
func TestConcurrentCategoryDeletion(t *testing.T) {
	app := newTestApp(t)
	month := currentMonth()
	values := url.Values{"name": {"Lunch"}, "timestamp": {month + "-01T12:00"}, "amount": {"0.29"}, "category_id": {"2"}}
	if w := post(app.addExpenseItemHandler, values); w.Code != http.StatusSeeOther {
		t.Fatal(w.Code)
	}
	status := submitTogether(app.newHandler(),
		submission{"/delete-category", url.Values{"id": {"2"}}},
		submission{"/add-expense-item", values},
	)
	if status[0] != http.StatusSeeOther || app.countRows(t, "categories WHERE id=2") != 0 {
		t.Fatalf("category deletion failed: %v", status)
	}
	want := 1
	switch status[1] {
	case http.StatusSeeOther:
		want++
	case http.StatusUnprocessableEntity:
		// Deletion committed first, so the stale form must be rejected.
	default:
		t.Fatalf("unexpected add status: %d", status[1])
	}
	if app.countRows(t, "expense_items") != want || app.countRows(t, "expense_items WHERE category_id=1") != want {
		t.Errorf("expected %d expenses in the default category", want)
	}
	var spent int
	if err := app.db.QueryRow("SELECT spent_cents FROM monthly_budget WHERE month=?", month).Scan(&spent); err != nil || spent != 29*want {
		t.Errorf("got %d cents, %v, want %d", spent, err, 29*want)
	}
}

// TestCategoryEditAfterDeletion checks an edit cannot report success when
// the row vanishes between the initial form lookup and the update.
func TestCategoryEditAfterDeletion(t *testing.T) {
	app := newTestApp(t)
	// Force a zero-row update without depending on which goroutine SQLite schedules first.
	if _, err := app.db.Exec(`CREATE TRIGGER remove_before_edit BEFORE UPDATE ON categories
		BEGIN DELETE FROM categories WHERE id=OLD.id; SELECT RAISE(IGNORE); END`); err != nil {
		t.Fatal(err)
	}
	w := post(app.editCategoryHandler, url.Values{"id": {"2"}, "name": {"Meals"}})
	if w.Code != http.StatusNotFound || app.countRows(t, "categories WHERE id=2") != 0 {
		t.Errorf("expected 404 after deletion, got %d", w.Code)
	}
}

// TestConcurrentExpenseEdits checks that two moves of the same expense leave
// spending only in the month of the last committed edit.
func TestConcurrentExpenseEdits(t *testing.T) {
	app := newTestApp(t)
	months := []string{currentMonth(), earlierMonth(), monthSlots(time.Now())[4].Start.Format("2006-01")}
	var forms []submission
	for i, month := range months {
		values := url.Values{"name": {"Fare"}, "timestamp": {month + "-01T12:00"}, "category_id": {"2"}, "amount": {strconv.Itoa(i + 1)}}
		if i == 0 {
			if w := post(app.addExpenseItemHandler, values); w.Code != http.StatusSeeOther {
				t.Fatal(w.Code)
			}
			continue
		}
		values.Set("id", "1")
		forms = append(forms, submission{"/edit-expense-item", values})
	}
	for _, status := range submitTogether(app.newHandler(), forms...) {
		if status != http.StatusSeeOther {
			t.Errorf("edit returned %d, want 303", status)
		}
	}
	saved, err := app.loadExpenseForm(1)
	if err != nil {
		t.Fatal(err)
	}
	if !(saved.Timestamp == months[1]+"-01T12:00" && saved.Amount == "2.00" ||
		saved.Timestamp == months[2]+"-01T12:00" && saved.Amount == "3.00") {
		t.Fatalf("neither edit survived intact: %+v", saved)
	}
	for i, month := range months {
		var spent, want int
		if strings.HasPrefix(saved.Timestamp, month) {
			want = (i + 1) * 100
		}
		if err := app.db.QueryRow("SELECT spent_cents FROM monthly_budget WHERE month=?", month).Scan(&spent); err != nil || spent != want {
			t.Errorf("%s: got %d cents, %v, want %d", month, spent, err, want)
		}
	}
}
