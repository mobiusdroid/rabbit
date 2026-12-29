# Developing rabbit

## Setup

Install the Go version named in [`go.mod`](../go.mod), clone the repository, and run the
app from the project directory:

```bash
go run . -db expenses.db
```

It serves on <http://127.0.0.1:8080> and only accepts connections from this machine.
To use another port, run `go run . -db expenses.db -port 9090` and open the URL
printed at startup.

`-db expenses.db` keeps the development data in the project directory, where git ignores it.
The file is created if missing. Without `-db`, the app opens your real database in your
[user data directory](ARCHITECTURE.md#where-the-data-is).

`internal/templates/` and `internal/static/` are built into the binary with `//go:embed`,
so after editing them, stop and rerun the app (a browser refresh alone shows the old version).

### Page templates

`templates/index.html` in `internal/` assembles the page. Go parses all
`templates/*.html` files together. Keep new partials in that directory and give
each `{{define}}` block a unique name. Forms and the expense list receive
`HomePage`. Inside the category and item loops, pass `$` to the edit templates
so they can access the selected month and validation errors. The chart templates
receive `HistoryChart` and `TrendChart` separately.

## Tests

```bash
go test ./...                    # the default suite
go test -race ./...              # what CI runs; catches data races
go test -run Budget ./...        # just the tests whose names match
```

Use `app := newTestApp(t)` for database-backed handler tests. Each instance uses
a temporary database with the default category and Food. Test cleanup closes its pool.
Tests can run separate instances in parallel without sharing data.

### Performance benchmarks

Run all 15 cases or focus on the effect of older data on the category chart.

```bash
go test -run '^$' -bench BenchmarkExpenses -benchmem -count=3 ./internal
go test -run '^$' -bench 'BenchmarkExpenses/100perMonth$/CategoryTrends' -benchmem ./internal
```

Each case uses a fresh temporary SQLite file and 20 categories. Seeding and
startup repairs run outside the timer. Compare 12 and 120 months at 100
expenses per month to isolate the cost of old data. Compare the two 12-month
cases to see the impact of increasing monthly activity from 100 to 1,000 expenses.

`Home` measures an HTTP request through HTML rendering in memory, excluding
network and browser time. `ExpenseList` and `CategoryTrends` isolate database
reads. `Edit` alternates amounts on one expense. One `AddDelete` operation saves
and deletes an expense to keep the database size stable. Both write benchmarks
include form handling, recording the expense month and committing the changes.

Compare repeated runs on the same machine and filesystem without `-race`.
Go allocation counts exclude SQLite memory outside the Go heap.

### Browser integration tests

Install Chrome or Chromium and run the same command as the separate CI browser job.

```bash
go test -tags=browser -race -count=1 -run Browser ./...
```

The tests use chromedp from Go. They prefer `google-chrome` on your PATH and
otherwise use chromedp's browser discovery. Set `CHROME_BIN` to the executable
path to choose a specific browser. Each test starts a headless browser with a
temporary profile, a loopback HTTP server and a temporary SQLite database.
The default suite runs without a browser. Neither suite requires Node.js.

To debug one interaction, use a narrower test name such as
`go test -tags=browser -count=1 -run BrowserMonthHistory -v ./internal`.

### Keeping the architecture documentation current

Run `go test -count=1 -run Architecture ./internal` after changing the code or
[architecture diagram](ARCHITECTURE.md). Failures list the exact nodes and arrows
missing on either side. Update the diagram in the same change. When adding,
renaming or moving a Go file, update the links in the [Go file map](ARCHITECTURE.md#go-file-map).
The map includes tests as well as application code.

- Use one Mermaid `flowchart TD` block. Define each node once with a unique ID and
  quoted label. Use one arrow per line, optionally grouping sources with `&`.
- Label functions as `name()` and methods as `Type.name()`. Include direct calls
  between named Go functions. The check follows local calls, receiver methods and
  the current application entry points. It does not resolve indirect calls.
- Give each HTTP method and path its own node, even when two share a handler.
  Use literal patterns and named handlers. For path-only registrations, the test
  recognizes `parsePostForm` as POST and `parseEditForm` with an `http.MethodPost` check as
  GET and POST. Plain page handlers default to GET. Use explicit method patterns
  for other methods. HTTP tests verify the actual responses and redirects.
- Use `table name` for tables created by database initialization. Include full paths
  under `templates/` and `static/`, including nested files. Check table and file
  relationships manually when changing queries or templates.

## Checks before pushing

CI (`.github/workflows/ci.yaml`) runs all of these on every push and pull request. To run
them locally first:

```bash
gofmt -l .                       # lists unformatted files; gofmt -w . fixes them
go vet ./...
go mod tidy                      # then commit go.mod and go.sum if they changed
go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.16.0 run ./...
go run golang.org/x/vuln/cmd/govulncheck@v1.11.0 ./...
```

The linter's settings, and why a few errors are deliberately left unchecked, are in
[`.golangci.yaml`](../.golangci.yaml). Keep the version numbers here in step with the
workflow.

## Releasing

The release workflow calls `.github/scripts/package-release.sh` for each target.
It includes the executable, README, license, changelog, `go.mod` and `docs/`.
The packaged guides link to Go files and the lint configuration on GitHub at
the release commit. The guides and screenshot work offline.

Run `go test -count=1 -run TestReleaseDocumentation ./internal` to package and
extract both archive formats with a stand-in executable. This test needs Bash,
tar, zip and unzip. It skips when a required tool is missing.

Each change gets a line under `## [Unreleased]` in [CHANGELOG.md](../CHANGELOG.md) as it
lands. Say so when a change alters the database (as `addBalanceColumns` does): `openDB`
upgrades an existing `expenses.db` in place the first time the new version starts, and an
older version may not be able to use it afterwards, so users should back it up first.

There is no version number in the code: the git tag is the version. To release, for
example, 0.2.0:

1. In `CHANGELOG.md`, rename `## [Unreleased]` to `## [0.2.0] - YYYY-MM-DD` with today's
   date, add a new empty `## [Unreleased]` above it, and update the compare links at the
   bottom.
2. Git add, git commit, then tag and push:

   ```bash
   git tag -a v0.2.0 -m "rabbit 0.2.0"
   git push origin main v0.2.0
   ```

Pushing the tag runs `.github/workflows/release.yaml`. It checks that `CHANGELOG.md` has a
dated `## [0.2.0]` section, runs the tests, builds a single binary for Linux, macOS and
Windows on both amd64 and arm64, and creates the GitHub release with those archives, a
`SHA256SUMS` file and the changelog section as its notes. Don't make the release on
GitHub's website: the workflow can't create a release that already exists.

If the workflow fails before the release appears on GitHub, nothing was published: delete
the tag (`git push origin :refs/tags/v0.2.0` and `git tag -d v0.2.0`), fix the problem and
tag again. If the release was created but something in it is wrong, don't retag a version
people may already have downloaded; release the fix as the next version.
