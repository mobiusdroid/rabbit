# Developing rabbit

## Setup

Install the Go version named in [`go.mod`](../go.mod), clone the repository, and run the
app from the project directory:

```bash
go run .
```

It serves on <http://127.0.0.1:8080> and only accepts connections from this machine.

The database is `expenses.db` in whichever directory you run the app from. It is created if
missing and is ignored by git, so your real data never ends up in a commit.

`internal/templates/` and `internal/static/` are built into the binary with `//go:embed`,
so after editing them, stop and rerun `go run .` (a browser refresh alone shows the old version).

## Tests

```bash
go test ./...                    # the whole suite
go test -race ./...              # what CI runs; catches data races
go test -run Budget ./...        # just the tests whose names match
```

Each test opens its own throwaway database in a temporary directory, so the tests never
touch your `expenses.db`.

`internal/architecture_test.go` fails if a function, route, table, template or static file is in the
code but not in the diagram in [ARCHITECTURE.md](ARCHITECTURE.md), or the other way round.
When you add or remove one, update the diagram in the same change.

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
