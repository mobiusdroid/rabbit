# Architecture

A single Go binary serves one HTML page and stores its data in SQLite.
The entry point in `main.go` parses the command line and calls `internal.Run`.
The application and its tests share the `internal` package. The diagram uses paths
relative to that directory.

`templates/` and `static/` are built into the binary with `//go:embed`, so it runs from any
directory and ships as one file. Edits to them show up after a rebuild, not a browser refresh.

## Go file map

The CLI starts in [main.go](../main.go). The files below belong to the same Go
package. For example, `home.go` loads chart data through `history.go` and
`trends.go`, then passes the results to the drawing functions in `charts.go`.

| Source | Responsibility | Tests |
|---|---|---|
| [app.go](../internal/app.go) | Application state, loopback address and server lifecycle | [app_test.go](../internal/app_test.go) |
| [server.go](../internal/server.go) | Route registration, static file serving and HTTP error reporting | [server_test.go](../internal/server_test.go) |
| [middleware.go](../internal/middleware.go) | Security headers, host validation and upload restrictions | [middleware_test.go](../internal/middleware_test.go) |
| [paths.go](../internal/paths.go) | Platform-specific database locations and discovery of older files | [paths_test.go](../internal/paths_test.go) |
| [database.go](../internal/database.go) | SQLite connection pool, lock settings and constraint errors | [database_test.go](../internal/database_test.go) |
| [backup.go](../internal/backup.go) | Schema change detection and the single pre-migration snapshot | [backup_test.go](../internal/backup_test.go) |
| [migrations.go](../internal/migrations.go) | Schema creation, money migration, default category and startup repairs | [migrations_test.go](../internal/migrations_test.go) |
| [balances.go](../internal/balances.go) | Transactional writes and recalculation of affected months | [balances_test.go](../internal/balances_test.go) |
| [budget.go](../internal/budget.go) | Monthly budget lookup and submission | [budget_test.go](../internal/budget_test.go) |
| [categories.go](../internal/categories.go) | Category forms, editing, deletion and expense reassignment | [categories_test.go](../internal/categories_test.go) |
| [expenses.go](../internal/expenses.go) | Expense forms, creation, editing and deletion | [expenses_test.go](../internal/expenses_test.go) |
| [forms.go](../internal/forms.go) | Form size limits, text validation and timestamp checks | [forms_test.go](../internal/forms_test.go) |
| [money.go](../internal/money.go) | Decimal parsing, integer cents and dollar formatting | [money_test.go](../internal/money_test.go) |
| [months.go](../internal/months.go) | Month selection, date limits and chart time slots | [months_test.go](../internal/months_test.go) |
| [home.go](../internal/home.go) | Embedded assets, page assembly and monthly expense listing | [home_test.go](../internal/home_test.go) |
| [history.go](../internal/history.go) | Monthly spending and budget data for the history chart | [history_test.go](../internal/history_test.go) |
| [trends.go](../internal/trends.go) | Category spending queries, ranking and grouping | [trends_test.go](../internal/trends_test.go) |
| [charts.go](../internal/charts.go) | Chart scales, gridlines, SVG bars and trend line coordinates | [charts_test.go](../internal/charts_test.go) |

[helpers_test.go](../internal/helpers_test.go) provides temporary apps and request
helpers. [concurrency_test.go](../internal/concurrency_test.go) exercises simultaneous
requests against one database. [architecture_test.go](../internal/architecture_test.go)
checks this file map and the diagram. [architecture_regression_test.go](../internal/architecture_regression_test.go)
tests the checks with deliberately mismatched examples.

[browser_test.go](../internal/browser_test.go) starts headless Chrome and a local
test server for each browser test. The browser suite covers
[expenses](../internal/browser_expenses_test.go),
[categories and deletion](../internal/browser_categories_test.go),
[budget changes](../internal/browser_budget_test.go),
[month navigation](../internal/browser_months_test.go) and
[chart interactions](../internal/browser_charts_test.go).

[benchmarks_test.go](../internal/benchmarks_test.go) measures page rendering,
expense lists, category trends and writes against isolated SQLite databases.

[release_test.go](../internal/release_test.go) checks the extracted ZIP and tar.gz
archives for the executable, documentation, screenshot and linked files.

## Request flow and dependencies

`architecture_test.go` checks the diagram against the Go source, a fresh SQLite database,
and the template and static files on disk and in the binary. Arrows between Go functions
and methods represent direct calls. Route arrows connect the registering function to
each HTTP method and path, then to its handler. The test checks these relationships
in both directions. Arrows involving tables and files illustrate data flow and are
reviewed manually.

```mermaid
flowchart TD
    main["main()"] --> Run["Run()"]
    Run --> serve["serve()"]
    Run --> start["start()"]
    start --> locateDB["locateDB()"]
    locateDB --> defaultDBPath["defaultDBPath()"]
    start --> openDB["openDB()"]
    openDB --> initializeDB["initializeDB()"]
    initializeDB --> needsMigration["needsMigration()"]
    initializeDB --> backupDatabase["backupDatabase()"]
    initializeDB --> migrateMoney["migrateMoney()"]
    initializeDB & migrateMoney & needsMigration --> tableColumns["tableColumns()"]
    initializeDB --> ensureDefaultCategory["ensureDefaultCategory()"]
    Run --> newHandler["App.newHandler()"]
    newHandler --> addSecurityHeaders["addSecurityHeaders()"]
    newHandler --> allowLocalhostOnly["allowLocalhostOnly()"]
    newHandler --> refuseUploads["refuseUploads()"]
    newHandler --> home["GET /"]
    newHandler --> static["GET /static/"]
    newHandler --> addCategory["POST /add-category"]
    newHandler --> showEditCategory["GET /edit-category"]
    newHandler --> saveEditCategory["POST /edit-category"]
    newHandler --> deleteCategoryRoute["POST /delete-category"]
    newHandler --> addExpense["POST /add-expense-item"]
    newHandler --> showEdit["GET /edit-expense-item"]
    newHandler --> saveEdit["POST /edit-expense-item"]
    newHandler --> deleteExpense["POST /delete-expense-item"]
    newHandler --> setBudget["POST /set-budget"]

    home --> homeHandler["App.homeHandler()"]
    static --> staticHandler["staticHandler()"]
    staticHandler --> style["static/style.css"]
    staticHandler --> pico["static/pico.min.css"]
    staticHandler --> script["static/app.js"]
    addCategory --> addCategoryHandler["App.addCategoryHandler()"]
    showEditCategory & saveEditCategory --> editCategoryHandler["App.editCategoryHandler()"]
    deleteCategoryRoute --> deleteCategoryHandler["App.deleteCategoryHandler()"]
    addExpense --> addExpenseItemHandler["App.addExpenseItemHandler()"]
    showEdit & saveEdit --> editExpenseItemHandler["App.editExpenseItemHandler()"]
    deleteExpense --> deleteExpenseItemHandler["App.deleteExpenseItemHandler()"]
    setBudget --> setBudgetHandler["App.setBudgetHandler()"]

    addCategoryHandler & editCategoryHandler & deleteCategoryHandler & addExpenseItemHandler & editExpenseItemHandler & deleteExpenseItemHandler & setBudgetHandler --> parsePostForm["parsePostForm()"]
    editCategoryHandler & renderHome --> loadCategoryForm["loadCategoryForm()"]
    deleteCategoryHandler --> deleteCategory["App.deleteCategory()"]
    addCategoryHandler & editCategoryHandler --> newCategoryForm["newCategoryForm()"]
    addCategoryHandler & editCategoryHandler & addExpenseItemHandler --> isUniqueViolation["isUniqueViolation()"]
    addExpenseItemHandler & editExpenseItemHandler --> newExpenseForm["App.newExpenseForm()"]
    addExpenseItemHandler & editExpenseItemHandler --> isForeignKeyViolation["isForeignKeyViolation()"]
    editExpenseItemHandler & renderHome --> loadExpenseForm["loadExpenseForm()"]
    newCategoryForm & newExpenseForm --> validateText["validateText()"]
    newExpenseForm --> validateTimestamp["validateTimestamp()"]
    newExpenseForm & setBudgetHandler --> parseAmount["parseAmount()"]
    parseAmount & renderHome & loadExpenseForm --> formatAmount["formatAmount()"]

    homeHandler --> renderHome["App.renderHome()"]
    editExpenseItemHandler -- "row as form" --> renderHome
    editCategoryHandler -- "heading as form" --> renderHome
    addCategoryHandler & editCategoryHandler & addExpenseItemHandler & editExpenseItemHandler & setBudgetHandler -- "invalid input (422)" --> renderHome
    renderHome & addCategoryHandler & editCategoryHandler & deleteCategoryHandler & addExpenseItemHandler & editExpenseItemHandler & deleteExpenseItemHandler & setBudgetHandler -- "unexpected failure (500)" --> serverError["serverError()"]
    renderHome --> loadCategoriesWithItems["loadCategoriesWithItems()"]
    renderHome --> loadBudget["loadBudget()"]
    homeHandler & addCategoryHandler & editCategoryHandler & addExpenseItemHandler & editExpenseItemHandler & setBudgetHandler --> selectMonth["selectMonth()"]
    addCategoryHandler & editCategoryHandler & deleteCategoryHandler & addExpenseItemHandler & editExpenseItemHandler & deleteExpenseItemHandler & setBudgetHandler --> homeURL["homeURL()"]
    homeURL --> selectMonth
    renderHome --> loadHistory["loadHistory()"]
    renderHome --> newHistoryChart["newHistoryChart()"]
    renderHome & validateTimestamp --> dateRange["dateRange()"]
    renderHome & selectMonth & dateRange --> monthSlots["monthSlots()"]
    renderHome --> loadCategoryTrends["loadCategoryTrends()"]
    renderHome --> limitTrends["limitTrends()"]
    renderHome --> newTrendChart["newTrendChart()"]
    newHistoryChart & newTrendChart --> newScale["newScale()"]
    newScale --> tickStep["tickStep()"]
    newScale --> axisLabel["axisLabel()"]
    newHistoryChart --> barPath["barPath()"]
    renderHome --> index["templates/index.html"]
    index -- "loads" --> static
    index --> monthForms["templates/months.html"]
    index --> categoryForms["templates/categories.html"]
    index --> budgetForms["templates/budget.html"]
    index --> expenseForms["templates/expenses.html"]
    index --> expenseList["templates/expense-list.html"]
    expenseList --> formatTime["formatTime()"]
    expenseList -- "edit category" --> categoryForms
    expenseList -- "edit expense" --> expenseForms
    categoryForms & expenseForms & budgetForms & expenseList -- "month-field" --> monthForms
    index --> history["templates/history.html"]
    index --> trends["templates/trends.html"]
    budgetForms & expenseList & history & trends --> formatAmount
    history & trends --> chartComponents["templates/chart-components.html"]

    initializeDB & loadCategoriesWithItems & loadCategoryTrends --> categories[("table categories")]
    initializeDB & loadCategoriesWithItems & loadCategoryTrends --> expenseItems[("table expense_items")]
    addCategoryHandler & editCategoryHandler & loadCategoryForm & deleteCategory & ensureDefaultCategory & newExpenseForm --> categories
    deleteCategory -- "moves to default category" --> expenseItems
    addExpenseItemHandler & editExpenseItemHandler & deleteExpenseItemHandler & setBudgetHandler --> execAndUpdateBalances["App.execAndUpdateBalances()"]
    loadExpenseForm & execAndUpdateBalances & migrateMoney --> expenseItems
    initializeDB & loadBudget & loadHistory & execAndUpdateBalances & migrateMoney --> monthlyBudget[("table monthly_budget")]

```

## Application state

`Run()` calls `start()` to bind `127.0.0.1` on the requested port (default 8080)
before looking up or opening the database. A port conflict cannot trigger
database creation, backup or migration. If database initialization fails,
`start()` releases the port. Otherwise it returns the bound listener and an
`App` with the SQLite pool. `Run()` passes that listener to `serve()` and closes
the pool when the server exits.

Each route that needs data is bound to that instance. Database
queries, transactions and page rendering use the same pool. Middleware, static
files and chart calculations have no database dependency.

### Server shutdown

`Run()` listens for Ctrl+C and SIGTERM. On cancellation, `serve()` stops accepting
connections and gives active requests up to ten seconds to finish. The shutdown
deadline is independent of the signal context so a pending save can still commit.
`Run()` closes SQLite after `serve()` returns. A clean shutdown exits successfully.
If the deadline expires, the server closes the remaining connections and reports
an error. Startup and listener failures also produce a nonzero exit status.

### Concurrent submissions

Each app uses at most four open SQLite connections. Further requests wait for a
connection in the pool. Each connection waits up to five seconds for a busy
database lock. A longer lock can still cause a request to fail.

Each page reads saved edit fields, categories, expenses, budgets and both charts
in one read-only transaction. SQLite takes the snapshot at the first read.
The driver uses a deferred transaction for these reads, leaving the writer slot
available. The transaction ends before chart construction and HTML rendering.

Write transactions use `BEGIN IMMEDIATE` so a move or delete reserves the writer
slot before reading the original month or category. This prevents competing
readers from trying to upgrade their locks at the same time. If two edits target
the same expense, the last committed edit wins. Each move recalculates balances
from the state left by the preceding transaction. Editing a category or expense
that has already been deleted returns HTTP 404.

Each rendered add-expense form carries a random `submission_id`. A unique index
on non-null IDs in `expense_items` lets only one concurrent insert from the same
form succeed, even with JavaScript disabled. A repeat gets HTTP 422 with a warning,
the entered values and a fresh ID. Separate forms can record identical purchases.
The ID stays with the expense until deletion. Older expenses and submissions
without an ID use SQL NULL and do not participate in replay detection.

## Who can connect

There is no login, so three checks keep the data private to this computer:

- The server listens on `127.0.0.1` only, so other devices on the network cannot connect.
- `allowLocalhostOnly()` refuses requests addressed to any other host name. Otherwise a
  website could point its own domain at this computer and read the pages (DNS rebinding).
- Go's `http.CrossOriginProtection` refuses form submissions coming from other websites.

`App.newHandler()` wraps every route. Requests pass through security headers, the host
check, cross-origin protection and upload rejection in that order. Cross-origin
protection lets every GET through, so a GET must never change data.

`addSecurityHeaders()` adds a Content Security Policy to every response. Browsers then load
scripts and styles only from `static/`, and do not let other sites show the app in a frame.
Inline scripts, `on...` attributes and `style` attributes are blocked, so scripts belong in
`static/app.js` and styles in `static/style.css`.

## Where the data is

The database is a single file, `expenses.db`, in the user's data directory, so it does not
matter where the binary is or which directory it is started from:

| System | Location |
|---|---|
| Linux and others | `$XDG_DATA_HOME/rabbit/`, or `~/.local/share/rabbit/` if that is not set |
| macOS | `~/Library/Application Support/rabbit/` |
| Windows | `%AppData%\rabbit\` |

The `-db` option chooses another file. `locateDB()` logs the full path at every start and says
so when the file is new, because an empty page otherwise looks like lost data. Version 0.1.0
used the current directory instead. If a new database is created in the default location
while there is an `expenses.db` in the current directory, the log points to it. The app does
not move it, since it could be a test copy.

## Choosing a month

The page shows one month, given as `month=YYYY-MM` in the address, and the dropdown offers
the same 12 months as the charts. Every form and link carries the month along so that saving
something returns to it. The exception is adding an expense, which goes to the month the
expense is dated in. A missing or unknown month means the current one, except when setting a
budget, where a missing, empty or unknown month is refused so that it cannot overwrite the wrong budget.
Expenses can only be dated within the same 12 months, through the end of the current one, so
none can be saved where the page cannot show it. Both date inputs accept whole
seconds through 23:59:59 on the last day. The server rejects fractional seconds
on new submissions. For older timestamps the list and edit form drop the fraction
without rounding. The stored value changes only when the edit is saved.
The expense list omits seconds for times that fall exactly on a minute.

## Default category

`openDB()` makes sure there is always one category whose `slug` is `uncategorized`. It
can be renamed, because the slug identifies it, but not deleted. Deleting any other
category first moves its expenses from every month to the default one, in the same
transaction, so no expense is lost and the monthly totals and balances do not change.

Every SQLite connection enforces foreign keys. If a category disappears between form
validation and saving, the write rolls back and the form asks for another category.
On startup, `openDB()` assigns expenses with missing or null category IDs to the
default category, including when it has been renamed.

## Money and database upgrades

Forms accept dollar amounts from 0 to 99,999,999.99 with up to two decimal places.
`parseAmount()` converts the digits directly to `Money`, a signed 64-bit count of
cents. SQLite stores individual amounts in `amount_cents` and sums integers.
Totals can exceed the individual entry limit. `formatAmount()` prints the magnitude
with two decimal places. Charts convert to floating point for scaling and drawing.

On startup, `initializeDB()` starts an immediate transaction before inspecting the
schema. `needsMigration()` checks existing tables, columns and indexes. Keep this
check in sync with schema changes. Creating a database and repairing balances
on an ordinary restart skip the backup.

Before the first schema change, `backupDatabase()` uses a second connection and
SQLite's `VACUUM INTO` to include committed data from the write-ahead log. The
first connection holds the writer slot throughout. The app syncs and closes a
private temporary file in the same directory before renaming it over
`<database>.pre-migration.bak`. If the snapshot or replacement fails, startup
stops before migration. A later migration failure rolls back the transaction
and leaves the pre-migration copy available.

The upgrade and balance rebuild share one transaction. `migrateMoney()` converts
each legacy `amount` column once, checking
that values round-trip through cents before removing the old column. An invalid
value stops startup with the table and row ID and rolls back the upgrade. The
timestamp index is rebuilt over the new units. Older binaries expect the original
column names. To retain a particular version across future upgrades, copy the
backup elsewhere before the next migration replaces it.

## Monthly budget

`monthly_budget` holds one overall budget per month, keyed by `month` as `YYYY-MM` text in
the server's local time. A budget is saved for the month being viewed and replaces that
month's earlier amount. A new month has no row until a budget is saved or an expense
is dated in it. The `has_budget` flag distinguishes a saved $0 budget from a month
with spending and no budget. Saving any amount, including zero, sets the flag.

Each row records total spending in `spent_cents`. Without a budget, both `surplus_cents` and
`deficit_cents` stay zero. With a budget, they record the amount left or overspent.
An explicit $0 budget makes all spending a deficit. Every change to a budget or
expense updates these totals in the same transaction, using the expense date.

For edits and deletes, `execAndUpdateBalances()` reads the original month inside
the transaction. An edit that moves an expense updates both months. Other saves
recalculate just one month. The index on `expense_items(category_id)` supports
per-category counts and reassignment when deleting a category.
The index on `expense_items(timestamp, amount_cents)` lets
SQLite sum spending between the first of that month and the first of the next.
Startup still rebuilds all months to repair any missing or stale history.

The upgrade preserves explicit zero budgets when `has_budget` exists. Versions
without the flag used zero for both automatic rows and intentional zero budgets.
Those zeros become unset. Save $0 again to mark such a month as explicitly budgeted.

## Spending charts

Both charts at the bottom of the page cover the last 12 months, including the current one.
Go works out the positions and the template draws them as inline SVG, so they need no
JavaScript or extra library. Each month has an HTML popup with its figures, shown by CSS
while the month is hovered or focused.

The first compares spending with the budget using `monthly_budget`. Money left under
budget is pale green and spending over budget is red. Unbudgeted spending is gray
with dashes for surplus and deficit. A month without a row is left empty.

The second has a line per category and ignores budgets. SQLite sums expenses
only within the chart window, using the timestamp index. An indexed existence
check tells the chart whether there was any earlier activity. The lines start at
the first month with any expense, so earlier months do not look like months
of spending nothing. Categories without spending in the period are left out. With more than
eight categories with spending, the seven with the highest totals keep their own lines
and the rest share a gray one. Older categories win ties. The legend lists individual
categories in creation order.

## Editing in place

`GET /edit-category` works the same way as the expense editing described here, with the
category's heading as the form.

`GET /edit-expense-item` returns the home page with that item's table row rendered as a
form. A small script, `static/app.js`, fetches it and swaps in only the expense
list, month total and charts, so the page does not reload. Without the script, the same links
and form work through normal page loads.

Opening or cancelling an edit aborts the preceding read. The script also checks
for cancellation after reading the response so a late result cannot overwrite a
newer draft or trigger a fallback navigation. During a save, the page blocks
competing edits and repeat submissions. It restores controls after an inline
response, when the browser restores the page from history, or when the
Navigation API reports that a page load was canceled.

The script renders validation errors from HTTP 422 responses in place. When a
save response is missing or unusable, it leaves the edit open with a warning.
Only the user can retry because the server may already have committed the change.

## Server errors

When a database operation or template render fails unexpectedly, `serverError()`
logs a fixed operation name and the underlying error. It sends a generic HTTP 500
message to the browser. Expected client errors keep their specific status codes
and messages, including field errors on rejected forms.

## Input validation

The app takes no file uploads. `refuseUploads()` answers any request whose body is not a
plain form with status 415, without reading the body.

The HTML attributes give quick feedback, but the server rules in `forms.go` and `money.go` are the
ones that count. Invalid input is never saved: the page is returned with status 422,
a message beside each bad field, and the submitted values still filled in.
