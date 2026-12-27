## rabbit

[![ci](https://github.com/mobiusdroid/rabbit/actions/workflows/ci.yaml/badge.svg)](https://github.com/mobiusdroid/rabbit/actions/workflows/ci.yaml)
[![Go version](https://img.shields.io/github/go-mod/go-version/mobiusdroid/rabbit)](https://github.com/mobiusdroid/rabbit/blob/main/go.mod)
[![MIT license](https://img.shields.io/badge/license-MIT-green)](https://github.com/mobiusdroid/rabbit/blob/main/LICENSE)

Track monthly expenses with this simple app written in Go.

WIP. Revamping an old Django project and re-writing it in Go. This will eventually be a standalone app.

go run .

Your data is saved in `expenses.db` in your user data directory: `~/.local/share/rabbit/` on Linux, `~/Library/Application Support/rabbit/` on macOS and `%AppData%\rabbit\` on Windows. The app prints the full path when it starts. To use a different file, add `-db path/to/file.db`.

Version 0.1.0 kept `expenses.db` in the directory you ran it from. To keep using that data, stop the app and copy the file to the new location.

or build:

go build

Run the default tests with `go test ./...`. The optional [browser integration tests](docs/DEVELOPMENT.md#browser-integration-tests) use Go and headless Chrome or Chromium.

Just a pet project, hence the name "rabbit" :)

## AI Disclosure

I wrote about 70% of the Go code and the templates. I used Claude Code and Codex for the tests, docs in the docs folder, assistance with the workflow scripts, docstrings, some coding tasks I didn't feel like handling myself, and a few code reviews.