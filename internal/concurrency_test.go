package internal

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"modernc.org/sqlite"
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
	saved, err := loadExpenseForm(app.db, 1)
	if err != nil {
		t.Fatal(err)
	}
	firstEdit := saved.Timestamp == months[1]+"-01T12:00" && saved.Amount == "2.00"
	secondEdit := saved.Timestamp == months[2]+"-01T12:00" && saved.Amount == "3.00"
	if !firstEdit && !secondEdit {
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

// snapshotConnector inserts a committed write between reads without relying on scheduler timing.
type snapshotConnector struct {
	driver.Connector
	beforeQuery func(int)
}

// Connect opens the underlying SQLite connection with ctx and wraps its query calls.
func (c snapshotConnector) Connect(ctx context.Context) (driver.Conn, error) {
	conn, err := c.Connector.Connect(ctx)
	if err != nil {
		return nil, err
	}
	return &snapshotConn{
		Conn: conn, ConnBeginTx: conn.(driver.ConnBeginTx),
		query: conn.(driver.QueryerContext), beforeQuery: c.beforeQuery,
	}, nil
}

type snapshotConn struct {
	driver.Conn
	driver.ConnBeginTx
	query       driver.QueryerContext
	beforeQuery func(int)
	queries     int
}

// QueryContext runs query with args under ctx, passing the read number to the hook.
func (c *snapshotConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	c.queries++
	c.beforeQuery(c.queries)
	return c.query.QueryContext(ctx, query, args)
}

// TestConcurrentPageSnapshot checks that a commit during rendering appears only on the next page.
func TestConcurrentPageSnapshot(t *testing.T) {
	for _, tc := range []struct {
		name, path  string
		writeBefore int
	}{
		{"after categories", "/", 2},
		{"after expenses", "/", 3},
		{"after expense form", "/edit-expense-item?id=1", 2},
		{"after category form", "/edit-category?id=1", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "snapshot.db")
			db, err := openDB(file)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			// WAL lets the writer commit while the page still holds its original snapshot.
			if _, err := db.Exec("PRAGMA journal_mode=WAL"); err != nil {
				t.Fatal(err)
			}
			writer := &App{db: db}
			values := url.Values{"name": {"Lunch"}, "timestamp": {currentMonth() + "-02T12:00"}, "amount": {"12.34"}, "category_id": {"1"}}
			if w := post(writer.addExpenseItemHandler, values); w.Code != http.StatusSeeOther {
				t.Fatal(w.Code)
			}
			base, err := sqlite.NewConnector(file + "?_txlock=immediate")
			if err != nil {
				t.Fatal(err)
			}
			commitChanges := func(n int) {
				if n != tc.writeBefore {
					return
				}
				values.Set("id", "1")
				values.Set("amount", "56.78")
				if w := post(writer.editExpenseItemHandler, values); w.Code != http.StatusSeeOther {
					t.Errorf("concurrent edit: %d", w.Code)
				}
				budget := url.Values{"month": {currentMonth()}, "amount": {"80.00"}}
				if w := post(writer.setBudgetHandler, budget); w.Code != http.StatusSeeOther {
					t.Errorf("concurrent budget: %d", w.Code)
				}
				if w := post(writer.editCategoryHandler, url.Values{"id": {"1"}, "name": {"Renamed"}}); w.Code != http.StatusSeeOther {
					t.Errorf("concurrent category: %d", w.Code)
				}
			}
			reader := &App{db: sql.OpenDB(snapshotConnector{base, commitChanges})}
			defer reader.db.Close()
			reader.db.SetMaxOpenConns(1)
			w := httptest.NewRecorder()
			reader.newHandler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "http://localhost"+tc.path, nil))
			body := w.Body.String()
			if w.Code != http.StatusOK {
				t.Fatalf("page status %d", w.Code)
			}
			for _, later := range []string{"$56.78", "$80.00", `value="56.78"`, `value="80.00"`, "Renamed"} {
				if strings.Contains(body, later) {
					t.Errorf("snapshot contains later value %q", later)
				}
			}
			for _, id := range []string{"expenses", "month-total", "history", "category-history"} {
				_, section, _ := strings.Cut(body, `id="`+id+`"`)
				section, _, _ = strings.Cut(section, "</section>")
				if !strings.Contains(section, "$12.34") {
					t.Errorf("%s missing original amount", id)
				}
			}
			next := reader.getHome()
			for _, want := range []string{"$56.78", "$80.00", "Renamed"} {
				if !strings.Contains(next, want) {
					t.Errorf("next page missing %q", want)
				}
			}
		})
	}
}

// TestConcurrentExpenseReplay checks that only a fresh form can record a second identical purchase.
func TestConcurrentExpenseReplay(t *testing.T) {
	app := newTestApp(t)
	month := currentMonth()
	values := url.Values{
		"name": {"Lunch"}, "timestamp": {month + "-01T12:00"}, "category_id": {"2"},
		"amount": {"12.50"}, "submission_id": {expenseSubmissionID(t, app.getHome())},
	}
	form := submission{"/add-expense-item", values}
	status := submitTogether(app.newHandler(), form, form)
	if app.countRows(t, "expense_items") != 1 {
		t.Fatalf("one form saved twice: %v", status)
	}
	if status[0] == http.StatusUnprocessableEntity {
		status[0], status[1] = status[1], status[0]
	}
	if status[0] != http.StatusSeeOther || status[1] != http.StatusUnprocessableEntity {
		t.Fatalf("unexpected statuses: %v", status)
	}
	replay := post(app.addExpenseItemHandler, values)
	if replay.Code != http.StatusUnprocessableEntity || !strings.Contains(replay.Body.String(), "This form was already used") {
		t.Fatal("replayed form did not explain why the second save was rejected")
	}
	values.Set("submission_id", expenseSubmissionID(t, replay.Body.String()))
	if w := post(app.addExpenseItemHandler, values); w.Code != http.StatusSeeOther {
		t.Fatal(w.Code)
	}
	var spent int
	if err := app.db.QueryRow("SELECT spent_cents FROM monthly_budget WHERE month=?", month).Scan(&spent); err != nil || spent != 2500 {
		t.Fatalf("got %d cents, want 2500: %v", spent, err)
	}
}

// expenseSubmissionID returns the ID of the add-expense form rendered in body, failing t if absent.
func expenseSubmissionID(t *testing.T, body string) string {
	t.Helper()
	_, rest, found := strings.Cut(body, `name="submission_id" value="`)
	id, _, closed := strings.Cut(rest, `"`)
	if !found || !closed || id == "" {
		t.Fatal("missing expense submission ID")
	}
	return id
}
