package internal

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

// benchmarkApp returns a temporary disk-backed app for b. The fixture ends
// at now and contains months × perMonth expenses across 20 categories.
func benchmarkApp(b *testing.B, now time.Time, months, perMonth int) *App {
	b.Helper()
	path := filepath.Join(b.TempDir(), "bench.db")
	db, err := openDB(path)
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { db.Close() })
	if _, err := db.Exec(`WITH RECURSIVE ids(n) AS (
			VALUES(2) UNION ALL SELECT n+1 FROM ids WHERE n<20
		) INSERT INTO categories (id,name) SELECT n, 'Category '||n FROM ids`); err != nil {
		b.Fatal(err)
	}
	if _, err := db.Exec(`WITH RECURSIVE entries(n) AS (
			VALUES(0) UNION ALL SELECT n+1 FROM entries WHERE n+1 < ?1
		) INSERT INTO expense_items (id,name,timestamp,amount_cents,category_id)
		SELECT n+1,'Purchase '||n,
			date(?2, '-'||(n / ?3)||' months', '+'||(n % 28)||' days')||'T12:00',
			100+n%5000, 1+n%20 FROM entries`, months*perMonth, now.Format("2006-01")+"-01", perMonth); err != nil {
		b.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO monthly_budget (month, amount_cents, has_budget)
		SELECT DISTINCT substr(timestamp, 1, 7), 0, 0 FROM expense_items`); err != nil {
		b.Fatal(err)
	}
	var count int
	if err := db.QueryRow("SELECT count(*) FROM expense_items WHERE timestamp >= ?", now.Format("2006-01")+"-01").Scan(&count); err != nil || count != perMonth {
		b.Fatalf("current month: got %d expenses, want %d (%v)", count, perMonth, err)
	}
	return &App{db: db}
}

// BenchmarkExpenses separates the cost of longer history from a busier visible month.
func BenchmarkExpenses(b *testing.B) {
	for _, size := range []struct{ months, perMonth int }{{12, 100}, {120, 100}, {12, 1000}} {
		b.Run(fmt.Sprintf("%dmonths-%dperMonth", size.months, size.perMonth), func(b *testing.B) {
			now := time.Now()
			slots := monthSlots(now)
			current := slots[len(slots)-1].Start
			b.Run("Home", func(b *testing.B) {
				app := benchmarkApp(b, now, size.months, size.perMonth)
				handler := app.newHandler()
				b.ReportAllocs()
				for b.Loop() {
					w := httptest.NewRecorder()
					handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "http://localhost/", nil))
					if w.Code != http.StatusOK {
						b.Fatal(w.Code)
					}
				}
			})
			b.Run("ExpenseList", func(b *testing.B) {
				app := benchmarkApp(b, now, size.months, size.perMonth)
				b.ReportAllocs()
				for b.Loop() {
					if _, err := loadCategoriesWithItems(app.db, current); err != nil {
						b.Fatal(err)
					}
				}
			})
			b.Run("CategoryTrends", func(b *testing.B) {
				app := benchmarkApp(b, now, size.months, size.perMonth)
				b.ReportAllocs()
				for b.Loop() {
					if _, _, err := loadCategoryTrends(app.db, slots); err != nil {
						b.Fatal(err)
					}
				}
			})
			b.Run("Edit", func(b *testing.B) {
				app := benchmarkApp(b, now, size.months, size.perMonth)
				values := url.Values{"id": {"1"}, "name": {"Purchase 0"}, "timestamp": {current.Format(localMinute)}, "category_id": {"1"}}
				amounts := [2]string{"12.50", "17.25"}
				i := 0
				b.ReportAllocs()
				for b.Loop() {
					values.Set("amount", amounts[i%2])
					if w := post(app.editExpenseItemHandler, values); w.Code != http.StatusSeeOther {
						b.Fatal(w.Code)
					}
					i++
				}
			})
			b.Run("AddDelete", func(b *testing.B) {
				app := benchmarkApp(b, now, size.months, size.perMonth)
				values := url.Values{"name": {"Lunch"}, "timestamp": {current.Format(localMinute)}, "category_id": {"2"}, "amount": {"12.50"}}
				id := size.months * size.perMonth
				b.ReportAllocs()
				for b.Loop() {
					// AUTOINCREMENT assigns consecutive IDs in this isolated database.
					id++
					values.Set("submission_id", strconv.Itoa(id))
					if w := post(app.addExpenseItemHandler, values); w.Code != http.StatusSeeOther {
						b.Fatal(w.Code)
					}
					if w := post(app.deleteExpenseItemHandler, url.Values{"id": {strconv.Itoa(id)}}); w.Code != http.StatusSeeOther {
						b.Fatal(w.Code)
					}
				}
				var count int
				if err := app.db.QueryRow("SELECT count(*) FROM expense_items").Scan(&count); err != nil || count != size.months*size.perMonth {
					b.Fatalf("unexpected expense count after add/delete: %d (%v)", count, err)
				}
			})
		})
	}
}
