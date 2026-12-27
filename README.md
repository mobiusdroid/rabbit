# rabbit

[![ci](https://github.com/mobiusdroid/rabbit/actions/workflows/ci.yaml/badge.svg)](https://github.com/mobiusdroid/rabbit/actions/workflows/ci.yaml)
[![Go version](https://img.shields.io/github/go-mod/go-version/mobiusdroid/rabbit)](https://github.com/mobiusdroid/rabbit/blob/main/go.mod)
[![MIT license](https://img.shields.io/badge/license-MIT-green)](https://github.com/mobiusdroid/rabbit/blob/main/LICENSE)

rabbit is a personal expense tracker written in Go. Run one executable, open
the page in your browser, and keep your expenses in a local SQLite file.

I started rabbit as a Django project and rewrote it in Go.
Just a pet project, hence the name "rabbit" :)

## What you can do

- Add expenses, organize them into categories, and edit them in place.
- Set a monthly budget and see how much you have left or how far over you are.
- Switch between the current month and the previous 11 months.
- Compare spending by category and against your budget over the past year.

Reading this in a release archive? See the [online README](https://github.com/mobiusdroid/rabbit#readme)
for the screenshot and linked guides.

![Rabbit showing fictional December spending of $874.65 against a $1,100 budget and a chart of all 12 months](docs/rabbit.png)

## Download and run

Open [GitHub Releases](https://github.com/mobiusdroid/rabbit/releases) and
expand **Assets** for the version you want. Match the end of the archive name
to your operating system and processor. You don't need Go or a separate
SQLite installation.

| System | Intel or AMD 64-bit | ARM64 | Run |
|---|---|---|---|
| Linux | `linux_amd64.tar.gz` | `linux_arm64.tar.gz` | `./rabbit` |
| macOS | `darwin_amd64.tar.gz` | `darwin_arm64.tar.gz` (Apple silicon) | `./rabbit` |
| Windows | `windows_amd64.zip` | `windows_arm64.zip` | `.\rabbit.exe` in PowerShell |

1. Extract the archive and open a terminal in the folder containing `rabbit`
   or `rabbit.exe`.
2. Run the command for your system above. Leave the terminal open and visit
   [http://127.0.0.1:8080](http://127.0.0.1:8080).
3. Choose a month, set a budget if you like, and add your first expense.
   You can use **Uncategorized** until you create your own categories.

Press **Ctrl+C** in the terminal to stop rabbit. Closing the browser tab leaves
the server running.

> **Using a release?** Check the [changelog](CHANGELOG.md) for your version.
> The `-port` flag, automatic migration backups and the 10-second grace period for pending
> requests on shutdown are in the source tree and weren't part of v0.2.0.

### Choose a different port

If port 8080 is busy, run `./rabbit -port 9090` or `.\rabbit.exe -port 9090` in PowerShell
and open [http://127.0.0.1:9090](http://127.0.0.1:9090). Use a port from 1 to
65535. You can combine `-port` with `-db`. If rabbit can't reserve the port,
it exits before touching your database or backup.

## Privacy and storage

rabbit listens only on `127.0.0.1` and serves its own scripts and styles.
It works offline and doesn't send your expenses to an external service.
There's no login, so anyone who can access the local server can view and
change your expenses.

The terminal prints the database path at startup. By default, rabbit creates
`expenses.db` in the following directory.

| System | Default directory |
|---|---|
| Linux | `$XDG_DATA_HOME/rabbit/` if set to an absolute path, otherwise `~/.local/share/rabbit/` |
| macOS | `~/Library/Application Support/rabbit/` |
| Windows | `%AppData%\rabbit` |

### Choose a different database

Use `-db` to open an existing file or create a new one. To try rabbit with a
separate database in the current folder, run the command for your system.

**Linux or macOS**

```sh
./rabbit -db ./demo.db
```

**Windows PowerShell**

```powershell
.\rabbit.exe -db .\demo.db
```

Use the same path next time to reopen that database. If your expenses appear
to be missing, check the path printed at startup.

**Upgrading from v0.1.0?** That version kept `expenses.db` in the directory
where you started rabbit. Stop the old app and back up that file. Copy it to
the new default directory or point `-db` at the old file. Avoid overwriting a
database you already use.

### Migration backups and recovery

Before a schema upgrade, rabbit saves **one backup per database** beside the
original and logs its path. For `expenses.db`, the backup is
`expenses.db.pre-migration.bak`. The next migration replaces it. Creating a
database and ordinary restarts leave it alone. If the backup fails, startup
stops before the schema changes.

To recover, stop rabbit and copy the backup to a new filename. From the
executable's folder, replace the example backup path with the path from the
log and choose an unused name for the copy.

**Linux or macOS**

```sh
cp -i "/path/to/expenses.db.pre-migration.bak" ./recovered.db
./rabbit -db ./recovered.db
```

**Windows PowerShell**

```powershell
Copy-Item -LiteralPath "$env:APPDATA\rabbit\expenses.db.pre-migration.bak" -Destination .\recovered.db -Confirm
.\rabbit.exe -db .\recovered.db
```

Use the previous rabbit version if you want to keep the old schema. The new
version will upgrade the copy. The backup contains only data saved before
the migration, so keep regular backups of your own for newer expenses.

## Build from source

Install Git and the Go version listed in [go.mod](go.mod), then run the
following commands.

```sh
git clone https://github.com/mobiusdroid/rabbit.git
cd rabbit
go build .
```

Start the executable using the command for your system above, or run
`go run .` directly from the repository.

## Development

Run `go test ./...` for the default suite. The [development guide](docs/DEVELOPMENT.md)
covers setup, [performance benchmarks](docs/DEVELOPMENT.md#performance-benchmarks)
and [browser tests](docs/DEVELOPMENT.md#browser-integration-tests) with headless
Chrome or Chromium. See [Architecture](docs/ARCHITECTURE.md) for the request
flow, database schema and project layout.

## License

rabbit is available under the [MIT License](LICENSE).

## AI Disclosure

I wrote about 70% of the Go code and the templates. I used Claude Code and Codex for the tests, docs in the docs folder, assistance with the workflow scripts, docstrings, some coding tasks I didn't feel like handling myself, and a few code reviews.