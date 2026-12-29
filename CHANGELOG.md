# Changelog

All notable changes to rabbit are listed here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and rabbit uses
[Semantic Versioning](https://semver.org/).

## [Unreleased]

### Changed

- Calculate monthly balances from expenses when displaying history. The first
  launch backs up databases with stored totals before removing those columns.

## [1.0.0] - 2026-12-27

### Added

- Choose the local HTTP port with `-port`. The default is still 8080.
- Benchmark page rendering, expense queries and writes with up to 12,000 expenses.
- Allow active requests up to 10 seconds to finish when stopping rabbit with
  Ctrl+C or SIGTERM.
- Save one pre-migration backup beside each database and log its location.
  If the backup fails, startup stops before the schema changes.

### Changed

- Limit category chart totals to the visible 12 months so older history no longer
  has to be summed on every page load.
- Store expenses, budgets and balances as integer cents. The first launch upgrades
  existing databases automatically after saving the pre-migration backup.
- Recalculate only the affected monthly balances when saving expenses or budgets.
  Moving an expense between months updates both balances.

### Fixed

- Include the guides, screenshot and `go.mod` in release archives so the
  README's local links work after extraction.
- Reserve the port before opening SQLite so a port conflict leaves the database
  and its pre-migration backup untouched.
- Open expenses with fractional timestamps in the editor without leaving the
  date blank. Saving an edit drops the fraction and keeps whole seconds.
- Preserve seconds when editing expenses and allow timestamps through the last
  second of the current month.
- Keep a delayed edit response from replacing a newer draft.
- Block repeated form submissions while saving. Replaying the same add-expense
  form now shows a warning instead of recording a second purchase.
- Keep expense lists, totals, edit forms and charts consistent when another
  request saves changes while a page loads.
- Index expenses by category so counting expenses for each category no longer
  requires repeated scans of the expense table.
- Keep inline expense and category edits open and warn when the browser cannot
  confirm an update. Previously, it could send a second save request automatically.
- Let simultaneous saves wait for SQLite's writer lock so short bursts of
  submissions no longer fail immediately with a database lock error.
- Report a missing category when it is deleted during an edit.
- Keep database and template error details in the server log and show a generic
  message in the browser.
- Require a valid month when saving a budget to prevent unintended updates to the current month.
- Show spending without a budget separately from spending against a $0 budget.
  Earlier versions stored both the same way. Existing zero amounts are treated as unset.
  Save $0 again for any month where you intended a zero budget.
- Keep the largest spending categories visible when totals tie, and show all eight
  individual lines when only eight categories have spending.
- Reject expense saves if the selected category was deleted during submission.
  On startup, restore expenses with missing categories to the default category.

## [0.2.0] - 2026-12-19

### Added

- `-db` option to choose the database file
- Show the database's location at startup, and whether it is a new one

### Changed

- Keep the database in the user data directory instead of the directory the app is run from.
  To keep your data from 0.1.0, stop the app and copy `expenses.db` to the location it prints
  at startup, or use `-db` with the path of the old file
- Split `main.go` and its tests into one file per area of the app in `internal/`, with no
  change in behavior
- Rename the Go module to `github.com/mobiusdroid/rabbit`, so `go install` works

## [0.1.0] - 2026-12-18

First release.

### Added

- Historical charts showing budget and spending data over the last 12 months
- Add expense categories
- Set a budget for the month
- Add expenses to categories
- Switch to any month within the last 12 months and edit the data
- Show total spending vs budget, and whether there's a deficit or surplus
- Edit/delete categories and expenses; expenses belonging to deleted categories get moved to the default category

[Unreleased]: https://github.com/mobiusdroid/rabbit/compare/v1.0.0...HEAD
[1.0.0]: https://github.com/mobiusdroid/rabbit/releases/tag/v1.0.0
[0.2.0]: https://github.com/mobiusdroid/rabbit/releases/tag/v0.2.0
[0.1.0]: https://github.com/mobiusdroid/rabbit/releases/tag/v0.1.0
