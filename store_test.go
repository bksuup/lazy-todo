package main

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func openTest(t *testing.T) (*Store, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "todo.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s, path
}

// cats returns category name -> persistent.
func cats(t *testing.T, s *Store) map[string]bool {
	t.Helper()
	cs, err := s.Categories()
	if err != nil {
		t.Fatal(err)
	}
	m := map[string]bool{}
	for _, c := range cs {
		m[c.Name] = c.Persistent
	}
	return m
}

func TestPriorityMapping(t *testing.T) {
	for want, name := range map[int]string{1: "high", 2: "medium", 3: "low"} {
		for _, in := range []string{name, strings.ToUpper(name), strconv.Itoa(want)} {
			got, err := parsePriority(in)
			if err != nil || got != want || priorities[got] != name {
				t.Errorf("parsePriority(%q) = %d, %v; want %d", in, got, err, want)
			}
		}
	}
	for _, in := range []string{"urgent", "0", "4", ""} {
		if _, err := parsePriority(in); err == nil {
			t.Errorf("parsePriority(%q) succeeded", in)
		}
	}
}

func TestMigrations(t *testing.T) {
	path := filepath.Join(t.TempDir(), "todo.db")
	// A version 0 database stored low=1, high=3 and had no description, created or state columns.
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(schema + `INSERT INTO todos (title, category, priority, done) VALUES ('low', 'default', 1, 0), ('high', 'default', 3, 0), ('old', 'default', 2, 1)`)
	if err != nil {
		t.Fatal(err)
	}
	want := []Todo{
		{ID: 2, Title: "high", Category: "default", Priority: 1, State: StateTodo},
		{ID: 1, Title: "low", Category: "default", Priority: 3, State: StateTodo},
	}
	for range 2 { // reopening must not migrate again
		s, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		todos, err := s.List()
		old, _ := s.Get(3)
		s.Close()
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(todos, want) || old.State != StateDone {
			t.Fatalf("todos = %+v, want %+v", todos, want)
		}
	}

	if _, err := db.Exec(`PRAGMA user_version = 99`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	if s, err := Open(path); err == nil {
		s.Close()
		t.Fatal("opened a database from a newer version")
	}
}

func TestCategoryLifecycle(t *testing.T) {
	s, _ := openTest(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	a, err := s.Add(Todo{Title: "a", Category: "work", Priority: 1})
	must(err)
	b, err := s.Add(Todo{Title: "b", Category: "work", Priority: 2})
	must(err)
	c, err := s.Add(Todo{Title: "c", Category: "home", Priority: 3})
	must(err)
	must(s.NewCategory("ideas", true))
	if got, want := cats(t, s), map[string]bool{"default": true, "work": false, "home": false, "ideas": true}; !reflect.DeepEqual(got, want) {
		t.Fatalf("after add: %v, want %v", got, want)
	}

	must(s.SetState(a, StateDone))
	if _, ok := cats(t, s)["work"]; !ok {
		t.Fatal("work removed while it still has an active todo")
	}
	must(s.Edit(Todo{ID: b, Title: "b", Category: "ideas", Priority: 2}))
	if _, ok := cats(t, s)["work"]; ok {
		t.Fatal("work kept after its last active todo was completed/moved")
	}
	must(s.Remove(c))
	must(s.Remove(b))
	if got, want := cats(t, s), map[string]bool{"default": true, "ideas": true}; !reflect.DeepEqual(got, want) {
		t.Fatalf("after remove: %v, want %v", got, want)
	}

	// An auto-created category can be made persistent and then survives.
	d, err := s.Add(Todo{Title: "d", Category: "home", Priority: 1})
	must(err)
	must(s.NewCategory("home", true))
	if err := s.RemoveCategory("home"); err == nil {
		t.Fatal("removed category with active todos")
	}
	must(s.SetState(d, StateDone))
	if got := cats(t, s); !got["home"] {
		t.Fatalf("persistent home removed: %v", got)
	}
	must(s.RemoveCategory("home"))
	if _, ok := cats(t, s)["home"]; ok {
		t.Fatal("home not removed")
	}
}

func TestDefaultCategoryAlwaysPersistent(t *testing.T) {
	s, path := openTest(t)
	id, err := s.Add(Todo{Title: "a", Category: defaultCategory, Priority: 1})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetState(id, StateDone); err != nil {
		t.Fatal(err)
	}
	if !cats(t, s)[defaultCategory] {
		t.Fatal("default category removed when empty")
	}
	if s.RemoveCategory(defaultCategory) == nil || s.NewCategory(defaultCategory, false) == nil {
		t.Fatal("default category could be removed or made non-persistent")
	}

	// A database where default was stored as non-persistent is upgraded on open.
	if _, err := s.db.Exec(`UPDATE categories SET persistent = 0 WHERE name = ?`, defaultCategory); err != nil {
		t.Fatal(err)
	}
	s2, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	if !cats(t, s2)[defaultCategory] {
		t.Fatal("non-persistent default not upgraded on open")
	}
}

func newTestModel(t *testing.T) (*model, *Store) {
	t.Helper()
	s, _ := openTest(t)
	m := newModel(s)
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	return m, s
}

// press sends named keys like "tab" or "ctrl+s"; any other string is typed rune by rune.
func press(m *model, keys ...string) {
	named := map[string]tea.KeyPressMsg{
		"tab":         {Code: tea.KeyTab},
		"shift+tab":   {Code: tea.KeyTab, Mod: tea.ModShift},
		"shift+enter": {Code: tea.KeyEnter, Mod: tea.ModShift},
		"enter":       {Code: tea.KeyEnter},
		"esc":         {Code: tea.KeyEscape},
		"backspace":   {Code: tea.KeyBackspace},
		"ctrl+s":      {Code: 's', Mod: tea.ModCtrl},
		"ctrl+u":      {Code: 'u', Mod: tea.ModCtrl},
	}
	for _, k := range keys {
		if msg, ok := named[k]; ok {
			m.Update(msg)
			continue
		}
		for _, r := range k {
			m.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
		}
	}
}

func TestTUIDefaults(t *testing.T) {
	m, s := newTestModel(t)
	press(m, "a")
	if view := ansi.Strip(m.render()); m.normal || m.in[1].Value() != "" || m.in[2].Value() != "" ||
		!strings.Contains(view, "Category: default") || !strings.Contains(view, "Priority: low") || strings.Contains(view, "NORMAL") {
		t.Fatalf("add form not in plain typing mode with empty fields and defaults shown:\n%s", view)
	}
	press(m, "x", "esc")
	if m.mode != editing || m.err == nil {
		t.Fatal("one esc threw away typed text")
	}
	press(m, "esc")
	if m.mode != browsing {
		t.Fatal("a second esc did not cancel the add form")
	}
	press(m, "a", "buy milk", "enter", "enter", "enter", "ctrl+s", "n", "work", "enter")
	todos, err := s.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(todos) != 1 || time.Since(time.Unix(todos[0].Created, 0)) > time.Minute {
		t.Fatalf("todos = %+v, want one created just now", todos)
	}
	todos[0].Created = 0
	if want := []Todo{{ID: 1, Title: "buy milk", Category: "default", Priority: 3, State: StateTodo}}; !reflect.DeepEqual(todos, want) {
		t.Errorf("todos = %+v, want %+v", todos, want)
	}
	if got, want := cats(t, s), map[string]bool{"default": true, "work": true}; !reflect.DeepEqual(got, want) {
		t.Errorf("categories = %v, want %v", got, want)
	}
}

func TestTUICategorySuggestions(t *testing.T) {
	m, s := newTestModel(t)
	if err := s.NewCategory("cleanup", true); err != nil {
		t.Fatal(err)
	}
	m.reload(0)
	press(m, "a", "x", "enter", "Clea")
	if view := ansi.Strip(m.render()); !strings.Contains(view, "Category: Cleanup") {
		t.Errorf("no suggestion shown for Clea:\n%s", view)
	}
	press(m, "tab")
	if m.field != 1 || m.in[1].Value() != "cleanup" {
		t.Fatalf("tab: field %d, category %q; want the suggestion accepted as cleanup", m.field, m.in[1].Value())
	}
	press(m, "tab", "tab", "ctrl+s") // with nothing to accept, tab moves on as usual
	press(m, "a", "y", "enter", "CLEANUP", "enter", "enter", "ctrl+s")
	todos, _ := s.List()
	if len(todos) != 2 || todos[0].Category != "cleanup" || todos[1].Category != "cleanup" {
		t.Errorf("todos = %+v, want both in cleanup", todos)
	}
	if got := cats(t, s); len(got) != 2 {
		t.Errorf("categories = %v, want default and cleanup only", got)
	}
}

func TestTUICategoryCase(t *testing.T) {
	m, s := newTestModel(t)
	press(m, "n", "Default", "enter")
	if got := cats(t, s); len(got) != 1 {
		t.Fatalf("n Default made a second default category: %v", got)
	}
	if err := s.NewCategory("Default", true); err != nil { // a case twin, as older versions could make
		t.Fatal(err)
	}
	m.reload(0)
	press(m, "a", "x", "ctrl+s")
	if todos, _ := s.List(); len(todos) != 1 || todos[0].Category != "default" {
		t.Errorf("todos = %+v, want x in default, not Default", todos)
	}
}

func TestTUIScroll(t *testing.T) {
	m, s := newTestModel(t) // 27 list lines: a heading and 40 todos don't fit
	for i := 1; i <= 40; i++ {
		if _, err := s.Add(Todo{Title: fmt.Sprintf("t%02d", i), Category: "default", Priority: 3}); err != nil {
			t.Fatal(err)
		}
	}
	m.reload(0)
	press(m, strings.Repeat("j", 35))
	m.render() // the program draws between keys; the list scrolls as it draws
	press(m, "kkkkk")
	if view := m.render(); !strings.Contains(view, "t35") || !strings.Contains(view, "t09") || strings.Contains(view, "t08") {
		t.Errorf("moving up scrolled the list instead of the cursor:\n%s", ansi.Strip(view))
	}
	press(m, strings.Repeat("k", 25))
	if view := m.render(); !strings.Contains(view, "t05") {
		t.Errorf("list did not scroll up to the cursor:\n%s", ansi.Strip(view))
	}
}

func TestTUISaveUnfolds(t *testing.T) {
	m, s := newTestModel(t)
	if _, err := s.Add(Todo{Title: "a", Category: "default", Priority: 3}); err != nil {
		t.Fatal(err)
	}
	m.reload(0)
	press(m, "tab", "a", "b", "ctrl+s")
	if got, want := listText(m), "▾ low 2\nTODO default a\nTODO default b"; got != want {
		t.Errorf("adding to a folded group:\n%s\nwant:\n%s", got, want)
	}
}

func TestTUIFormAndDetails(t *testing.T) {
	m, s := newTestModel(t)
	press(m, "a", "ship it", "enter", "work", "enter", "1", "enter", "line one", "enter", "line two", "ctrl+s")
	if got, want := listText(m), "▾ high 1\nTODO work ship it"; got != want {
		t.Errorf("list:\n%s\nwant:\n%s", got, want)
	}
	if strings.Contains(ansi.Strip(m.render()), "Details") {
		t.Error("details pane shown before tab")
	}
	press(m, "tab")
	view := ansi.Strip(m.render())
	for _, want := range []string{"─ Details · #1 ─", "│Title:     ship it ", "│Category:  work ", "│Priority:  high ", "│State:     TODO ", "│Description: ", "│line one ", "│line two "} {
		if !strings.Contains(view, want) {
			t.Errorf("details pane missing %q:\n%s", want, view)
		}
	}
	if strings.Contains(view, "Created:") {
		t.Errorf("details pane shows the created time:\n%s", view)
	}
	if got := listText(m); got != "▾ high 1\nTODO work ship it" {
		t.Errorf("tab expanded the list:\n%s", got)
	}
	if press(m, "enter"); m.mode != browsing || m.details {
		t.Errorf("enter on a todo: mode %d, details %v; want the details pane closed like tab, no edit form", m.mode, m.details)
	}
	press(m, "enter")
	press(m, "k")
	if view := ansi.Strip(m.render()); !strings.Contains(view, "Select a todo to see its details") {
		t.Errorf("details pane on a heading:\n%s", view)
	}
	press(m, "j")

	press(m, "e", "cc", "ship v2", "enter")
	if m.mode != editing || m.field != 1 {
		t.Fatalf("enter in the title while editing: mode %d, field %d; want the category field", m.mode, m.field)
	}
	press(m, "ctrl+s")
	if todo, _ := s.Get(1); todo.Title != "ship v2" || todo.Description != "line one\nline two" {
		t.Errorf("editing the title changed the description: %+v", todo)
	}
	press(m, "e", "shift+tab", "VGd", "ctrl+s")
	if todo, _ := s.Get(1); todo.Description != "" || listText(m) != "▾ high 1\nTODO work ship v2" || !strings.Contains(ansi.Strip(m.render()), "│Description: (none)") {
		t.Errorf("description not cleared: %+v", todo)
	}

	for name, keys := range map[string][]string{
		"empty title":      {"a", "enter"},
		"invalid priority": {"a", "x", "enter", "enter", "urgent", "enter", "ctrl+s"},
	} {
		press(m, keys...)
		if m.err == nil || m.mode != editing {
			t.Errorf("%s: err = %v, mode = %d; want an error with the form still open", name, m.err, m.mode)
		}
		press(m, "esc", "esc") // the second esc confirms discarding typed text
	}
	if todos, _ := s.List(); len(todos) != 1 {
		t.Errorf("invalid forms saved todos: %+v", todos)
	}
}

// listText is the list without colors, indentation or the padding before tags.
func listText(m *model) string {
	lines, _ := m.listLines()
	for i, l := range lines {
		lines[i] = strings.Join(strings.Fields(ansi.Strip(l)), " ")
	}
	return strings.Join(lines, "\n")
}

func TestTUIListGrouping(t *testing.T) {
	m, s := newTestModel(t)
	if got, want := listText(m), "No current issues open"; got != want {
		t.Errorf("empty list = %q, want %q", got, want)
	}
	for _, td := range []Todo{{Title: "a", Category: "default", Priority: 3}, {Title: "b", Category: "work", Priority: 1}, {Title: "c", Category: "home", Priority: 1}} {
		if _, err := s.Add(td); err != nil {
			t.Fatal(err)
		}
	}
	m.reload(0)
	for _, step := range []struct {
		keys []string
		want string
	}{
		{nil, "▾ high 2\nTODO work b\nTODO home c\n\n▾ low 1\nTODO default a"},
		{[]string{"g"}, "▾ default 1 persistent\nTODO low a\n\n▾ home 1\nTODO high c\n\n▾ work 1\nTODO high b"},
		{[]string{"jj", "tab"}, "▾ default 1 persistent\nTODO low a\n\n▸ home 1\n\n▾ work 1\nTODO high b"},
		{[]string{"ggg"}, "▾ default 1 persistent\nTODO low a\n\n▸ home 1\n\n▾ work 1\nTODO high b"}, // folds survive a round of groupings
		{[]string{"n", "ideas", "enter", "enter"}, "▾ default 1 persistent\nTODO low a\n\n▾ home 1\nTODO high c\n\n▾ ideas 0 persistent\n\n▾ work 1\nTODO high b"},
		{[]string{"jj", "a", "d", "ctrl+s"}, "▾ default 2 persistent\nTODO low a\nTODO low d\n\n▾ home 1\nTODO high c\n\n▾ ideas 0 persistent\n\n▾ work 1\nTODO high b"}, // default even with ideas selected
		{[]string{"G"}, "▾ high 2\nTODO work b\nTODO home c\n\n▾ low 2\nTODO default a\nTODO default d"},
		{[]string{"k", "a", "e", "ctrl+s"}, "▾ high 2\nTODO work b\nTODO home c\n\n▾ low 3\nTODO default a\nTODO default d\nTODO default e"}, // low even with a high todo selected
	} {
		press(m, step.keys...)
		if got := listText(m); got != step.want {
			t.Errorf("after %q:\n%s\nwant:\n%s", step.keys, got, step.want)
		}
	}

	// Every pane fits the terminal, including after a resize.
	for _, size := range [][2]int{{40, 12}, {80, 24}, {200, 60}} {
		m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		for _, mode := range []mode{browsing, editing, choosing, prioritizing, helping} {
			m.mode = mode
			rows := strings.Split(m.render(), "\n")
			if len(rows) != size[1] {
				t.Errorf("%v mode %d: %d rows", size, mode, len(rows))
			}
			for _, r := range rows {
				if ansi.StringWidth(r) > size[0] {
					t.Errorf("%v mode %d: row wider than terminal: %q", size, mode, ansi.Strip(r))
				}
			}
		}
	}
}

func TestTUIGroupByStatus(t *testing.T) {
	m, s := newTestModel(t)
	a, _ := s.Add(Todo{Title: "a", Category: "default", Priority: 3})
	s.Add(Todo{Title: "b", Category: "work", Priority: 1})
	c, _ := s.Add(Todo{Title: "c", Category: "home", Priority: 2})
	s.SetState(a, StateBlocked)
	s.SetState(c, StateBlocked)
	m.reload(0)

	// g cycles priority → category → status → priority; G goes the other way.
	for _, step := range []struct{ keys, by string }{{"g", "category"}, {"g", "status"}, {"g", "priority"}, {"G", "status"}, {"G", "category"}, {"G", "priority"}} {
		press(m, step.keys)
		if want := "Todos · by " + step.by; !strings.Contains(ansi.Strip(m.render()), want) {
			t.Errorf("after %s: want %q in\n%s", step.keys, want, ansi.Strip(m.render()))
		}
	}
	shiftG := tea.KeyPressMsg{Code: 'g', Mod: tea.ModShift} // without the text "G", as some keyboard protocols report it
	if m.Update(shiftG); m.groupBy != byStatus {
		t.Errorf("shift+g from priority: grouping %d, want status", m.groupBy)
	}

	// Status headings come in state order, only with open todos; the todos keep
	// priority order and show their priority and category instead of the state.
	for _, step := range []struct {
		keys []string
		want string
	}{
		{nil, "▾ TODO 1\nhigh work b\n\n▾ BLOCKED 2\nmedium home c\nlow default a"},
		{[]string{"tab", "a", "d", "ctrl+s"}, "▾ TODO 2\nhigh work b\nlow default d\n\n▾ BLOCKED 2\nmedium home c\nlow default a"}, // a new todo unfolds TODO
		{[]string{"k", " w"}, "▾ TODO 1\nlow default d\n\n▾ WAIT 1\nhigh work b\n\n▾ BLOCKED 2\nmedium home c\nlow default a"},
	} {
		press(m, step.keys...)
		if got := listText(m); got != step.want {
			t.Errorf("after %q:\n%s\nwant:\n%s", step.keys, got, step.want)
		}
	}
	if todo, ok := m.selected(); !ok || todo.Title != "b" {
		t.Errorf("selection did not follow b into WAIT: %+v", todo)
	}
}

func TestTUIDoneDeleteCategories(t *testing.T) {
	m, s := newTestModel(t)
	a, _ := s.Add(Todo{Title: "a", Category: "work", Priority: 1})
	b, _ := s.Add(Todo{Title: "b", Category: "default", Priority: 3})
	m.reload(0)

	press(m, "j", " d") // done a, which empties and removes the auto-created work category
	if todo, _ := s.Get(a); todo.State != StateDone {
		t.Fatal("space d did not mark the todo done")
	}
	if got, want := cats(t, s), map[string]bool{"default": true}; !reflect.DeepEqual(got, want) {
		t.Errorf("categories = %v, want %v", got, want)
	}
	if l := listText(m); l != "▾ low 1\nTODO default b" {
		t.Errorf("done todo still listed: %q", l)
	}
	press(m, "d", "n")
	if _, err := s.Get(b); err != nil {
		t.Fatal("delete went ahead without confirmation")
	}
	press(m, "d", "y")
	if _, err := s.Get(b); err == nil {
		t.Fatal("confirmed delete did not remove the todo")
	}

	press(m, "g", "n", "ideas", "enter", "j", "p") // grouped by category: ideas becomes non-persistent and, being empty, is removed
	if got, want := cats(t, s), map[string]bool{"default": true}; !reflect.DeepEqual(got, want) {
		t.Errorf("categories = %v, want %v", got, want)
	}
	for _, keys := range []string{"p", "d"} {
		press(m, "k", keys) // select default
		if m.err == nil || m.mode != browsing || !strings.Contains(ansi.Strip(m.render()), "error:") {
			t.Errorf("%q on the default category: err = %v, mode %d; want an error in the status line, no question", keys, m.err, m.mode)
		}
	}
	if !cats(t, s)[defaultCategory] {
		t.Error("default category changed")
	}
	if _, err := s.Add(Todo{Title: "c", Category: "work", Priority: 1}); err != nil {
		t.Fatal(err)
	}
	m.reload(0)
	if press(m, "j", "d"); m.mode != browsing || m.err == nil || !strings.Contains(m.err.Error(), "1 open todo") {
		t.Errorf("d on a category with an open todo: err = %v, mode %d; want an error, no question", m.err, m.mode)
	}
}

func TestCompletedAndReopen(t *testing.T) {
	s, _ := openTest(t)
	var ids []int64
	for _, ago := range []time.Duration{8 * 24 * time.Hour, 6 * 24 * time.Hour, 0, -1} { // -1: done before completed times were recorded
		id, err := s.Add(Todo{Title: "t", Category: "work", Priority: 1})
		if err != nil {
			t.Fatal(err)
		}
		if err := s.SetState(id, StateDone); err != nil {
			t.Fatal(err)
		}
		var completed any = time.Now().Add(-ago).Unix()
		if ago < 0 {
			completed = nil
		}
		if _, err := s.db.Exec(`UPDATE todos SET completed = ? WHERE id = ?`, completed, id); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	if _, ok := cats(t, s)["work"]; ok {
		t.Fatal("work kept without active todos")
	}

	todos, err := s.Completed(time.Now().Add(-7 * 24 * time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	var got []int64
	for _, td := range todos {
		got = append(got, td.ID)
	}
	if want := []int64{ids[2], ids[1]}; !reflect.DeepEqual(got, want) {
		t.Fatalf("completed in the last 7 days = %v, want %v (newest first)", got, want)
	}

	if err := s.Reopen(ids[1]); err != nil {
		t.Fatal(err)
	}
	if todo, _ := s.Get(ids[1]); todo.State != StateTodo || todo.Completed != 0 {
		t.Errorf("reopened todo = %+v, want open", todo)
	}
	if got, want := cats(t, s), map[string]bool{"default": true, "work": false}; !reflect.DeepEqual(got, want) {
		t.Errorf("categories = %v, want work recreated as non-persistent", got)
	}
	if s.Reopen(ids[1]) == nil {
		t.Error("reopened an open todo")
	}
}

func TestSetState(t *testing.T) {
	s, _ := openTest(t)
	id, err := s.Add(Todo{Title: "a", Category: "work", Priority: 1})
	if err != nil {
		t.Fatal(err)
	}
	for _, state := range []string{StateWait, StateBlocked, StateDone, StateWait, StateTodo} {
		if err := s.SetState(id, state); err != nil {
			t.Fatal(err)
		}
		todo, _ := s.Get(id)
		open, _ := s.List()
		_, work := cats(t, s)["work"]
		done := state == StateDone
		if todo.State != state || (todo.Completed != 0) != done || (len(open) == 0) != done || work == done {
			t.Errorf("after %s: %+v, open todos %d, work category %v", state, todo, len(open), work)
		}
	}
	s.SetState(id, StateDone)
	s.db.Exec(`UPDATE todos SET completed = 1 WHERE id = ?`, id)
	s.SetState(id, StateDone)
	if todo, _ := s.Get(id); todo.Completed != 1 {
		t.Errorf("setting DONE again changed the completed time: %+v", todo)
	}
	if s.SetState(id, "LATER") == nil || s.SetState(id+1, StateTodo) == nil {
		t.Error("set an invalid state or a missing todo")
	}
}

func TestTUIRecentlyDone(t *testing.T) {
	m, s := newTestModel(t)
	a, _ := s.Add(Todo{Title: "a", Category: "default", Priority: 1})
	m.reload(0)
	press(m, "j", " d", "r")
	if len(m.todos) != 1 || m.todos[0].ID != a || !strings.Contains(ansi.Strip(m.render()), "Done · last 7 days") {
		t.Fatalf("recently done view = %+v", m.todos)
	}
	if l := listText(m); !strings.HasPrefix(l, "DONE high a default "+time.Now().Format("Jan 02")) {
		t.Errorf("done view missing completion time:\n%s", l)
	}
	press(m, "u")
	if l := listText(m); l != "No todos completed in the last 7 days" {
		t.Errorf("after reopening: %q", l)
	}
	press(m, "r")
	if len(m.todos) != 1 || m.todos[0].State != StateTodo {
		t.Errorf("reopened todo not back in the open list: %+v", m.todos)
	}

	press(m, "r", "g", "G", "G")
	if m.groupBy != byPriority {
		t.Error("g or G in the Done view changed the grouping out of sight")
	}
	press(m, "a", "b", "ctrl+s")
	if m.recent || len(m.todos) != 2 {
		t.Errorf("a todo added from the Done view is not shown: recent = %v, todos = %+v", m.recent, m.todos)
	}
	press(m, "n", "ideas", "enter")
	if m.groupBy != byCategory || !strings.Contains(listText(m), "ideas 0") {
		t.Errorf("new category not shown:\n%s", listText(m))
	}
}

func TestSetPriority(t *testing.T) {
	s, _ := openTest(t)
	id, err := s.Add(Todo{Title: "a", Description: "d", Category: "work", Priority: 3})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetPriority(id, 1); err != nil {
		t.Fatal(err)
	}
	if todo, _ := s.Get(id); todo.Priority != 1 || todo.Title != "a" || todo.Description != "d" || todo.Category != "work" || todo.State != StateTodo {
		t.Errorf("after SetPriority(1): %+v", todo)
	}
	for _, p := range []int{0, 4} {
		if s.SetPriority(id, p) == nil {
			t.Errorf("set invalid priority %d", p)
		}
	}
	s.SetState(id, StateDone)
	if s.SetPriority(id, 2) == nil || s.SetPriority(id+1, 2) == nil {
		t.Error("set the priority of a done or missing todo")
	}
	if todo, _ := s.Get(id); todo.Priority != 1 {
		t.Errorf("priority changed by a refused call: %+v", todo)
	}
}

func TestTUIPriorityPrompt(t *testing.T) {
	m, s := newTestModel(t)
	a, _ := s.Add(Todo{Title: "a", Category: "work", Priority: 3})
	m.reload(0)

	press(m, "p")
	if m.mode != browsing {
		t.Fatal("p on a priority heading prompted for a priority")
	}
	press(m, "j", "p")
	if view := ansi.Strip(m.render()); m.mode != prioritizing || !strings.Contains(view, `Set priority of "a": [1] high [2] medium [3] low`) {
		t.Fatalf("p did not prompt for a priority:\n%s", view)
	}
	for _, keys := range [][]string{{"x"}, {"p", "esc"}, {"p", "4"}} {
		press(m, keys...)
		if todo, _ := s.Get(a); m.mode != browsing || todo.Priority != 3 {
			t.Errorf("%q did not cancel: mode %d, %+v", keys, m.mode, todo)
		}
	}
	for _, c := range []struct {
		key  string
		want int
	}{{"1", 1}, {"2", 2}, {"3", 3}, {"1", 1}} {
		press(m, "p", c.key)
		if todo, _ := s.Get(a); todo.Priority != c.want {
			t.Errorf("p %s: priority %d, want %d", c.key, todo.Priority, c.want)
		}
	}
	if got, want := listText(m), "▾ high 1\nTODO work a"; got != want {
		t.Errorf("list after p 1:\n%s\nwant:\n%s", got, want)
	}
	if todo, ok := m.selected(); !ok || todo.ID != a {
		t.Errorf("selection did not follow the todo to its new priority: %+v", todo)
	}

	// Grouped by category, p on a todo sets its priority; on the heading it toggles persistence.
	press(m, "g", "j", "p", "2")
	if todo, _ := s.Get(a); todo.Priority != 2 || cats(t, s)["work"] {
		t.Errorf("p on a todo grouped by category: %+v, work persistent %v", todo, cats(t, s)["work"])
	}
	press(m, "k", "p")
	if m.mode != browsing || !cats(t, s)["work"] {
		t.Errorf("p on a category heading: mode %d, work persistent %v", m.mode, cats(t, s)["work"])
	}

	press(m, "j", " d", "r", "p")
	if m.mode != browsing || m.err == nil || !strings.Contains(m.err.Error(), "reopen") {
		t.Errorf("p on a done todo: mode %d, err %v; want an error, no prompt", m.mode, m.err)
	}
}

func TestTUIStatePrompt(t *testing.T) {
	m, s := newTestModel(t)
	a, _ := s.Add(Todo{Title: "a", Category: "work", Priority: 1})
	b, _ := s.Add(Todo{Title: "b", Category: "default", Priority: 2})
	s.Add(Todo{Title: "c", Category: "default", Priority: 3})
	m.reload(0)

	press(m, " ")
	if m.mode != browsing {
		t.Fatal("space on a heading prompted for a state")
	}
	press(m, "j", " ")
	if view := ansi.Strip(m.render()); m.mode != choosing || !strings.Contains(view, `Set state of "a": [t] TODO [w] WAIT [b] BLOCKED [d] DONE`) {
		t.Fatalf("space did not prompt for a state:\n%s", view)
	}
	for _, keys := range [][]string{{"x"}, {" ", "esc"}} {
		press(m, keys...)
		if todo, _ := s.Get(a); m.mode != browsing || todo.State != StateTodo {
			t.Errorf("%q did not cancel: mode %d, %+v", keys, m.mode, todo)
		}
	}
	for _, c := range []struct{ key, want string }{{"w", StateWait}, {"b", StateBlocked}, {"t", StateTodo}, {"w", StateWait}} {
		press(m, " ", c.key)
		if todo, _ := s.Get(a); todo.State != c.want {
			t.Errorf("space %s: state %s, want %s", c.key, todo.State, c.want)
		}
	}

	s.SetState(b, StateBlocked)
	m.reload(a)
	l, _ := m.listLines()
	for _, want := range []string{"\x1b[33mWAIT\x1b[m", "\x1b[31mBLOCKED\x1b[m", "\x1b[32mTODO\x1b[m"} {
		if !strings.Contains(strings.Join(l, "\n"), want) {
			t.Errorf("todo lines %q missing %q", l, want)
		}
	}
	selected := 0
	for _, line := range strings.Split(m.render(), "\n") {
		if strings.HasPrefix(ansi.Strip(line), "│    WAIT     work     a ") {
			selected++
			if strings.Contains(line, "\x1b[33m") || !strings.Contains(line, "\x1b[7m") {
				t.Errorf("selected row not highlighted as a whole: %q", line)
			}
		}
	}
	if selected != 1 {
		t.Errorf("found %d selected rows, want 1", selected)
	}

	press(m, " d") // a leaves the list and its work category is cleaned up, like the old mark done
	if _, ok := cats(t, s)["work"]; ok || slices.ContainsFunc(m.todos, func(t Todo) bool { return t.ID == a }) {
		t.Fatalf("DONE todo still listed (%+v) or work kept", m.todos)
	}
	press(m, "r", " b") // in the Done view, a non-DONE state reopens the todo with it
	if todo, _ := s.Get(a); todo.State != StateBlocked || todo.Completed != 0 || len(m.todos) != 0 {
		t.Errorf("reopening from the Done view: %+v, done view %+v", todo, m.todos)
	}
	if _, ok := cats(t, s)["work"]; !ok {
		t.Error("work category not recreated on reopening")
	}
}

// TestTUIVimMotions runs normal-mode keys on a field given as text with | at the cursor.
// Multi-line text goes in the Description; a typed X shows the keys ended in insert mode.
func TestTUIVimMotions(t *testing.T) {
	for _, c := range []struct{ in, keys, want string }{
		{"foo |bar baz", "w", "foo bar |baz"},
		{"foo bar |baz", "w", "foo bar ba|z"},
		{"|foo.bar baz", "w", "foo|.bar baz"},
		{"foo bar |baz", "b", "foo |bar baz"},
		{"|foo bar", "e", "fo|o bar"},
		{"fo|o bar", "e", "foo ba|r"},
		{"foo |bar", "0", "|foo bar"},
		{"foo |bar", "$", "foo ba|r"},
		{"|  foo", "^", "  |foo"},
		{"fo|o", "l", "fo|o"},
		{"fo|o", "h", "f|oo"},
		{"f|oo", "x", "f|o"},
		{"fo|o", "x", "f|o"},
		{"foo |bar baz", "dw", "foo |baz"},
		{"fo|o", "dw", "f|o"},
		{"foo |bar baz", "de", "foo | baz"},
		{"foo b|ar", "db", "foo |ar"},
		{"foo |bar", "D", "foo| "},
		{"foo |bar", "dd", "|"},
		{"foo |bar", "dx", "foo |bar"},
		{"foo |bar baz", "cwX", "foo X| baz"},
		{"foo |bar", "CX", "foo X|"},
		{"foo |bar", "ccX", "X|"},
		{"foo |bar", "iX", "foo X|bar"},
		{"foo |bar", "aX", "foo bX|ar"},
		{"foo |bar", "IX", "X|foo bar"},
		{"foo |bar", "AX", "foo barX|"},
		{"foo |bar", "oX", "foo |bar"}, // no new lines in single-line fields
		{"one\n|two\nthree", "dd", "one\n|three"},
		{"one\ntwo\n|three", "dd", "one\n|two"},
		{"one |two\nthree", "dw", "one| \nthree"},
		{"one tw|o\nthree", "w", "one two\n|three"},
		{"one\n|two", "oX", "one\ntwo\nX|"},
		{"one\n|two", "OX", "one\nX|\ntwo"},
		{"one\nt|wo\nthree", "j", "one\ntwo\nt|hree"},
		{"one\nt|wo\nthree", "k", "o|ne\ntwo\nthree"},
		{"one\ntwo\nthr|ee", "gg", "|one\ntwo\nthree"},
		{"|one\n  two", "G", "one\n  |two"},
		{"one\n|two\nthree\nfour", "Vjd", "one\n|four"},
		{"one\ntwo\n|three", "Vkx", "|one"},
		{"one\n|two\nthree", "Vggd", "|three"},
		{"|one\ntwo", "VGd", "|"},
		{"one\n|two\nthree", "VjcX", "one\nX|"},
		{"one\n|two", "VVx", "one\n|wo"},
		{"foo |bar", "Vd", "|"},
		{"foo |bar", "VcX", "X|"},
		{"foo |bar", "Vjl", "foo b|ar"}, // j stays in the field
	} {
		m := editForm(t)
		if strings.Contains(c.in, "\n") {
			press(m, "shift+tab")
		}
		r := []rune(c.in)
		p := slices.Index(r, '|')
		m.setText(slices.Delete(r, p, p+1), p)
		press(m, c.keys)
		r, p = m.text()
		if got := string(slices.Insert(r, p, '|')); got != c.want {
			t.Errorf("%q + %s = %q, want %q", c.in, c.keys, got, c.want)
		}
	}
}

// editForm returns a model with the edit form open on a todo titled "ship it".
func editForm(t *testing.T) *model {
	t.Helper()
	m, s := newTestModel(t)
	if _, err := s.Add(Todo{Title: "ship it", Category: "default", Priority: 3}); err != nil {
		t.Fatal(err)
	}
	m.reload(0)
	press(m, "j", "e")
	return m
}

func TestTUIVimForm(t *testing.T) {
	m := editForm(t)
	s := m.s
	if !m.normal || !strings.Contains(ansi.Strip(m.render()), "Edit todo #1 · NORMAL") {
		t.Fatalf("form did not open in normal mode:\n%s", ansi.Strip(m.render()))
	}
	press(m, "A", "esc")
	if !m.normal || m.in[0].Value() != "ship it" {
		t.Fatalf("esc did not switch the form back to normal mode: normal = %v, title %q", m.normal, m.in[0].Value())
	}
	press(m, "bcw", "v2", "esc", "k", "jjj")
	if m.field != len(m.in) {
		t.Fatalf("j moved to field %d, want the description", m.field)
	}
	press(m, "i", "notes", "esc", "k")
	if m.field != len(m.in)-1 {
		t.Fatalf("k on the first description line moved to field %d, want priority", m.field)
	}
	press(m, "j", "A!", "esc", "enter")
	if m.mode != editing {
		t.Fatal("enter in normal mode saved")
	}
	press(m, "ctrl+s")
	todo, err := s.Get(1)
	if err != nil || m.mode != browsing {
		t.Fatalf("ctrl+s in normal mode did not save: %v, mode %d", err, m.mode)
	}
	if todo.Title != "ship v2" || todo.Description != "notes!" || todo.Priority != 3 {
		t.Errorf("saved %+v", todo)
	}

	press(m, "e", "tab")
	if !m.normal || m.field != 1 {
		t.Errorf("tab in normal mode: normal = %v, field = %d", m.normal, m.field)
	}
	press(m, "shift+tab", "d", "esc", "w")
	if m.mode != editing || m.in[0].Value() != "ship v2" {
		t.Errorf("esc did not just drop the pending d: mode %d, title %q", m.mode, m.in[0].Value())
	}
	press(m, "dd", "esc", "esc") // the title changed, so esc twice
	if todo, _ := s.Get(1); m.mode != browsing || todo.Title != "ship v2" {
		t.Errorf("esc in normal mode did not cancel the form: mode %d, %+v", m.mode, todo)
	}
	press(m, "e", "A", "ctrl+s") // save from insert mode
	if press(m, "e"); !m.normal || m.in[0].Position() != 0 || m.desc.Column() != 0 {
		t.Errorf("form reopened with normal = %v, cursors at %d and %d; want normal mode at the start", m.normal, m.in[0].Position(), m.desc.Column())
	}
}

func TestTUIVisualLine(t *testing.T) {
	m := editForm(t)
	lines := make([]string, 40)
	for i := range lines {
		lines[i] = strconv.Itoa(i + 1)
	}
	lines[38] = strings.Repeat("long ", 40) // wraps over several screen lines
	press(m, "shift+tab")
	m.setText([]rune(strings.Join(lines, "\n")), 0)
	for _, step := range []struct {
		keys string
		want []string // selected lines
	}{
		{"GV", lines[39:]}, // the description is scrolled to its end
		{"kk", lines[37:]},
		{"j", lines[38:]},
		{"\x1b", nil},
		{"ggVj", lines[:2]},
	} {
		for _, k := range step.keys {
			if k == '\x1b' {
				press(m, "esc")
			} else {
				press(m, string(k))
			}
		}
		if got := strings.TrimSuffix(m.desc.SelectedText(), "\n"); got != strings.Join(step.want, "\n") {
			t.Errorf("after %q selected %q, want %q", step.keys, got, step.want)
		}
		if title, _ := m.popup(); strings.HasSuffix(title, "VISUAL LINE") != (step.want != nil) {
			t.Errorf("after %q title = %q", step.keys, title)
		}
	}
	press(m, "d")
	if r, _ := m.text(); m.visual || m.desc.HasSelection() || !strings.HasPrefix(string(r), "3\n4") {
		t.Errorf("d: visual = %v, selection = %q, text starts %q", m.visual, m.desc.SelectedText(), string(r[:3]))
	}

	press(m, "k", "V") // k on the first line moves to Priority
	if _, body := m.popup(); m.field != 2 || !strings.Contains(body, selFocused.Render("low")) {
		t.Errorf("Priority not highlighted in visual mode (field %d):\n%q", m.field, body)
	}
	press(m, "tab")
	if m.visual || !m.normal {
		t.Errorf("tab: visual = %v, normal = %v; want normal mode", m.visual, m.normal)
	}
}

func TestLinkify(t *testing.T) {
	l := func(u string) string { return ansi.SetHyperlink(u) + u + ansi.ResetHyperlink() }
	wiki := "https://en.wikipedia.org/wiki/Go_(programming_language)"
	for in, want := range map[string]string{
		"no links, http:// or ftp://x":         "no links, http:// or ftp://x",
		"see https://example.com/a?b=1&c=2.":   "see " + l("https://example.com/a?b=1&c=2") + ".",
		"http://a.io, https://b.io/x":          l("http://a.io") + ", " + l("https://b.io/x"),
		"(" + wiki + ")":                       "(" + l(wiki) + ")",
		"https://a.io\x1b]8;;https://evil\x07": l("https://a.io") + "\x1b]8;;" + l("https://evil") + "\x07",
	} {
		if got := linkify(in); got != want {
			t.Errorf("linkify(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestTUILinks(t *testing.T) {
	m, s := newTestModel(t)
	url := "https://example.com/" + strings.Repeat("very-long-path/", 8)
	title := "read " + url + " today"
	if _, err := s.Add(Todo{Title: title, Description: "docs: " + url, Category: "work", Priority: 1}); err != nil {
		t.Fatal(err)
	}
	m.reload(0)
	press(m, "j", "tab")
	view := m.render()
	lines := strings.Split(view, "\n")
	fragments := 0
	for i, line := range lines[:len(lines)-1] {
		if w := ansi.StringWidth(line); w != m.width {
			t.Errorf("line %d is %d wide, want %d: %q", i, w, m.width, ansi.Strip(line))
		}
		// The last OSC 8 sequence on each line must end the link, or it would spill into the border and next line.
		if j := strings.LastIndex(line, "\x1b]8;"); j >= 0 && !strings.HasPrefix(line[j:], ansi.ResetHyperlink()) {
			t.Errorf("line %d leaves a link open: %q", i, line)
		}
		// Each line showing part of the URL, cut or wrapped, links to all of it.
		if text := ansi.Strip(line); strings.Contains(text, "example.com/") || strings.Contains(text, "very-") || strings.Contains(text, "path/") {
			fragments++
			if !strings.Contains(line, ansi.SetHyperlink(url)) {
				t.Errorf("line %d shows part of the URL without linking it: %q", i, text)
			}
		}
	}
	if fragments < 5 { // the todo's row, and two lines each for the wrapped title and description in the details pane
		t.Errorf("URL shown on %d lines, want 5:\n%s", fragments, ansi.Strip(view))
	}

	press(m, "e")
	if _, body := m.popup(); strings.Contains(body, "\x1b]8;") {
		t.Errorf("edit form contains links: %q", body)
	}
	press(m, "ctrl+s")
	if todo, _ := s.Get(1); todo.Title != title || todo.Description != "docs: "+url {
		t.Errorf("saving changed the text: %+v", todo)
	}
}
