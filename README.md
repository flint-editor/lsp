# lsp

Language servers for [flint](https://flint-editor.github.io/flint): completion lists as you type (`ctrl+space` for
one at once), signature help inside a call (`ctrl+shift+space`), diagnostics in the gutter, the
status bar and the Problems panel (`ctrl+shift+m`, files that are not open too), the hover card,
**Go to Definition** (F12), **Go to Declaration**, **Go to Type Definition**, **Go to
Implementation** (ctrl+F12), **Find All References** (shift+F12, in the Results panel as the
server finds them), call and type hierarchies (shift+alt+h), **Go to Symbol in File** (ctrl+r)
and **in Project** (ctrl+t), **code actions** (ctrl+.: the server's quick fixes, refactorings and
source actions; Auto Fix shift+alt+., Organize Imports shift+alt+o), **Rename Symbol** (F2: the
server says what can be renamed; with flint 0.18 one change across files, files that are not open
changed on disk after you confirm, undone with one Undo; earlier flint opens every changed file
unsaved for you to review), **linked editing** (an HTML tag's name and its closing tag's change
together), **Format Document** (shift+alt+f), Format Selection, formatting as you type (with
flint's `[editor] format_on_type = yes`), Expand and Shrink Selection (shift+alt+Right / Left) and
links under ctrl+hover. One server per
language per project, started when the first document of the language opens, run from the
project folder. Nothing is downloaded: the extension runs the server you already have on your
`PATH`:

| Language | Server | Alternatives for `lsp.ini` |
| --- | --- | --- |
| Go | gopls | |
| Rust | rust-analyzer | |
| TypeScript, JavaScript | typescript-language-server | `vtsls --stdio`, `deno lsp` |
| Python | pyright-langserver | `ty server`, `pylsp`, `basedpyright-langserver --stdio`, `jedi-language-server`, `ruff server` |
| C, C++ | clangd | `ccls` |
| Zig | zls | |
| Lua | lua-language-server | |
| Ruby | solargraph | `ruby-lsp` |
| Dart | dart language-server | |
| Kotlin | kotlin-language-server | |
| Swift | sourcekit-lsp | |
| OCaml | ocamllsp | |
| Haskell | haskell-language-server-wrapper | `haskell-language-server --lsp` |
| Elixir | elixir-ls | |
| Nix | nil | `nixd` |
| Terraform | terraform-ls | |
| YAML, JSON, HTML, CSS | the vscode language servers, yaml-language-server | |

Version 0.3.4 uses flint 0.18.4's compiler-helper confinement and copyable setup commands.
Hold Ctrl (Command on macOS) over a symbol to underline it when the server finds a definition;
click with the same modifier to navigate there.

A missing server shows once in the status bar ("gopls not installed") and offers an **Install
instructions** button. It opens a guide in its own editor tab for that language and operating system, with prerequisites,
commands you can copy into your terminal, and links to the server's official instructions.
**Set Up Language Server** opens the same guide for the current file, or a language picker when
the file has no supported language. **Choose another language** in the guide opens that picker
at any time. The guide follows your configured server, including supported alternatives, and
explains how to retry after installing. A server being on `PATH` does not confirm it started.
Installation is manual; the extension does not run installation commands.

The servers are looked up on your login shell's `PATH`, as flint's terminals see it. flint
before 0.18.3 used its own `PATH` instead, which for an app started from the macOS Dock or Finder
lacks folders such as `~/go/bin` and `/opt/homebrew/bin`; start it with
`open -a flint --env PATH="$PATH"` there. **Restart Language Servers** stops them all and starts them again for the open documents.
Choosing `deno lsp` enables Deno analysis for that language. Explicit settings and initialization
options can disable it.
Compiler-backed servers can take longer on first launch. ElixirLS may download and compile its
runtime; the status stays at starting while it prepares. Kotlin also needs the Kotlin compiler
on PATH so its server can find the standard library.

The setup page includes project prerequisites and copyable build commands. Open the project
root so servers can find dependencies and compiler settings. OCaml needs Dune build information,
Zig compiler diagnostics need a `check` build step, and Xcode projects need a compatible build
server to supply their compiler arguments. Ruff supplies linting and formatting; Jedi supplies
completion and navigation without type checking. Use Pyright, basedpyright or ty for Python
type checking. One server command is selected per language.

For fwcd Kotlin Language Server, initial queries wait for the first document diagnostics to
avoid racing its startup compiler analysis. This wait respects cancellation and process exit,
and falls back after 30 seconds for configurations that disable diagnostics. On macOS, the
SourceKit toolchain view uses in-process SourceKit and the separate `swift-frontend` dependency
scanner, avoiding duplicate compiler classes without changing the installed Xcode toolchain.

The extension follows each server's document synchronization options: full text, incremental
changes or no changes, open/close notifications, and save notifications with optional text.
A delayed server receives the latest document text when it becomes ready. Refreshes finish
before pending saves, and requests whose document changes before transmission are suppressed.
Positions convert between flint's byte columns and UTF-16 units; a server selecting another
position encoding is rejected with a status message.

Interactive commands and deferred code actions retain open-document snapshots before execution or resolution. If typing changes
any edited target, the host rejects the edit. Edits already returned with an action retain their
versions from the initial request, including time spent waiting in the picker. A deferred edit for a file without a prior snapshot
is rejected; open that file before selecting the action. Sequential command callbacks advance only
the snapshots for their successfully applied changes. A failure rejects the remaining callbacks.

## Install in flint

1. Click the **extensions button** in flint's title bar (or open the Extensions page from the command
   palette).
2. Choose **Install from GitHub…** and enter `flint-editor/lsp` (the repository URL
   `https://github.com/flint-editor/lsp` works too; `flint-editor/lsp@vX.Y.Z` pins a version).
3. flint downloads the latest release's archive for your system, checks it against the release's
   `sha256sums.txt`, shows the version and what the extension asks to do, and asks. Click
   **Add extension**.

Or find it under **Browse** on the Extensions page: it is listed in the
[flint-editor/extensions](https://github.com/flint-editor/extensions) index. Without network access,
download `lsp-TARGET.tar.gz` for your system (`linux-x86_64`, `macos-arm64` or `windows-x64`) from
the [latest release](https://github.com/flint-editor/lsp/releases/latest) and use **Install from
archive…**.

It is installed into `~/.config/flint/extensions/flint-editor/lsp/` (`%APPDATA%\flint\extensions\flint-editor\lsp\`
on Windows). **Remove** on its page uninstalls it.

## Updates

flint checks for extension updates once a day. A version listed in the
[flint-editor/extensions](https://github.com/flint-editor/extensions) index is installed by itself
when it asks for no more access than the installed one; otherwise its page offers **Update**.
Releasing a new version here is enough: the index picks it up within the hour (see Releasing).

## What flint is asked for

Each server says what it can do, and the extension tells flint which kinds each file pattern is
really served for: a language whose server is missing or turned off is not asked at all (F2 then
renames the file, and another extension may format it), a running server is asked only for what
it declared or registered, and formatting as you type triggers on the characters the running
servers asked for. A language whose server has not started yet keeps its patterns until it does.

Long answers stream: references, implementations, definitions, workspace symbols and hierarchy
calls show as the server sends partial results, its progress shows on the request, and flint
withdrawing a request (Escape, a new query) cancels it on the server. Diagnostics carry their
codes, links, tags and related places into the Problems panel, and code actions get back the
diagnostics they are about by id. Code actions are listed by kind with the server's preferred
fix and disabled reasons; actions the server resolves lazily are resolved when chosen. An
action's server command is a reference to the extension's runtime command `lsp.exec`: flint runs
it after the action's edit, and the extension sends the command to the server, whose edits come
back as one apply request each (flint builds without `command-args` get the command run by the
extension when the action is chosen). Hover text and documentation are Markdown where flint
renders it, else plain text. Servers that offer diagnostics on request are asked for an open
document's after it changes.

## Workspace edits, file operations, linked editing (flint 0.18)

Version 0.3.0 requires flint 0.18 for these and the SDK v1.4.0 (protocol 1.1's features
`workspace-edits`, `file-operations`, `reveal` and `linked-editing`); with an earlier flint the
extension behaves as 0.2. A server's workspace edit (a rename, a code action's edit, the edits
a server command asks for with `workspace/applyEdit`) goes to flint as one transaction through
the SDK's `NormalizeOrdered`: LSP's ordered `documentChanges` mapped onto flint's phases (an edit
after a rename names the file before it, repeated edits of a file become one), files that are
not open converted from the bytes on disk and sent with their `fnv1a64` hash (flint refuses the
edit when the file changed since), created, renamed and deleted files (`resourceOperations`
create, rename, delete; `failureHandling` transactional), the rename's new name or the action's
title as the label, and a change annotation that needs confirmation asking flint for its
confirmation list. `workspace/applyEdit` is answered with `applied`, `failureReason` and
`failedChange` (the `documentChanges` index flint or the conversion refused). After an edit that
created, renamed or deleted files is made, servers that asked for them (`fileOperations`
didCreate, didRename, didDelete, static or registered) get `workspace/didCreateFiles`,
`didRenameFiles` and `didDeleteFiles`; for a rename answer, which flint makes without telling
the extension, once the disk shows it. The `will…` requests are not sent: they are for renames
the user makes, which flint does not report to extensions.

Linked editing asks the server's `textDocument/linkedEditingRange` for `[provides] linked`
files (`*.html *.htm *.xml *.jsx *.tsx *.vue`); a `wordPattern` that is one character class
becomes the characters flint lets you type in the ranges, another keeps flint's default.
`window/showDocument` opens the file in flint with the selection and reveals it; external
documents and other schemes are refused, and flint always activates the tab it opens.

## Workspace folders

With flint's workspace folders (a window with several folders), every folder is a workspace folder
of the servers: `initialize` names them all (`rootUri` the primary one), `workspace/workspaceFolders`
answers them and `workspace/configuration` may name resources in any of them. As the extension
reads the project, flint restarts it when the folders change, and the servers start again with the
new set; a server that is told of changes while it runs (`changeNotifications`, or a registration)
gets `workspace/didChangeWorkspaceFolders`.

## Folding, semantic colors, inlay hints, code lens, highlights and colors

With flint 0.18 (protocol 1.1) the server's folding ranges replace flint's indentation ranges, its
semantic tokens color the code by meaning (the server's legend is registered with flint; deltas are
applied here and flint gets the whole array in byte columns), its inlay hints show inside lines
(a part with a location is a place to go; the hint's text edits are made by a double click), its
code lenses show above lines (a click runs the lens's command through `workspace/executeCommand`,
as a code action's command runs), the places of the symbol under the cursor are marked, color
swatches come from `textDocument/documentColor`, a new color written through
`textDocument/colorPresentation`, and `textDocument/inlineCompletion` shows as ghost text after the
cursor (Tab takes it; a snippet's placeholders become their text).

## Source actions before saving

Enable source kinds in flint's Settings, such as `source.organizeImports source.fixAll`, to run
code actions before formatting and writing. The source phase has one total timeout. Save Without
Formatting bypasses it, and Cancel Save leaves the document unsaved. Typing during the phase
saves the latest text and skips further automatic transforms.

The bridge requests each precise source kind over the whole document, resolves deferred actions
when the server supports resolution, and re-queries after each action using the updated text.
Only the saving document may change. Numeric LSP edit versions are checked against the server's
synchronized version, separately from flint's version. A stale, foreign or unsupported edit stops
the source phase and lets the host continue to formatting and saving with a warning.

Server commands are serialized per language. Their apply-edit requests are registered in reader
order, applied and synchronized before acknowledgement, and drained before the command finishes.
Command-based source actions use a fresh server session after each command. A source batch also
retires any session that previously executed a command. This prevents delayed command edits from
joining a later save; it adds server startup time. Edit-only source actions reuse the session.
Edits arriving outside an active command are refused.

## The Language Servers page

With the flint in flint-personal (feature `lsp-servers`) the extension sends flint the list of servers it
knows for the window, a moment after anything in it changes: languages that share a command are one
row (TypeScript and JavaScript), and a row is listed when `lsp.ini` names it, it runs or ran, or its
program is on the `PATH`. The alternatives this README lists that are on the `PATH` and not in use
are rows too (`found`), until **Ignore** (kept in `$FLINT_STATE/lsp-ignored`).

Each row has its state (`running`, `idle`, `starting`, `off`, `failed`, `missing`, `found`), the
version the program prints (`--version`; gopls `version`), and where it comes from. When flint agrees
`lsp-processes`, a row also names the server's process while it runs and its log: the server's error
output and its `window/logMessage` and `window/showMessage` messages go to
`$FLINT_STATE/logs/PROGRAM-LANGUAGE-HASH.log` (HASH names the project). The log is emptied when the
server starts and again in place once it passes 16 MiB. The page shows the pid and memory and opens
the log with **Show log** (`servers_log.go`). The versions on
offer come from [mason-registry](https://github.com/mason-org/mason-registry), the recipes
mason.nvim installs from, looked for when the kept copy (`$FLINT_STATE/mason-registry.json`) is a day
old, then daily. A server is matched to a package by its program; when the package's version is
newer the row says so.

Against supply-chain attacks nothing newer than a week is installed. The extension never takes the
registry's newest release but the newest one published at least 7 days ago (its tag is kept in
`mason-registry.json.release`): every version it names had been out a week, and so had every
recipe, so a hijacked release or a bad recipe has a week to be noticed and pulled first. Its
`registry.json.zip` must match the SHA-256 GitHub lists for it, or it is refused.

The page's Browse is the catalog the extension sends (`lsp-catalog`): the registry's LSP packages for
the languages it serves, each `available`, `installed`, or `unsupported` with the reason (no file
for this system, an archive it cannot unpack, or a program the run list does not name).

The page's actions arrive as `0 lsp-action ACTION ID`, and each change is a line of `lsp.ini`:

- **Turn off / on**: `LANGUAGE = off`, or the line removed again; that language's server restarts,
  the others keep running.
- **Restart**: the row's languages only.
- **Use** (a found server): `LANGUAGE = COMMAND`.
- **Update / Install**: the package's newest version into `~/.flint/servers/NAME/VERSION` (flint's home's folder of servers, `$FLINT_SERVERS`, shared by every project; what an earlier version put in `$FLINT_STATE/servers` moves there once, and `lsp.ini`'s paths with it), then
  `LANGUAGE = that program` with the row's arguments. GitHub releases are downloaded and unpacked
  here (zip, tar.gz and single .gz files; .xz is not supported yet); `go install`, `cargo install`,
  `npm install` and a Python venv with pip do the others, which is why the run list names `npm`
  and `python3`. The installed program must still be one the run list names to start.

What an install pulls in is held to the same week where the tool allows it: a GitHub release file
must match the SHA-256 GitHub lists for it (skipped only when GitHub lists none); npm resolves every
dependency as it stood a week ago (`--before`); cargo builds with the crate's own lockfile
(`--locked`); pip takes only files uploaded a week ago when its version has `--uploaded-prior-to`
(older pips take the newest dependencies); `go install` checks modules against the Go checksum
database as always.

## Settings

`$FLINT_STATE/lsp.ini` (flint shows the folder in Settings > Extensions) overrides a server
command per language, by flint's grammar name:

```ini
[servers]
Python = ty server
Go = gopls -remote=auto
```

Use `off` to disable a server, such as `Rust = off`. Commands must contain an executable, and
flint's sandbox starts only the programs the manifest's `run` list names: the servers and
alternatives in the table above, and the other servers mason-registry has for these languages
(`servers_commands.go`, which also holds the arguments each is started with; the Language Servers
page installs them). Any other program shows "not allowed to start" in the status bar; open an
issue to have it added.
For arguments or paths containing spaces, use a JSON string array:

```ini
[servers]
Go = ["gopls", "-remote=auto"]
```

`$FLINT_STATE/settings.json` supplies server settings and initialization options. Defaults apply
to every language; a language's settings merge into them recursively. A `null` value overrides
a default value. Language initialization options replace the default options as a whole.

```json
{
  "defaults": {
    "settings": {},
    "initializationOptions": {}
  },
  "languages": {
    "Go": {
      "settings": {
        "gopls": { "gofumpt": true }
      }
    }
  }
}
```

**Reload Language Server Settings** reloads `settings.json` and notifies running servers.
Servers still starting receive the latest settings before becoming ready. Initialization
options and changes to server commands take effect with **Restart Language Servers**. An
invalid reload keeps the previous settings. An invalid restart configuration keeps the running
servers. A missing file uses defaults. Both configuration files have a 1 MiB limit.

Servers can request configuration sections, including dotted sections such as `gopls.hints`,
and the current workspace folder. Unknown sections and unknown resource scopes return `null`
in their matching response positions. Unsupported server requests receive a method error.

Work progress appears in the extension's status text. When several languages report progress,
the most recently updated live operation appears; ending it restores the next live operation.
**Cancel All Language Server Work** sends cancellation for every live operation marked
cancellable. The server decides when cancellation completes. Progress from a replaced server
cannot overwrite its replacement's status.

Language services follow the server's advertised capabilities. Servers may also register or
remove any of them (hover, completion, signature help, the definition-likes, references,
symbols, code actions, rename, formatting, hierarchies, selection ranges, links and diagnostics
on request) while running. Registrations can select documents by language, URI
scheme and path glob, including relative patterns. Invalid batches are rejected together.
There are at most 256 registrations and 1 MiB of registration options per server. Removing a
registration suppresses queued queries before the removal acknowledgement; requests already
written can finish. An independent static capability remains active.

## Linters beside a language's server

A language has one server of its own, which answers hover, completion, navigation, rename and
formatting. `lsp.ini`'s `[extra]` names more servers that run beside it and add only their
problems and the fixes for them: linters with a language-server mode.

```ini
[extra]
TypeScript = oxlint --lsp
JavaScript = oxlint --lsp
TypeScript = biome lsp-proxy
```

A line per server, the command written as in `[servers]`; `off` before the command keeps the line
and does not start it. The Language Servers page writes these lines: installing oxlint, biome,
eslint's server, rubocop, tflint, golangci-lint-langserver, harper-ls and the others
`servers_commands.go` lists as `besideServers` adds them here instead of replacing the language's
server, and their rows say "beside the language's server".

Nothing is listed twice:

- **Problems** are one per range. The language's own server's stay as they are; an extra's problem
  on a range the language's server already reports is left out, and of two extras on one range
  the more severe stays. When the language's server stops reporting a range, the extra's shows.
- **Fixes** from the extras follow the language's own in the list; one with a title already
  there is left out. Only fixes that edit the document are taken (not server commands or edits to
  other files).
- **Hover, completion, navigation, rename and formatting** are never asked of an extra.

An extra is sent each open document whole (`didOpen`, then `didChange` with the full text, and
`didSave`), and reports on open documents only.

One thing is not prevented: a linter that is also in use on the Formatters & Linters page
(`flint-editor/format`) reports twice, once from each extension, because flint's sandbox keeps
one extension from reading another's settings. Use a linter in one of the two places. (The check
is written, `lintersInUse` in `extras.go`, and takes effect once an extension may read that file.)

## Server reliability

Requests have deadlines. Completion and language features use deadlines shorter than the
editor's own wait; initialization, hover and server commands wait at most 15 seconds. Timed
out requests release their pending state and send best effort `$/cancelRequest` notifications.
A server can have at most 256 pending requests.

Messages are limited to 8 KiB of headers and 16 MiB of JSON, with request IDs limited to
4 KiB and method names to 4 KiB. Configuration responses are checked cumulatively before building the full response. Invalid framing or JSON-RPC
messages end the server connection and show the reason in its status. Writes wait at most two
seconds. If a server stops reading its input, the extension stops it and releases pending work.
Use **Restart Language Servers** after correcting a server failure.

Exited servers are reaped immediately. The reader drains final responses before closing the
connection, with a 500 ms limit for pipes held open by descendant processes.

## Needs

Documents: write (completion, code actions, rename and formatting can edit documents).
Project: write, for compiler outputs, indexes and dependency metadata. Network: yes, for package
and schema resolution and build-tool coordination. The run list names the servers and their
runtime helpers (Node, Java, Ruby, Dune, GHC, Swift, Zig, Elixir and shell utilities). `@build`
permits compiler-generated programs in the extension cache and writable project, such as Swift
package manifests and Cargo build scripts. The user's other home files remain inaccessible.

Rustup toolchains require a flint build that passes `RUSTUP_HOME` and permits the selected Rust
installation. Flutter's Dart server runs directly from its bundled Dart SDK. On macOS, Swift uses
the matching in-process SourceKit library from Xcode, with generated interfaces in extension
state. OCaml uses the tools alongside the selected `ocamllsp`; build the Dune project before
expecting compiler diagnostics. Zig type errors require a `check` step in `build.zig` and a save,
as described in the [ZLS guide](https://zigtools.org/zls/guides/build-on-save/).

## Build and test

`tests/run.sh [FLINT]` builds the extension and a fake language server, points the extension at
the fake through `lsp.ini`, lays everything out as flint installs it and runs `tests/basic.txt`
headlessly: diagnostics, marks following an edit, incremental sync agreeing with the editor,
hover, go to definition, configuration callbacks, reloads, progress and cancellation;
`tests/lang.txt` and `tests/lang11.txt` the language features, including the provider scope,
references with a partial result, declaration, implementation, prepare-rename, Auto Fix, Format
Selection, formatting as you type, the call hierarchy and the Problems store; `tests/linked.txt`
linked editing in an HTML document; `tests/folders.txt` two workspace folders and a third added.
The Go tests drive
each protocol 1.1 mapping through the real SDK against an in-process fake flint and fake server
(`harness_test.go`). Releases are built by the reusable workflow from
`flint-editor/extension-template`.


The native gate also runs `tests/source-actions.py`: sequential edits, source-kind filtering,
resolution, command reply/edits ordering, fresh command sessions, duplicate action handling,
versions, foreign edits, cancellation, timeout and typing during a save.

## Releasing

1. Raise `version` in `extension.ini` (for example `version = 1.2.3`) and commit it to `main`.
2. Tag that commit with the same version and push the tag:

   ```sh
   git tag v1.2.3
   git push origin v1.2.3
   ```

The release workflow (`.github/workflows/release.yml`) runs the tests, cross-compiles the program
(`CGO_ENABLED=0`, `GOOS/GOARCH` linux/amd64, darwin/arm64, windows/amd64) for each target the
manifest's `run.TARGET` names, puts it at that path, packs each target's folder as
`lsp-TARGET.tar.gz` (the extension's files at the top level, no links) and publishes them with
`sha256sums.txt` and a build attestation. The workflow fails when the tag is not `v` + the manifest's `version`.

Within the hour the [flint-editor/extensions](https://github.com/flint-editor/extensions) index's
`bump` workflow pins the new release (its tag, commit and archive digests) and publishes a new
index, and every flint that has the extension installed updates to it on its next daily check.
