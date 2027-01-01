<p align="center"><img src="resources/icon.png" width="120" alt="VSGO"></p>

<h1 align="center">VSGO</h1>

<p align="center">A quiet, native code viewer and light editor.<br>Read code, follow symbols, make small changes — without turning into an IDE.</p>

<p align="center">
  <a href="https://github.com/wurenrumian/vsgo/releases/latest">Download</a> ·
  <a href="CHANGELOG.md">Changelog</a> ·
  <a href="docs/ARCHITECTURE.md">Architecture</a> ·
  <a href="CONTRIBUTING.md">Contributing</a>
</p>

![VSGO editing Go source with the explorer, breadcrumbs, sticky scroll and minimap](assets/readme/editor.png)

VSGO is a desktop code editor for Windows, macOS and Linux, written in Go on [MyGo](https://github.com/egoist/mygo) and drawn with native UI — no Electron, no embedded browser. Its layout follows the classic VS Code shape: activity bar, sidebar, tabs, editor groups and status bar, with a command palette and the familiar shortcuts. What it deliberately leaves out is the IDE machinery: no built-in terminal, debugger, plugin marketplace, Vim mode or merge editor. It is built for the part of the day spent reading code, jumping between definitions, reviewing a diff and making a small edit.

It also opens single files on their own. A double-click or `vsgo <file>` gives a lightweight window with just that file, its parent folder available as a workspace, and nothing else restored on top of it.

## Features

- **Local, SSH and WSL workspaces**: open a local folder, connect to a remote host, or connect to a Windows Subsystem for Linux distribution. Over SSH, files travel over SFTP; Git, project search and language servers run on the remote machine. The SSH panel imports hosts from `~/.ssh/config`, verifies host keys with fingerprints, browses remote folders, keeps the session alive, reconnects after a drop, and shows a persistent remote badge in the status bar. WSL needs no server or login: pick a distribution from the panel (or `Remote: Connect to WSL…`), and files, Git, search and language servers run inside the distribution with its own POSIX paths.
- **Reading and navigation**: clickable breadcrumbs with a sibling-symbol menu, sticky scroll that keeps the enclosing function or type at the top, an optional minimap, Go to Definition, Find References, document symbols, bracket matching and folding. Long files scroll smoothly; a large file is shown read-only in a bounded preview instead of freezing the window.
- **Editor**: split the editor into up to four nested groups, drag tabs between groups or onto an edge to split, open a file to the side with `Ctrl+Enter` or `Ctrl+\`, and keep independent cursors and scroll positions per group. Tabs can be pinned or previewed. There are multiple cursors, column guides, soft wrap, per-project sessions, and Markdown, Mermaid and image previews.
- **Language intelligence**: LSP servers per language with a fallback chain — gopls for Go, ty for Python, vtsls for TypeScript, clangd for C/C++, Roslyn for C#, jdtls for Java. Diagnostics, hover, completion, definition, references, formatting, rename and outline all use the server that is actually running, locally, over SSH or inside WSL.
- **Search and replace**: project-wide search through `rg`, with case, whole-word and regex toggles, include/exclude globs, match highlighting, unsaved-buffer matching, grouped results and keyboard flow. Search keeps a history of recent queries, replace shows a per-result preview before anything is written, and results open in a side pane or floating preview tab with animated jumps. Search and replace share one RE2 dialect, with an inline error for patterns it cannot compile.
- **Git**: stage and unstage whole files or individual hunks, commit and amend, discard changes, fetch/pull/push, create and delete local or remote branches, inspect the commit graph in a dedicated animated Git Graph tab with a commit inspector, blame, worktrees and submodules, and open a three-way view for conflicted files. Everything runs on the machine that owns the project — local or remote.
- **Commanding**: `Ctrl+P` quick open (`>` commands, `@` symbols, `:` line numbers), `Ctrl+Shift+P` command palette, a searchable Keyboard Shortcuts page with By Command and By Key views, conflict markers, per-row reset and Reset All, a Problems panel, a persistent error center and `keybindings.json` that reloads when edited.
- **Settings**: theme follows the system or is locked to dark or light, UI and editor font sizes and families, interface density, column guides, Mermaid preview, auto save, restore-last-project, SCM scope and more. Settings are edited in a schema-driven page or directly in `settings.json`; a project can override a supported subset in `.vsgo/settings.json`, including over SSH or WSL.
- **Windows and sessions**: one project per window; several editor windows share one process, so a file can be opened in a satellite window without duplicating buffers or LSP servers. Project shortcut chips can be reordered. Closing and reopening restores the open files, active tab and expanded folders.
- **Updates**: the updater uses Ed25519-signed manifests and delta packages. Checking is manual by default — `Help: Check for Updates…`, the button in Settings, or the `↑ vX.Y.Z` badge in the status bar. Automatic checking and downloading are opt-in. After an update, the first launch offers What's New.
- **From the command line**: `vsgo <file>`, `vsgo <dir>`, `vsgo file:line:col`, `vsgo -n` for a new window, `vsgo://open?path=…&line=…` deep links and single-instance forwarding. Repeated launches from one terminal always produce a visible result: the file opens in its project, joins a matching editor window, or opens a new lightweight window.

## Screens

![Project search with highlighted results](assets/readme/search.png)

*Project search, with replace previews and a result opened beside it.*

![Quick open across the project](assets/readme/picker.png)

*Quick open: files by name, or `>` for commands and `@` for symbols.*

![Settings page](assets/readme/settings.png)

*Settings, schema-driven, with user and per-folder scope.*

## Install

Download the latest build from [Releases](https://github.com/wurenrumian/vsgo/releases/latest). Every release is built from its tag by the release workflow.

- **Windows**: `vsgo-setup-<version>-amd64.exe` installs for the current user without administrator rights. `vsgo.exe` is a portable build.
- **macOS**: `vsgo-<version>-arm64.dmg` (Apple Silicon), or the `.pkg`. The build is not Apple-notarized yet, so the first launch may need System Settings › Privacy & Security › Open Anyway.
- **Linux**: `vsgo_<version>_amd64.deb`, `vsgo-<version>-1.x86_64.rpm`, or the portable `vsgo-<version>-linux-amd64.tar.gz`.

Windows is the platform VSGO is developed and used on daily. macOS and Linux packages are built and smoke-tested by CI; if something looks wrong on either, an issue with the window size and desktop is welcome.

### Verify a download

Each release publishes `SHA256SUMS-windows.txt`, `SHA256SUMS-macos.txt` and `SHA256SUMS-linux.txt`. On Windows:

```powershell
Get-FileHash .\vsgo-setup-2.6.0-amd64.exe -Algorithm SHA256
```

On macOS or Linux:

```sh
sha256sum -c SHA256SUMS-linux.txt
```

### Build from source

Go is the only requirement; the version in `go.mod` is the supported one.

```sh
git clone https://github.com/wurenrumian/vsgo.git
cd vsgo
go tool mygo build   # build/windows-amd64/vsgo.exe on Windows
go tool mygo dev     # development build with reload
```

On macOS the output is an `.app` bundle under `build/macos-*/`; on Linux it is a native binary plus the packages MyGo can produce for the host.

## Development

```sh
go test ./... -count=1            # full suite (slow)
go test ./internal/app -run 'Search|Git' -count=1
go run ./tools/testshard -n 4 ./internal/app -short   # shard the slow app package
go vet ./...
go tool mygo vet .
go tool staticcheck ./...
gofmt -l .                        # must be empty
```

The app package is the slow one. Day to day, run the affected package with a `-run` filter; use the sharded runner or CI for a full pass. Test layers and known flakes are described in [docs/TESTING.md](docs/TESTING.md).

UI screenshots are generated headlessly, without opening a window:

```sh
VSGO_SHOT=shot.png go test ./internal/app -run TestScreenshotUI -count=1
VSGO_REPO_DIR=$PWD VSGO_VIEW=editor VSGO_MINIMAP=1 \
  VSGO_SHOT=assets/readme/editor.png go test ./internal/app -run TestScreenshotUI -count=1
VSGO_GALLERY=gallery go test ./internal/app -run TestScreenshotUI -count=1
```

`VSGO_VIEW` accepts `editor`, `search`, `picker`, `settings` and `keybindings` when `VSGO_REPO_DIR` is set; `VSGO_GALLERY` captures the welcome, explorer, search, source control, problems, errors, SSH, settings, commands and keybindings states as a set.

Layout:

| Path | |
|---|---|
| `main.go`, `internal/launch` | the executable, launch flag & `:line[:col]` classification, single instance, `vsgo://` deep links |
| `internal/app` | the native UI: shell, editor wiring, SCM, search, SSH and WSL panels, settings, themes |
| `internal/settings` | settings model, schema, atomic split files, three-way merge |
| `internal/keybindings` | keybindings.json model, format-preserving raw array I/O, chord parsing and conflicts |
| `internal/langid` | extension → LSP languageID table shared by buffers and lsp |
| `internal/lsp` | language server processes, JSON-RPC, document sync, navigation |
| `internal/gitsvc` | Git on the project's machine: status, hunks, branches, worktrees, blame |
| `internal/transport` | the project's machine: local `os/exec`, SSH (SFTP + Exec) or WSL (`\\wsl.localhost` files + `wsl.exe` exec) |
| `internal/workspace`, `internal/buffers` | project tree and open documents |
| `internal/bg`, `internal/procutil`, `internal/locales` | background goroutine guard, Windows no-window subprocesses, en/zh-Hans i18n catalog |
| `docs/` | contracts, architecture and testing notes |

## Environment variables

| Variable | |
|---|---|
| `VSGO_PROJECT` | Open this local directory at startup. |
| `VSGO_THEME` | Force `dark`, `light` or `system`, overriding the saved theme. |
| `VSGO_NEW_INSTANCE` | `1` skips the single-instance lock; without it, a second launch forwards its paths to the running window. |
| `VSGO_SETTINGS` | Redirect the settings file, for tests and portable profiles. |
| `VSGO_KEYBINDINGS` | Redirect the keybindings file (`keybindings.json`). |
| `VSGO_REPO_DIR` | Use a real repository as the fixture for `VSGO_SHOT` / `VSGO_GALLERY` screenshots. |
| `VSGO_SHOT`, `VSGO_GALLERY`, `VSGO_VIEW`, `VSGO_MINIMAP` | Screenshot output, view selection and minimap toggle, as above. |

## License

[MITNC-1.0 (MIT + NO CLAUDE)](LICENSE)
