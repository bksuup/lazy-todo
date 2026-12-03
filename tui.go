package main

import (
	"cmp"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"charm.land/bubbles/v2/textarea"
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

type mode int

const (
	browsing     mode = iota
	editing           // add/edit todo form
	naming            // new category prompt
	confirming        // y/n question
	choosing          // state prompt
	prioritizing      // priority prompt
	helping
)

var (
	focusColor  = lipgloss.Color("2")
	borderColor = lipgloss.Color("8")
	selFocused  = lipgloss.NewStyle().Reverse(true)
	selBlurred  = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("4"))
	level1      = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("4"))
	level2      = lipgloss.NewStyle().Foreground(lipgloss.Color("5"))
	prioStyles  = map[int]lipgloss.Style{
		1: lipgloss.NewStyle().Foreground(lipgloss.Color("1")),
		2: lipgloss.NewStyle().Foreground(lipgloss.Color("3")),
		3: lipgloss.NewStyle().Foreground(lipgloss.Color("6")),
	}
	headerStyle = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("3"))
	errStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("1"))
	hintStyle   = lipgloss.NewStyle().Faint(true)
	stateKeys   = map[string]string{"t": StateTodo, "w": StateWait, "b": StateBlocked, "d": StateDone}
	stateStyles = map[string]lipgloss.Style{
		StateTodo:    lipgloss.NewStyle().Foreground(lipgloss.Color("2")),
		StateWait:    lipgloss.NewStyle().Foreground(lipgloss.Color("3")),
		StateBlocked: lipgloss.NewStyle().Foreground(lipgloss.Color("1")),
		StateDone:    lipgloss.NewStyle().Foreground(lipgloss.Color("8")),
	}
	sgrRE = regexp.MustCompile(`\x1b\[[0-9;:]*m`)
)

const helpList = `List
  j/k        move (or ↓/↑)
  tab, enter show/hide the details pane,
             fold/unfold a heading
  e          edit todo
  a          add todo (low, in default)
  space      set state: t TODO, w WAIT,
             b BLOCKED, d DONE (marks done)
  p          set priority: 1 high, 2 medium,
             3 low; on a category heading:
             toggle persistent
  u          reopen a done todo
  d          delete todo, or category heading
             (needs no open todos)
  g, G       next/previous grouping: priority,
             category, status
  r          recently done (last 7 days)
  n          new category (persistent; shown
             grouped by category)
  ?          help
  q          quit`

const helpForm = `Add form (plain typing)
  enter      next field; new line in Description
  ctrl+s     save
  empty      Category, Priority: use the default
  tab        in Category: accept the suggested
             category (↑/↓ pick another)
  esc        cancel (twice once you typed)
Edit form (opens in normal mode)
  esc        cancel, twice if changed
             (insert mode: back to normal)
  tab        next field (shift+tab: previous)
  enter      insert mode: as in the add form
  ctrl+s     save
  Priority   high/1, medium/2, low/3
Form normal mode (vim)
  i a I A    insert at/after cursor, line start/end
  o O        open line below/above (Description)
  h l, w b e move by character, word
  0 ^ $      line start, first non-blank, end
  j/k        next/previous line or field
  gg G       first/last line
  x D        delete character, to end of line
  d c        delete/change: dd dw de d$ cc cw C …
  V          visual line mode: select lines with
             j/k gg G, then d/x delete, c change`

// grouping is what the list's headings group todos by; g and G cycle through them.
type grouping int

const (
	byPriority grouping = iota
	byCategory
	byStatus
	groupings // how many there are
)

var (
	groupingNames = [groupings]string{"priority", "category", "status"}
	openStates    = []string{StateTodo, StateWait, StateBlocked} // the status headings, in this order
)

// row is a line of the list: a group heading (t is nil) or a todo in group.
type row struct {
	group string
	t     *Todo
}

type model struct {
	s             *Store
	width, height int
	mode          mode
	groupBy       grouping
	recent        bool // list todos done in the last 7 days
	cats          []Category
	todos         []Todo
	catW          int // widest category in todos, for the list's category column
	rows          []row
	cur           int             // selected row
	top           int             // first list line shown
	details       bool            // details pane shown below the list
	folded        map[string]bool // group headings hiding their todos
	err           error

	editID  int64              // 0 while adding
	field   int                // focused form field; len(in) is the description
	in      [3]textinput.Model // title, category, priority
	desc    textarea.Model
	normal  bool            // form is in vim normal mode, else insert mode
	visual  bool            // visual line mode, within normal mode
	anchor  int             // where visual line mode started, as a rune offset into the field
	pending string          // normal-mode operator waiting for its motion: d, c or g
	orig    [4]string       // the form's values when it opened
	discard bool            // esc was pressed once on a changed form
	name    textinput.Model // new category

	question string
	onYes    func() error
}

func newModel(s *Store) *model {
	m := &model{s: s, desc: textarea.New(), name: textinput.New(), folded: map[string]bool{}}
	m.desc.ShowLineNumbers = false
	m.desc.Prompt = ""
	st := m.desc.Styles()
	st.Focused.Selection = selFocused
	m.desc.SetStyles(st)
	for i := range m.in {
		m.in[i] = textinput.New()
		m.in[i].Prompt = ""
	}
	m.in[1].ShowSuggestions = true // existing categories, matched ignoring case
	m.name.Prompt = "New category: "
	m.reload(0)
	return m
}

func (m *model) Init() tea.Cmd { return nil }

// group is the heading t is listed under.
func (m *model) group(t Todo) string {
	switch m.groupBy {
	case byCategory:
		return t.Category
	case byStatus:
		return t.State
	}
	return priorities[t.Priority]
}

func (m *model) selected() (Todo, bool) {
	if m.cur < len(m.rows) && m.rows[m.cur].t != nil {
		return *m.rows[m.cur].t, true
	}
	return Todo{}, false
}

// heading returns the selected group heading, if a heading is selected.
func (m *model) heading() (string, bool) {
	if m.cur < len(m.rows) && m.rows[m.cur].t == nil {
		return m.rows[m.cur].group, true
	}
	return "", false
}

// reload re-reads the store and rebuilds the rows, keeping the todo with id
// sel selected (its heading if folded), else the selected heading, else the
// cursor position.
func (m *model) reload(sel int64) {
	var prev row
	if m.cur < len(m.rows) {
		prev = m.rows[m.cur]
	}
	cats, err := m.s.Categories()
	if err != nil {
		m.err = err
		return
	}
	var todos []Todo
	if m.recent {
		todos, err = m.s.Completed(time.Now().Add(-7 * 24 * time.Hour))
	} else {
		todos, err = m.s.List() // by priority, the order within each group
	}
	if err != nil {
		m.err = err
		return
	}
	m.cats, m.todos, m.rows, m.catW = cats, todos, nil, 0
	for _, t := range todos {
		m.catW = max(m.catW, ansi.StringWidth(t.Category))
	}
	if m.recent {
		for i := range todos {
			m.rows = append(m.rows, row{t: &todos[i]})
		}
	} else {
		var groups []string
		switch m.groupBy {
		case byCategory: // every category, also without open todos
			for _, c := range cats {
				groups = append(groups, c.Name)
			}
		case byPriority, byStatus: // only those with open todos
			all := priorities[1:]
			if m.groupBy == byStatus {
				all = openStates
			}
			for _, g := range all {
				if slices.ContainsFunc(todos, func(t Todo) bool { return m.group(t) == g }) {
					groups = append(groups, g)
				}
			}
		}
		for _, t := range todos {
			if t.ID == sel && m.folded[m.group(t)] {
				sel, prev = 0, row{group: m.group(t)}
			}
		}
		for _, g := range groups {
			m.rows = append(m.rows, row{group: g})
			for i := range todos {
				if !m.folded[g] && m.group(todos[i]) == g {
					m.rows = append(m.rows, row{group: g, t: &todos[i]})
				}
			}
		}
	}
	if i := slices.IndexFunc(m.rows, func(r row) bool {
		if sel != 0 {
			return r.t != nil && r.t.ID == sel
		}
		return r.t == nil && prev.t == nil && r.group == prev.group
	}); i >= 0 {
		m.cur = i
	}
	m.cur = max(0, min(m.cur, len(m.rows)-1))
}

// do shows err, if any, and refreshes the view after a store change.
func (m *model) do(err error) {
	m.err = err
	t, _ := m.selected()
	m.reload(t.ID)
}

func (m *model) ask(question string, onYes func() error) {
	m.mode, m.question, m.onYes = confirming, question, onYes
}

// split returns the heights of the list box and of the box below it: the
// form, help or the details pane.
func (m *model) split() (listH, popH int) {
	avail := m.height - 1 // minibuffer
	switch {
	case m.mode == editing:
		return avail - avail*2/3, avail * 2 / 3
	case m.mode == helping:
		return 0, avail
	case m.details:
		return avail - avail/2, avail / 2
	}
	return avail, 0
}

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		for i := range m.in {
			m.in[i].SetWidth(m.width - 2 - len(formLabels[0]) - 1)
		}
		m.name.SetWidth(m.width - len(m.name.Prompt) - 1)
		m.desc.SetWidth(m.width - 2)
		m.desc.SetHeight(max(1, (m.height-1)*2/3-len(formLabels)-2)) // popup minus fields, label and borders
		return m, nil
	case tea.KeyPressMsg:
		if msg.String() == "ctrl+c" {
			return m, tea.Quit
		}
		m.err = nil
		switch m.mode {
		case editing:
			return m.updateForm(msg)
		case naming:
			return m.updateNaming(msg)
		case confirming:
			m.mode = browsing
			if msg.String() == "y" {
				m.do(m.onYes())
			}
			return m, nil
		case choosing:
			m.mode = browsing
			if state, ok := stateKeys[msg.String()]; ok {
				t, _ := m.selected()
				m.do(m.s.SetState(t.ID, state))
			}
			return m, nil
		case prioritizing:
			m.mode = browsing
			if p, err := parsePriority(msg.String()); err == nil { // 1, 2 or 3
				t, _ := m.selected()
				m.do(m.s.SetPriority(t.ID, p))
			}
			return m, nil
		case helping:
			m.mode = browsing
			return m, nil
		}
		return m.updateBrowsing(msg)
	}
	return m.updateInput(msg)
}

func (m *model) updateBrowsing(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	t, hasTodo := m.selected()
	head, onHead := m.heading()
	catHead := onHead && m.groupBy == byCategory
	switch msg.String() {
	case "q":
		return m, tea.Quit
	case "?":
		m.mode = helping
	case "j", "down":
		m.cur = min(m.cur+1, max(0, len(m.rows)-1))
	case "k", "up":
		m.cur = max(m.cur-1, 0)
	case "g", "G", "shift+g":
		if !m.recent { // the Done view has no groups
			// Folds stay, by heading name, so coming back to a grouping keeps them.
			step := grouping(1)
			if msg.String() != "g" {
				step = groupings - 1 // one back
			}
			m.groupBy = (m.groupBy + step) % groupings
			m.reload(t.ID)
		}
	case "r":
		m.recent = !m.recent
		m.reload(t.ID)
	case "u":
		if hasTodo {
			m.do(m.s.Reopen(t.ID))
		}
	case "a":
		return m, m.openForm(Todo{Category: defaultCategory, Priority: 3}) // whatever is selected
	case "n":
		m.mode = naming
		m.name.SetValue("")
		return m, m.name.Focus()
	case "tab", "enter":
		switch {
		case onHead:
			m.folded[head] = !m.folded[head]
			m.reload(0)
		case hasTodo:
			m.details = !m.details
		}
	case "e":
		if hasTodo {
			return m, m.edit(t)
		}
	case "space":
		if hasTodo {
			m.mode = choosing
		}
	case "d":
		// Say why a category can't go before asking, not after a yes.
		i := slices.IndexFunc(m.cats, func(c Category) bool { return c.Name == head })
		switch {
		case hasTodo:
			m.ask(fmt.Sprintf("Delete todo #%d %q?", t.ID, t.Title), func() error { return m.s.Remove(t.ID) })
		case !catHead:
		case head == defaultCategory:
			m.err = fmt.Errorf("the %q category cannot be removed", head)
		case i >= 0 && m.cats[i].Active > 0:
			m.err = fmt.Errorf("category %q still has %d open todo(s)", head, m.cats[i].Active)
		default:
			m.ask(fmt.Sprintf("Delete category %q?", head), func() error { return m.s.RemoveCategory(head) })
		}
	case "p":
		i := slices.IndexFunc(m.cats, func(c Category) bool { return c.Name == head })
		switch {
		case hasTodo:
			if m.editable(t) {
				m.mode = prioritizing
			}
		case catHead && i >= 0:
			m.do(m.s.NewCategory(head, !m.cats[i].Persistent))
		}
	}
	return m, nil
}

func (m *model) edit(t Todo) tea.Cmd {
	if !m.editable(t) {
		return nil
	}
	return m.openForm(t)
}

// editable reports whether t is open, else says why it can't be changed.
func (m *model) editable(t Todo) bool {
	if t.State == StateDone {
		m.err = fmt.Errorf("todo #%d is done; press u to reopen it before editing", t.ID)
		return false
	}
	return true
}

// openForm opens the form to edit t, or to add a todo when t.ID is 0. Adding
// is plain typing with t's category and priority as placeholder defaults;
// editing uses vim modes.
func (m *model) openForm(t Todo) tea.Cmd {
	m.mode, m.editID, m.normal = editing, t.ID, t.ID != 0
	m.in[0].SetValue(t.Title)
	m.in[1].SetValue(t.Category)
	m.in[2].SetValue(priorities[t.Priority])
	m.in[1].Placeholder, m.in[2].Placeholder = "", ""
	if m.adding() {
		m.in[1].SetValue("")
		m.in[2].SetValue("")
		m.in[1].Placeholder, m.in[2].Placeholder = t.Category, priorities[t.Priority]
	}
	names := make([]string, len(m.cats))
	for i, c := range m.cats {
		names[i] = c.Name
	}
	m.in[1].SetSuggestions(names)
	m.desc.SetValue(t.Description)
	// Like vim opening a file, start in normal mode at the beginning of each field.
	for i := range m.in {
		m.in[i].CursorStart()
	}
	m.desc.MoveToBegin()
	m.orig = m.values()
	return m.focusField(0)
}

// values returns the form's title, category, priority and description.
func (m *model) values() [4]string {
	return [4]string{m.in[0].Value(), m.in[1].Value(), m.in[2].Value(), m.desc.Value()}
}

func (m *model) adding() bool { return m.editID == 0 }

func (m *model) focusField(i int) tea.Cmd {
	m.field, m.pending, m.visual = i, "", false
	m.highlight()
	for j := range m.in {
		m.in[j].Blur()
	}
	m.desc.Blur()
	var cmd tea.Cmd
	if i < len(m.in) {
		cmd = m.in[i].Focus()
	} else {
		cmd = m.desc.Focus()
	}
	if m.normal {
		m.clamp()
	}
	return cmd
}

func (m *model) updateForm(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	discard := m.discard
	m.discard = false
	switch msg.String() {
	case "esc":
		switch {
		case m.pending != "":
			m.pending = ""
		case m.visual:
			m.visual = false
		case !m.adding() && !m.normal: // like vim, step back onto the last typed character
			m.normal = true
			r, p := m.text()
			m.setText(r, onChar(r, max(lineStart(r, p), p-1)))
		case m.values() != m.orig && !discard:
			m.discard = true
			m.err = errors.New("unsaved changes: esc again to discard them, ctrl+s to save")
		default:
			m.mode = browsing
		}
		m.highlight()
		return m, nil
	case "tab":
		// Accept a suggested category, spelled as it exists ("clea" → "cleanup").
		if sug := m.in[1].CurrentSuggestion(); m.field == 1 && !m.normal && sug != "" && sug != m.in[1].Value() {
			m.in[1].SetValue(sug)
			m.in[1].CursorEnd()
			return m, nil
		}
		return m, m.focusField((m.field + 1) % (len(m.in) + 1))
	case "shift+tab":
		return m, m.focusField((m.field + len(m.in)) % (len(m.in) + 1))
	case "ctrl+s":
		m.save()
		return m, nil
	case "enter": // in Description insert mode it falls through to a new line
		switch {
		case m.normal:
			return m, nil // ctrl+s saves
		case m.field == 0 && strings.TrimSpace(m.in[0].Value()) == "":
			m.err = errors.New("title must not be empty")
			return m, nil
		case m.field < len(m.in):
			return m, m.focusField(m.field + 1)
		}
	}
	if m.normal {
		cmd := m.updateNormal(msg.String())
		m.highlight()
		return m, cmd
	}
	return m.updateInput(msg)
}

func (m *model) save() {
	// An empty field takes its placeholder, which is only set while adding.
	title, cat := strings.TrimSpace(m.in[0].Value()), cmp.Or(strings.TrimSpace(m.in[1].Value()), m.in[1].Placeholder)
	p, err := parsePriority(cmp.Or(strings.TrimSpace(m.in[2].Value()), m.in[2].Placeholder))
	cat = m.category(cat)
	switch {
	case title == "":
		err = errors.New("title must not be empty")
	case cat == "":
		err = errors.New("category must not be empty")
	}
	if err != nil {
		m.err = err
		return
	}
	t := Todo{ID: m.editID, Title: title, Description: m.desc.Value(), Category: cat, Priority: p}
	if t.ID == 0 {
		t.ID, err = m.s.Add(t)
	} else {
		err = m.s.Edit(t)
	}
	if err != nil {
		m.err = err
		return
	}
	if saved, err := m.s.Get(t.ID); err == nil {
		t = saved // with its state, the heading when grouped by status
	}
	m.mode = browsing
	m.recent = m.recent && !m.adding() // a new todo is open, so show the open todos
	delete(m.folded, m.group(t))       // show the todo just added or moved
	m.reload(t.ID)
}

// category returns the existing category named s, matched exactly or else
// ignoring case ("CLEANUP" is cleanup), or s when there is none.
func (m *model) category(s string) string {
	if slices.ContainsFunc(m.cats, func(c Category) bool { return c.Name == s }) {
		return s
	}
	if i := slices.IndexFunc(m.cats, func(c Category) bool { return strings.EqualFold(c.Name, s) }); i >= 0 {
		return m.cats[i].Name
	}
	return s
}

func (m *model) updateNaming(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc":
		m.mode = browsing
	case "enter":
		name := strings.TrimSpace(m.name.Value())
		if name == "" {
			m.err = errors.New("category must not be empty")
			return m, nil
		}
		// Only the category view lists empty categories.
		m.mode, m.recent, m.groupBy = browsing, false, byCategory
		m.do(m.s.NewCategory(m.category(name), true))
	default:
		return m.updateInput(msg)
	}
	return m, nil
}

// updateInput forwards msg (keys, cursor blinks) to the focused text field.
func (m *model) updateInput(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	switch {
	case m.mode == naming:
		m.name, cmd = m.name.Update(msg)
	case m.mode == editing && m.field < len(m.in):
		m.in[m.field], cmd = m.in[m.field].Update(msg)
	case m.mode == editing:
		m.desc, cmd = m.desc.Update(msg)
	}
	return m, cmd
}

func (m *model) View() tea.View {
	v := tea.NewView(m.render())
	v.AltScreen = true
	return v
}

// render lays out, top to bottom: the list box, the box below it (form, help
// or details) when open, and the status line.
func (m *model) render() string {
	if m.width < 40 || m.height < 12 {
		return "Terminal too small, please enlarge it."
	}
	listH, popH := m.split()
	popFocused := m.mode == editing || m.mode == helping
	var out []string
	if listH > 0 {
		title, count := "Todos · by "+groupingNames[m.groupBy], fmt.Sprintf("%d open", len(m.todos))
		if m.recent {
			title, count = "Done · last 7 days", fmt.Sprintf("%d done", len(m.todos))
		}
		lines, cur := m.listLines()
		// Scroll only as far as needed to keep the selected line in view.
		m.top = max(0, cur-(listH-2)+1, min(m.top, cur, len(lines)-(listH-2)))
		out = box(title, count, lines, m.top, cur, m.width, listH, !popFocused)
	}
	if popH > 0 {
		title, body := m.popup()
		out = append(out, box(title, "", strings.Split(ansi.Wrap(body, m.width-2, ""), "\n"), 0, -1, m.width, popH, popFocused)...)
	}
	return strings.Join(append(out, ansi.Truncate(m.minibuffer(), m.width, "…")), "\n")
}

// listLines returns the list as org-style headings, and the line of the
// selected row (-1 if none).
func (m *model) listLines() (lines []string, cur int) {
	if len(m.rows) == 0 {
		if m.recent {
			return []string{"No todos completed in the last 7 days"}, -1
		}
		return []string{"No current issues open"}, -1
	}
	for i, r := range m.rows {
		switch {
		case r.t != nil:
			lines = append(lines, m.todoLine(*r.t))
		case i > 0:
			lines = append(lines, "", m.headingLine(r.group)) // a blank line between groups
		default:
			lines = append(lines, m.headingLine(r.group))
		}
		if i == m.cur {
			cur = len(lines) - 1
		}
	}
	return lines, cur
}

// headingLine renders group g as "▾ name count", with ▸ when folded.
func (m *model) headingLine(g string) string {
	n := 0
	for _, t := range m.todos {
		if m.group(t) == g {
			n++
		}
	}
	arrow := "▾"
	if m.folded[g] {
		arrow = "▸"
	}
	s := " " + level1.Render(arrow+" "+g) + hintStyle.Render(fmt.Sprintf("  %d", n))
	if i := slices.IndexFunc(m.cats, func(c Category) bool { return c.Name == g }); m.groupBy == byCategory && i >= 0 && m.cats[i].Persistent {
		return withTag(s, "persistent", m.width-3)
	}
	return s
}

// todoLine renders t in columns: state, priority and category, leaving out
// the one its heading shows, then its title.
// The Done view shows state and priority, and adds its category and
// completion time on the right.
func (m *model) todoLine(t Todo) string {
	s := "    "
	if m.recent {
		s = " "
	}
	if m.recent || m.groupBy != byStatus {
		s += stateStyles[t.State].Render(t.State) + strings.Repeat(" ", len(StateBlocked)+2-len(t.State))
	}
	if m.recent || m.groupBy != byPriority {
		p := priorities[t.Priority]
		s += prioStyles[t.Priority].Render(p) + strings.Repeat(" ", len("medium")+2-len(p))
	}
	if !m.recent && m.groupBy != byCategory {
		s += hintStyle.Render(t.Category) + strings.Repeat(" ", m.catW+2-ansi.StringWidth(t.Category))
	}
	s += linkify(t.Title)
	tag := ""
	if m.recent {
		tag = t.Category
	}
	if m.recent && t.Completed != 0 {
		tag += "  " + time.Unix(t.Completed, 0).Format("Jan 02 15:04")
	}
	return withTag(s, tag, m.width-3)
}

// withTag right-aligns an org tag after s in a line of width w, cutting s to fit.
func withTag(s, tag string, w int) string {
	if tag == "" {
		return s
	}
	tw := ansi.StringWidth(tag)
	s = ansi.Truncate(s, max(0, w-tw-1), "…")
	return s + strings.Repeat(" ", max(1, w-tw-ansi.StringWidth(s))) + hintStyle.Render(tag)
}

// details lists t's fields except its created time, then a divider of the given width and the description.
func details(t Todo, width int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Title:     %s\nCategory:  %s\nPriority:  %s\nState:     %s\n", t.Title, t.Category,
		prioStyles[t.Priority].Render(priorities[t.Priority]), stateStyles[t.State].Render(t.State))
	if t.Completed != 0 {
		b.WriteString("Closed:    " + time.Unix(t.Completed, 0).Format("2006-01-02 Mon 15:04") + "\n")
	}
	b.WriteString(hintStyle.Render(strings.Repeat("─", width)) + "\nDescription:")
	if t.Description == "" {
		return b.String() + hintStyle.Render(" (none)")
	}
	return b.String() + "\n" + t.Description
}

var formLabels = []string{"Title:    ", "Category: ", "Priority: ", "Description:"}

func (m *model) popup() (title, body string) {
	switch m.mode {
	case editing:
	case helping:
		if m.width >= 102 {
			return "Help", lipgloss.JoinHorizontal(lipgloss.Top, lipgloss.NewStyle().Width(50).Render(helpList), helpForm)
		}
		return "Help", helpList + "\n" + helpForm
	default:
		t, ok := m.selected()
		if !ok {
			return "Details", hintStyle.Render("Select a todo to see its details")
		}
		// lipgloss.Wrap keeps links open across wrapped lines.
		return fmt.Sprintf("Details · #%d", t.ID), lipgloss.Wrap(linkify(details(t, m.width-2)), m.width-2, "")
	}
	title = "Add todo"
	if m.editID != 0 {
		title = fmt.Sprintf("Edit todo #%d", m.editID)
	}
	switch {
	case m.adding():
	case m.visual:
		title += " · VISUAL LINE"
	case m.normal:
		title += " · NORMAL"
	default:
		title += " · INSERT"
	}
	var b strings.Builder
	for i, l := range formLabels {
		if i == m.field {
			l = headerStyle.Render(l)
		}
		b.WriteString(l)
		switch {
		case i == len(m.in):
		case m.visual && i == m.field:
			b.WriteString(selFocused.Render(cmp.Or(m.in[i].Value(), " ")))
		default:
			b.WriteString(m.in[i].View())
		}
		b.WriteString("\n")
	}
	return title, b.String() + m.desc.View()
}

// minibuffer is the bottom line: an error, a prompt or the key hints.
func (m *model) minibuffer() string {
	if m.err != nil {
		return errStyle.Render("error: " + m.err.Error())
	}
	_, catHead := m.heading()
	catHead = catHead && m.groupBy == byCategory
	hint := "? help • tab details/fold • a add • e edit • space state • p priority • d delete • g/G group • r done • q quit"
	switch {
	case m.mode == naming:
		return m.name.View()
	case m.mode == confirming:
		return m.question + " (y or n)"
	case m.mode == choosing:
		t, _ := m.selected()
		var b strings.Builder
		fmt.Fprintf(&b, "Set state of %q:", t.Title)
		for _, k := range []string{"t", "w", "b", "d"} {
			fmt.Fprintf(&b, " [%s] %s", k, stateStyles[stateKeys[k]].Render(stateKeys[k]))
		}
		return b.String() + hintStyle.Render(" • any other key cancels")
	case m.mode == prioritizing:
		t, _ := m.selected()
		var b strings.Builder
		fmt.Fprintf(&b, "Set priority of %q:", t.Title)
		for i, p := range priorities[1:] {
			fmt.Fprintf(&b, " [%d] %s", i+1, prioStyles[i+1].Render(p))
		}
		return b.String() + hintStyle.Render(" • any other key cancels")
	case m.mode == editing && m.adding():
		hint = "enter next field (new line in Description) • tab field or accept category • ctrl+s save • esc cancel"
	case m.mode == editing && m.visual:
		hint = "esc/V normal • j/k gg G select lines • d/x delete • c change • ctrl+s save"
	case m.mode == editing && m.normal:
		hint = "esc cancel • ctrl+s save • i/a insert • V visual • hjkl w b e 0 $ move • x dd"
	case m.mode == editing:
		hint = "esc normal mode • enter/tab next field (new line in Description) • ctrl+s save"
	case m.mode == helping:
		hint = "any key closes help"
	case m.recent:
		hint = "? help • tab details • space state • u reopen • d delete • r back to open todos • q quit"
	case catHead:
		hint = "tab fold • a add • n new category • p persistent • d delete category • ? help • q quit"
	}
	return hintStyle.Render(hint)
}

// box draws lines in a w×h rounded border, green when focused, with title in
// the top border and footer at the right of the bottom one. It shows lines
// from top on and highlights line cur like fit.
func box(title, footer string, lines []string, top, cur, w, h int, focused bool) []string {
	color, sel := borderColor, selBlurred
	if focused {
		color, sel = focusColor, selFocused
	}
	bs := lipgloss.NewStyle().Foreground(color)
	edge := func(left, text, right string, alignRight bool) string {
		if text != "" {
			text = ansi.Truncate(" "+text+" ", w-3, "…")
		}
		fill := strings.Repeat("─", max(0, w-3-ansi.StringWidth(text)))
		if alignRight {
			return bs.Render(left + fill + text + "─" + right)
		}
		return bs.Render(left + "─" + text + fill + right)
	}
	out := []string{edge("╭", title, "╮", false)}
	for _, l := range fit(lines, top, cur, w-2, h-2, sel) {
		out = append(out, bs.Render("│")+l+bs.Render("│"))
	}
	return append(out, edge("╰", footer, "╯", true))
}

// fit cuts lines, from top on, to a w×h block, padding every line to w, and
// highlights line cur (-1 for none) with sel.
// shortcut: the popup cuts off text taller than it; add scrolling if help or forms outgrow it.
func fit(lines []string, top, cur, w, h int, sel lipgloss.Style) []string {
	out := make([]string, h)
	for i := range out {
		l := ""
		if j := top + i; j < len(lines) {
			l = ansi.Truncate(lines[j], w, "…")
			if j == cur {
				// Inner colors (state, priority) would end the highlight at their reset; OSC 8 links stay.
				l = sel.Width(w).Render(sgrRE.ReplaceAllString(l, ""))
			}
		}
		out[i] = l + strings.Repeat(" ", max(0, w-ansi.StringWidth(l)))
	}
	return out
}

var urlRE = regexp.MustCompile(`https?://[^\s<>"'\x00-\x1f\x7f]+`)

// linkify makes the http(s) URLs in s clickable as OSC 8 terminal hyperlinks.
func linkify(s string) string {
	return urlRE.ReplaceAllStringFunc(s, func(u string) string {
		end := len(strings.TrimRight(u, ".,;:!?)"))
		// Keep closing parentheses that close one in the URL, as in Wikipedia links.
		for end < len(u) && u[end] == ')' && strings.Count(u[:end], "(") > strings.Count(u[:end], ")") {
			end++
		}
		if strings.HasSuffix(u[:end], "://") {
			return u
		}
		return ansi.SetHyperlink(u[:end]) + u[:end] + ansi.ResetHyperlink() + u[end:]
	})
}
