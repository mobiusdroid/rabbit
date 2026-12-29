# Architecture

A single Go binary serves one HTML page and stores its data in SQLite.
The entry point in `main.go` parses the command line and calls `internal.Run`.
The application and its tests share the `internal` package.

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
| [budget.go](../internal/budget.go) | Monthly budget submission | [budget_test.go](../internal/budget_test.go) |
| [categories.go](../internal/categories.go) | Category forms, editing, deletion and expense reassignment | [categories_test.go](../internal/categories_test.go) |
| [expenses.go](../internal/expenses.go) | Expense forms, creation, editing and deletion | [expenses_test.go](../internal/expenses_test.go) |
| [forms.go](../internal/forms.go) | Form size limits, text validation and timestamp checks | [forms_test.go](../internal/forms_test.go) |
| [money.go](../internal/money.go) | Decimal parsing, integer cents and dollar formatting | [money_test.go](../internal/money_test.go) |
| [months.go](../internal/months.go) | Month selection, date limits and chart time slots | [months_test.go](../internal/months_test.go) |
| [home.go](../internal/home.go) | Embedded assets, page assembly and monthly expense listing | [home_test.go](../internal/home_test.go) |
| [history.go](../internal/history.go) | Monthly spending and budget data for the history chart | [history_test.go](../internal/history_test.go), [balances_test.go](../internal/balances_test.go) |
| [trends.go](../internal/trends.go) | Category spending queries, ranking and grouping | [trends_test.go](../internal/trends_test.go) |
| [charts.go](../internal/charts.go) | Chart scales, gridlines, SVG bars and trend line coordinates | [charts_test.go](../internal/charts_test.go) |

[helpers_test.go](../internal/helpers_test.go) provides temporary apps and request
helpers. [concurrency_test.go](../internal/concurrency_test.go) exercises simultaneous
requests against one database. [architecture_test.go](../internal/architecture_test.go)
checks the file map, component diagram and runtime inventory.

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

## Components

Startup opens the database and starts the HTTP server. Requests either load a
page or submit a change. Rejected forms return to the page with validation
errors. The page reads one snapshot for the expense list and both charts.

Each production file belongs to one component. File paths are relative to
`internal/` apart from the CLI entry point `main.go`. Arrows show how the
components work together. The architecture test checks file membership and
arrow endpoints. Review the direction and meaning of arrows when changing
responsibilities.

```mermaid
flowchart TD
    startup["Startup<br/>main.go, app.go, paths.go"]
    web["HTTP and security<br/>server.go, middleware.go"]
    storage["SQLite and upgrades<br/>database.go, backup.go, migrations.go"]
    changes["Expense, category and budget changes<br/>expenses.go, categories.go, budget.go"]
    inputs["Validation and formatting<br/>forms.go, money.go, months.go"]
    page["Page and expense list<br/>home.go"]
    reports["Spending and balances<br/>history.go, trends.go"]
    charts["Chart layout<br/>charts.go"]

    startup --> web
    startup --> storage
    web --> changes
    web --> page
    changes --> inputs
    changes --> storage
    changes --> page
    page --> inputs
    page --> storage
    page --> reports
    page --> charts
    reports --> storage
```

## Runtime inventory

| Resource | Registered or stored names |
|---|---|
| Page and static routes | `/`, `/static/` |
| Expense routes | `/add-expense-item`, `/edit-expense-item`, `/delete-expense-item` |
| Category routes | `/add-category`, `/edit-category`, `/delete-category` |
| Budget route | `/set-budget` |
| SQLite tables | `categories`, `expense_items`, `monthly_budget` |
| Page templates | `templates/index.html`, `templates/months.html`, `templates/expense-list.html` |
| Form templates | `templates/expenses.html`, `templates/categories.html`, `templates/budget.html` |
| Chart templates | `templates/history.html`, `templates/trends.html`, `templates/chart-components.html` |
| Static files | `static/app.js`, `static/style.css`, `static/pico.min.css` |

GET opens the page, static files and edit forms. POST saves changes. The
architecture test checks registered route patterns. Handler and browser tests
exercise request methods, redirects and validation.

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

Explicit write transactions use `BEGIN IMMEDIATE` to reserve the writer slot
before reading or making changes. If two edits target the same expense, the
last committed edit wins. Editing a category or expense that has already been
deleted returns HTTP 404.

Each rendered add-expense form carries a random `submission_id`. A unique index
on non-null IDs in `expense_items` lets only one concurrent insert from the same
form succeed, even with JavaScript disabled. A repeat gets HTTP 422 with a warning,
the entered values and a fresh ID. Separate forms can record identical purchases.
The ID stays with the expense until deletion. Older expenses and submissions
without an ID use SQL NULL and do not participate in replay detection.

Chrome can retry a POST on a reused HTTP/1.1 connection if the connection drops
before any response headers arrive, even when SQLite already committed the change.
Rabbit sends `Connection: close` on every response, including pages and static
files, so the next POST starts on a fresh connection. This costs an extra local
TCP handshake per request. The expense submission ID still protects against
other replays of the same form.

## Who can connect

There is no login, so three checks keep the data private to this computer:

- The server listens on `127.0.0.1` only, so other devices on the network cannot connect.
- `allowLocalhostOnly()` refuses requests addressed to any other host name. Otherwise a
  website could point its own domain at this computer and read the pages (DNS rebinding).
- Go's `http.CrossOriginProtection` refuses form submissions coming from other websites.

`App.newHandler()` wraps every route. Requests pass through response headers, the host
check, cross-origin protection and upload rejection in that order. Cross-origin
protection lets every GET through, so a GET must never change data.

`addResponseHeaders()` adds a Content Security Policy to every response. Browsers then load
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
the same 12 months as the charts. Month selection, date limits and chart layout all use
the server’s local calendar month as their endpoint. Only page rendering builds chart slots.
Every form and link carries the month along so that saving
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
check in sync with schema changes. New databases and ordinary restarts skip the backup.

Before the first schema change, `backupDatabase()` uses a second connection and
SQLite's `VACUUM INTO` to include committed data from the write-ahead log. The
first connection holds the writer slot throughout. The app syncs and closes a
private temporary file in the same directory before renaming it over
`<database>.pre-migration.bak`. If the snapshot or replacement fails, startup
stops before migration. A later migration failure rolls back the transaction
and leaves the pre-migration copy available.

`migrateMoney()` converts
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

`writeExpense()` records the destination month in the same transaction as the
expense. A month stays in history even if its last expense moves or is deleted.
Budget saves and expense deletions each take one SQL statement.

`loadHistory()` adds the monthly category totals from `loadCategoryTrends()`
before the chart groups smaller categories. It compares that spending with
each saved budget to calculate surplus and deficit in cents. Without a budget
both values are zero. An explicit $0 budget makes all spending a deficit.
The page reads both charts in the same snapshot.

During an upgrade, the app drops obsolete spending, surplus and deficit columns
and adds missing month records for existing expenses. Ordinary starts skip this
backfill. The category index supports counts and reassignment, and the timestamp
index restricts the expense query to the visible months.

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
The script leaves the retry to the user because the server may already have committed the change.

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
