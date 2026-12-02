package main

import (
	"slices"
	"strings"
	"unicode"

	tea "charm.land/bubbletea/v2"
)

// Vim-style normal mode for the add/edit form. The helpers below work on rune
// offsets into a field's value, newlines included.

func lineStart(r []rune, p int) int {
	for p > 0 && r[p-1] != '\n' {
		p--
	}
	return p
}

// lineEnd returns the offset of the newline ending p's line, or len(r).
func lineEnd(r []rune, p int) int {
	for p < len(r) && r[p] != '\n' {
		p++
	}
	return p
}

func firstNonBlank(r []rune, p int) int {
	p = lineStart(r, p)
	for p < len(r) && (r[p] == ' ' || r[p] == '\t') {
		p++
	}
	return p
}

// class splits runes into blanks (0), word characters (1) and punctuation (2), as vim's w, b and e do.
func class(c rune) int {
	switch {
	case unicode.IsSpace(c):
		return 0
	case c == '_' || unicode.IsLetter(c) || unicode.IsDigit(c):
		return 1
	}
	return 2
}

// runEnd returns the end of the run of same-class runes starting at p < len(r).
func runEnd(r []rune, p int) int {
	c := class(r[p])
	for p < len(r) && class(r[p]) == c {
		p++
	}
	return p
}

func wordForward(r []rune, p int) int {
	if p < len(r) && class(r[p]) != 0 {
		p = runEnd(r, p)
	}
	for p < len(r) && class(r[p]) == 0 {
		p++
	}
	return p
}

func wordBackward(r []rune, p int) int {
	for p > 0 && class(r[p-1]) == 0 {
		p--
	}
	if p > 0 {
		c := class(r[p-1])
		for p > 0 && class(r[p-1]) == c {
			p--
		}
	}
	return p
}

func wordEnd(r []rune, p int) int {
	p++
	for p < len(r) && class(r[p]) == 0 {
		p++
	}
	if p >= len(r) {
		return max(0, len(r)-1)
	}
	return runEnd(r, p) - 1
}

// onChar keeps p on a character of its line, as vim's normal mode does.
func onChar(r []rune, p int) int {
	if p == lineEnd(r, p) && p > lineStart(r, p) {
		p--
	}
	return p
}

// motion returns where key moves the cursor from p, and whether an operator
// over the motion includes the rune it lands on.
func motion(r []rune, p int, key string) (to int, inclusive, ok bool) {
	switch key {
	case "h", "left", "backspace":
		return max(lineStart(r, p), p-1), false, true
	case "l", "right":
		return min(lineEnd(r, p), p+1), false, true
	case "w":
		return wordForward(r, p), false, true
	case "b":
		return wordBackward(r, p), false, true
	case "e":
		return wordEnd(r, p), true, true
	case "0", "home":
		return lineStart(r, p), false, true
	case "^":
		return firstNonBlank(r, p), false, true
	case "$", "end":
		return lineEnd(r, p), false, true
	}
	return p, false, false
}

// deleteLines deletes the whole lines in from..to, a line start and a line end,
// with one of their newlines and returns the new text and cursor.
func deleteLines(r []rune, from, to int) ([]rune, int) {
	if to < len(r) {
		to++
	} else if from > 0 {
		from--
	}
	r = slices.Delete(r, from, to)
	return r, firstNonBlank(r, from)
}

// operate deletes the text that op ("d" or "c") followed by key covers from p
// and returns the new text and cursor. dd and cc work on the whole line.
func operate(r []rune, p int, op, key string) ([]rune, int, bool) {
	var from, to int
	switch {
	case key == op:
		from, to = lineStart(r, p), lineEnd(r, p)
		if op == "d" {
			r, p = deleteLines(r, from, to)
			return r, p, true
		}
	case op == "c" && key == "w" && p < len(r) && class(r[p]) != 0:
		from, to = p, runEnd(r, p) // cw changes to the end of the word, like ce
	default:
		t, inclusive, ok := motion(r, p, key)
		if !ok {
			return r, p, false
		}
		if key == "w" {
			t = min(t, lineEnd(r, p)) // dw stops at the end of the line
		}
		from, to = min(p, t), max(p, t)
		if inclusive {
			to = min(len(r), to+1)
		}
	}
	return slices.Delete(r, from, to), from, true
}

// text returns the focused form field's value and cursor offset.
func (m *model) text() ([]rune, int) {
	if m.field < len(m.in) {
		return []rune(m.in[m.field].Value()), m.in[m.field].Position()
	}
	r, p := []rune(m.desc.Value()), 0
	for range m.desc.Line() {
		p = lineEnd(r, p) + 1
	}
	return r, p + m.desc.Column()
}

// setText sets the focused form field's value, if it changed, and moves its cursor to offset p.
func (m *model) setText(r []rune, p int) {
	s := string(r)
	if m.field < len(m.in) {
		if m.in[m.field].Value() != s {
			m.in[m.field].SetValue(s)
		}
		m.in[m.field].SetCursor(p)
		return
	}
	if m.desc.Value() != s {
		m.desc.SetValue(s)
	}
	// The textarea only moves between rows a (wrapped) line at a time.
	for row := strings.Count(string(r[:p]), "\n"); m.desc.Line() != row; {
		line, col := m.desc.Line(), m.desc.Column()
		if line < row {
			m.desc.CursorDown()
		} else {
			m.desc.CursorUp()
		}
		if m.desc.Line() == line && m.desc.Column() == col {
			break
		}
	}
	m.desc.SetCursorColumn(p - lineStart(r, p))
}

// clamp keeps the cursor on a character while in normal mode.
func (m *model) clamp() {
	if r, p := m.text(); onChar(r, p) != p {
		m.setText(r, onChar(r, p))
	}
}

func (m *model) insert(r []rune, p int) {
	m.normal = false
	m.setText(r, p)
}

// updateNormal handles a key in the form's normal and visual line modes. Keys it doesn't know are ignored.
func (m *model) updateNormal(key string) tea.Cmd {
	r, p := m.text()
	op := m.pending
	m.pending = ""
	if op == "g" {
		if key == "g" {
			m.setText(r, firstNonBlank(r, 0))
		}
		return nil
	}
	if m.visual {
		m.updateVisual(r, p, key)
		return nil
	}
	if op == "" {
		if s, ok := map[string]string{"x": "dl", "delete": "dl", "D": "d$", "C": "c$"}[key]; ok {
			op, key = s[:1], s[1:]
		}
	}
	if op != "" {
		if r, p, ok := operate(r, p, op, key); ok && op == "c" {
			m.insert(r, p)
		} else if ok {
			m.setText(r, onChar(r, p))
		}
		return nil
	}

	desc := m.field == len(m.in)
	switch key {
	case "d", "c", "g":
		m.pending = key
	case "V":
		m.visual, m.anchor = true, p
	case "i":
		m.insert(r, p)
	case "a":
		m.insert(r, min(p+1, lineEnd(r, p)))
	case "I":
		m.insert(r, firstNonBlank(r, p))
	case "A":
		m.insert(r, lineEnd(r, p))
	case "o":
		if desc {
			at := lineEnd(r, p)
			m.insert(slices.Insert(r, at, '\n'), at+1)
		}
	case "O":
		if desc {
			at := lineStart(r, p)
			m.insert(slices.Insert(r, at, '\n'), at)
		}
	case "j", "down":
		if !desc {
			if m.field == len(m.in)-1 {
				m.desc.MoveToBegin()
			}
			return m.focusField(m.field + 1)
		}
		m.move(r, p, key)
	case "k", "up":
		if !desc || m.desc.Line() == 0 {
			return m.focusField(max(0, m.field-1))
		}
		m.move(r, p, key)
	default:
		m.move(r, p, key)
	}
	return nil
}

// updateVisual handles a key in visual line mode, which selects the whole
// lines from the one at m.anchor to the cursor's.
func (m *model) updateVisual(r []rune, p int, key string) {
	from, to := lineStart(r, min(m.anchor, p)), lineEnd(r, max(m.anchor, p))
	switch key {
	case "g":
		m.pending = key
	case "V":
		m.visual = false
	case "d", "x":
		m.visual = false
		r, p = deleteLines(r, from, to)
		m.setText(r, onChar(r, p))
	case "c":
		m.visual = false
		m.insert(slices.Delete(r, from, to), from)
	default:
		m.move(r, p, key)
	}
}

// move handles the cursor motions normal and visual line mode share. j and k
// move within the description only.
func (m *model) move(r []rune, p int, key string) {
	switch key {
	case "G":
		m.setText(r, firstNonBlank(r, len(r)))
	case "j", "down", "k", "up":
		if m.field < len(m.in) {
			return
		}
		// Unlike the textarea's arrow keys, j and k move by whole lines, not wrapped screen lines.
		at := lineStart(r, p)
		if key == "j" || key == "down" {
			if at = lineEnd(r, p) + 1; at > len(r) {
				return
			}
		} else if at == 0 {
			return
		} else {
			at = lineStart(r, at-1)
		}
		m.setText(r, onChar(r, min(at+p-lineStart(r, p), lineEnd(r, at))))
	default:
		if to, _, ok := motion(r, p, key); ok {
			m.setText(r, onChar(r, to))
		}
	}
}

// highlight shows the visual line selection in the description; popup
// highlights single-line fields. Outside visual mode it clears any selection.
func (m *model) highlight() {
	m.desc.ClearSelection()
	if !m.visual || m.field < len(m.in) {
		return
	}
	r, p := m.text()
	first := strings.Count(string(r[:min(m.anchor, p)]), "\n")
	last := strings.Count(string(r[:max(m.anchor, p)]), "\n")
	// The textarea only takes a selection in screen coordinates, as from a mouse drag.
	m.desc.BeginSelection(0, m.screenY(first))
	if last+1 < m.desc.LineCount() {
		m.desc.ExtendSelection(0, m.screenY(last+1))
	} else {
		m.desc.ExtendSelection(1<<30, 1<<30) // the end of the text
	}
	m.desc.EndSelection()
	m.setText(r, p) // the drag moved the cursor
}

// screenY returns the textarea-relative y of the first screen line of the description's line row.
func (m *model) screenY(row int) int {
	y := -m.desc.ScrollYOffset()
	for m.desc.PositionAt(0, y).Row < row {
		y++
	}
	return y
}
