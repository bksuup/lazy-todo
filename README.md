# todo

A personal todo list for the terminal, written in Go with [Bubble Tea](https://github.com/charmbracelet/bubbletea) and local SQLite storage (pure Go, no CGO).

## Notice

This project is not affiliated with lazy-git or lazy-docker in any way, it's called lazy-todo because i have taken inspiration from their TUI. In addition to lazy-git/docker, the UI is also heavily inspired by Org Mode which i tried briefly with Doom Emacs.

## Install

Requires Go 1.26 or newer; tested with Go 1.27.0 and 1.27.4.

```sh
go build -o todo .          # or: go install github.com/bksuup/lazy-todo@latest (binary is named lazy-todo)
```

Data is stored in `<user config dir>/todo/todo.db` (e.g. `~/Library/Application Support/todo/todo.db` on macOS, `~/.config/todo/todo.db` on Linux). Override with `--db <file>` or the `TODO_DB` environment variable.

## Usage

Run `todo` to open the interactive interface: lazygit/lazydocker-style panes with foldable groups (borrowed from org-mode):

```
╭─ Todos · by priority ──────────────────────────────────────────╮
│ ▾ high  2                                                      │
│    TODO     work     ship the release                          │
│    BLOCKED  home     call bank                                 │
│                                                                │
│ ▾ low  1                                                       │
│    TODO     default  buy milk                                  │
╰─────────────────────────────────────────────────────── 3 open ─╯
? help • tab details/fold • a add • e edit • space state • d delete…
```

- Todos are grouped under headings (`▾`, `▸` when folded, with the number of todos) by priority (high first), by category or by status (`TODO`, `WAIT`, `BLOCKED`); `g` cycles through them in that order and `G` goes back. Each todo shows its state in color (`TODO` green, `WAIT` yellow, `BLOCKED` red), its priority and its category, leaving out the one its heading already shows, then its title. Within a heading, todos are in priority order. Done todos move to the Done view. An empty list shows `No current issues open`.
- `tab` or `enter` on a todo opens or closes the **Details** pane below the list, which follows the selection and shows all of the todo's fields (title, category, priority, state and, for done todos, when they were closed) and its description. `tab` or `enter` on a heading folds or unfolds its todos.
- Grouped by category, every category has a heading, also when it has no open todos; persistent ones are marked `persistent`. Select a category heading to toggle its persistence or delete it.
- **Done · last 7 days** (`r`) replaces the list with recently completed todos, newest first, with their priority, category and completion time; `u` reopens one, or `space` reopens it with the state you pick. Adding a todo here (`a`) goes back to the open todos to show it. Reopening recreates its category (non-persistent) if it was cleaned up. Todos completed before completion times were recorded are not listed.
- The list pane's border shows the view and the number of todos; the focused pane has a green border. Adding or editing a todo opens a form pane below the list, help replaces the list, and prompts (new category, delete, state, priority) appear on the bottom line.

`http://` and `https://` URLs in titles and descriptions are clickable in the list and the Details pane (usually with cmd/ctrl+click). This uses OSC 8 terminal hyperlinks, which most modern terminals support; other terminals show plain text. In tmux, enable them with `set -as terminal-features ",*:hyperlinks"`.

| Key | Action |
| --- | --- |
| `j`/`k`, `↓`/`↑` | move |
| `tab`, `enter` | show/hide the Details pane; on a heading, fold/unfold it |
| `a` | add a todo, priority `low`, in category `default` |
| `e` | edit the selected todo |
| `space` | set the selected todo's state: then `t` TODO, `w` WAIT, `b` BLOCKED, `d` DONE (any other key cancels) |
| `p` | set the selected todo's priority: then `1` high, `2` medium, `3` low (any other key cancels); on a category heading (grouped by category), toggle whether it is persistent |
| `u` | reopen the selected done todo as TODO, so it is active again |
| `r` | switch the list to todos done in the last 7 days (newest first) and back |
| `d` | delete the selected todo, or the selected category heading (asks first) |
| `g`, `G` | group todos by the next/previous of priority → category → status (not in the Done view) |
| `n` | new category (persistent); shows the list grouped by category, where empty categories appear |
| `?` | help |
| `q`, `ctrl+c` | quit |

**Adding** (`a`) is plain typing, without vim modes: type the title and press `enter` to go to Category, then Priority, then Description. Category and Priority start empty and show their default (`low` and `default`) as a hint; leave them empty to use it, or just type another value. In Description, `enter` starts a new line. `ctrl+s` saves from any field. The title is required. `esc` cancels; once you have typed something it takes `esc` twice, so one stray `esc` doesn't lose it.

**Editing** (`e`) uses the same fields: `tab`/`shift+tab` move between them, `ctrl+s` saves from any field. In insert mode `enter` works as when adding: next field, or a new line in Description; in normal mode it does nothing. Clearing the description removes it.

In both, Category suggests existing categories as you type, ignoring case (`Clea` suggests `cleanup`): `tab` accepts the suggestion and `↑`/`↓` pick another. A category typed in a different case (`CLEANUP`) is the existing one; any other unknown category is created. Priority accepts the name, in any case, or the number: `high`/`1`, `medium`/`2`, `low`/`3`.

The edit form has basic vim motions. It opens in normal mode (shown as `NORMAL` in the form pane's title) with the cursor at the start of each field, so press `i`, `A`, `cc` or another insert key to start typing. In insert mode (`INSERT`), typing edits the focused field and `esc` goes back to normal mode. `esc` in normal mode cancels the form, asking for a second `esc` if you changed anything. In normal mode:

| Key | Action |
| --- | --- |
| `i`, `a`, `I`, `A` | insert before/after the cursor, at the first non-blank, at the end of the line |
| `o`, `O` | open a new line below/above (Description) |
| `h`/`l`, `←`/`→` | move left/right |
| `w`, `b`, `e` | next word, previous word, end of word |
| `0`, `^`, `$` | start of line, first non-blank, end of line |
| `j`/`k`, `↓`/`↑` | next/previous line in Description, otherwise next/previous field |
| `gg`, `G` | first/last line |
| `x`, `D` | delete the character under the cursor, delete to the end of the line |
| `d`+motion, `dd` | delete over `w`, `b`, `e`, `0`, `^`, `$`, `h`, `l`; `dd` deletes the line |
| `c`+motion, `cc`, `C` | like `d`, then insert (`cw` changes to the end of the word) |
| `V` | visual line mode (see below) |
| `ctrl+s` | save |

`V` starts visual line mode (`VISUAL LINE`), which highlights the current line. `j`/`k`, `gg`/`G` and the other motions move the cursor and the selection grows or shrinks to the whole lines between where `V` was pressed and the cursor. `d` or `x` deletes the selected lines, `c` replaces them with an empty line in insert mode, and `esc` or `V` goes back to normal mode. In Title, Category and Priority the selection is the whole field.

Counts, registers, yank/paste, undo and characterwise visual mode (`v`) are not supported.

## States

Every todo has a state: `TODO`, `WAIT`, `BLOCKED` or `DONE`. New todos start as `TODO`, and todos completed before states existed are `DONE`. `DONE` is the same as completing a todo: it records the completion time, moves the todo to the Done view (`r`) and may clean up its category. Changing a `DONE` todo to another state reopens it, like `u`. Done todos cannot be edited, or have their priority changed, until they are reopened.

## Categories

- The `default` category always exists and is persistent; it cannot be removed or made non-persistent.
- Giving a todo an unknown category creates it with `persistent=false`.
- A non-persistent category is deleted as soon as it has no active (not `DONE`) todos — after a todo is completed, removed, or moved elsewhere.
- Categories created with `n` are `persistent=true` and stay until deleted with `d`. `p` toggles the flag; a category that is made non-persistent while it has no open todos is removed straight away.
- Done todos keep their category name even after the category itself is cleaned up.

## Development

```sh
go test ./...
```
