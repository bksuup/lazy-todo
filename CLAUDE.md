# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Commands

```sh
go build -o todo .                 # binary; /todo and /golang-todo are gitignored
go test ./...                      # all tests
go test -run TestTUIVimMotions .   # one test
go run . --db /tmp/scratch.db      # run against a throwaway DB (or TODO_DB=...)
```

Go 1.26+. SQLite is `modernc.org/sqlite` (pure Go, no CGO). UI is Bubble Tea / Bubbles / Lip Gloss **v2** (`charm.land/...` import paths, `tea.KeyPressMsg`, `tea.View`), not the older v1 APIs.

## Architecture

Single `main` package, interactive-only (no subcommands):

- `main.go` — parses the `--db` flag (stdlib `flag`); resolves the DB path (`--db`, `TODO_DB`, else `<UserConfigDir>/todo/todo.db`), opens the `Store`, runs the Bubble Tea program.
- `store.go` — all persistence. `Store` wraps `*sql.DB`.
- `tui.go` — one `model` with a `mode` enum (`browsing`, `editing`, `naming`, `confirming`, `choosing`, `prioritizing`, `helping`) dispatching in `Update`. The UI is a single org-mode style list: `reload` rebuilds `rows` (group headings with `t == nil`, then todos) from the store, applying `folded` groups; `cur` indexes `rows`. `render` stacks the list + modeline, an optional popup (form/help, sized by `split`) + modeline, and a minibuffer line; `fit` pads/cuts each block. No Bubbles list components.
- `vim.go` — vim normal/visual-line editing for the add/edit form. Pure rune-slice helpers (`motion`, `operate`, `deleteLines`) plus `model` methods that read/write the focused field via `text()`/`setText()`.

### Store invariants (easy to break)

- **Migrations**: `schema` is the frozen version-0 base. Schema changes go in a new entry **appended** to `migrations` (indexed by `PRAGMA user_version`); never edit existing entries. Opening a DB newer than the program errors out.
- **Every write goes through `s.tx`**, which after the callback deletes non-persistent categories with no active todos. That's how category auto-cleanup works — don't bypass it.
- **`done` and `state` are both stored**: queries filter on `done`; `SetState` keeps `done = (state == 'DONE')` and sets/clears `completed`. Keep them in sync.
- No FK from `todos.category` to `categories`: done todos keep their category name after cleanup; reopening recreates the category via `ensureCategory`.
- Priority is stored 1=high … 3=low (`parsePriority` accepts names or numbers).
- The `default` category is always present and persistent (re-asserted in `schema` on every open).

## Tests

Everything is in `store_test.go`, covering both store and TUI. TUI tests drive the real model headlessly: `newTestModel(t)` (temp-dir DB, 120×30 window) and `press(m, keys...)` — named keys like `"tab"`, `"esc"`, `"ctrl+s"`; any other string is typed rune by rune. `listText(m)` gives the list without colors/padding for compact assertions.

## Docs

README.md documents every keybinding and the state/category rules; the `helpList`/`helpForm` constants in `tui.go` are the in-app copy. Keep both in sync with key changes.
