package main

import (
	"fmt"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/mrechtien/fluent-shell-commands/eval"
	"github.com/mrechtien/fluent-shell-commands/lang"
)

const (
	sgrReset   = "\x1b[0m"
	sgrBold    = "\x1b[1m"
	sgrDim     = "\x1b[2m"
	sgrReverse = "\x1b[7m"
	sgrRed     = "\x1b[31m"
	sgrYellow  = "\x1b[33m"
	sgrCyan    = "\x1b[36m"
)

// gutterWidth is the width of the marker and line number before a line.
const gutterWidth = 8

// row is one screen row of the document area.
type row struct {
	text   string // styled
	cursor int    // the cursor's column, or -1
}

func (t *tui) View() tea.View {
	var b []string
	b = append(b, t.statusLine())

	doc, anchor := t.documentRows()
	n := t.docRows()
	if len(doc) <= n {
		t.top = 0
	} else {
		t.top = max(anchor.from-n+1+anchor.span, min(t.top, anchor.from))
		t.top = max(0, min(t.top, len(doc)-n))
	}
	cursorY, cursorX := -1, -1
	shown := doc[t.top:min(len(doc), t.top+n)]
	for i, r := range shown {
		if r.cursor >= 0 {
			cursorY, cursorX = len(b)+i, r.cursor
		}
	}
	for _, r := range shown {
		b = append(b, r.text)
	}

	b = append(b, t.rule(t.previewTitle()))
	pane := t.previewLines()
	rows := t.previewRows()
	if len(pane) > rows {
		pane = append(pane[:rows-1], dimmed("  …"))
	}
	b = append(b, pane...)
	for len(b) < t.h-1-len(t.keyHelp()) {
		b = append(b, "")
	}
	b = append(b, t.messageLine(&cursorY, &cursorX, len(b)))
	b = append(b, t.keyHelp()...)

	for i := range b {
		b[i] = ansi.Truncate(b[i], t.w, "")
	}
	v := tea.NewView(strings.Join(b, "\n"))
	v.AltScreen = true
	if cursorY >= 0 {
		v.Cursor = tea.NewCursor(cursorX, cursorY)
		v.Cursor.Shape = tea.CursorBar
	}
	return v
}

// layout: a status line, the document, a rule, the preview, a message line
// and the key help.

func (t *tui) fixedRows() int { return 3 + len(t.keyHelp()) }

// docRows is the height of the document area, up to 3/5 of the screen:
// the document's lines plus room for the spacing of an edit, so the
// preview stays in place when an edit starts. Only a completion menu makes
// it grow for a while.
func (t *tui) docRows() int {
	need := len(t.s.Lines()) + 4
	if t.mode == editMode && t.menu != nil {
		doc, _ := t.documentRows()
		need = max(need, len(doc))
	}
	return max(3, min(need, (t.h-t.fixedRows())*3/5))
}

func (t *tui) previewRows() int { return max(1, t.h-t.fixedRows()-t.docRows()) }

func (t *tui) statusLine() string {
	name := t.path
	if name == "" {
		name = "(unsaved)"
	}
	if t.dirty() {
		name += " *"
	}
	mode := map[mode]string{focusMode: "", editMode: " · EDIT", moveMode: " · MOVE", promptMode: ""}[t.mode]
	return sgrReverse + padTo(fmt.Sprintf(" sot · %s · effects in previews: %s%s", name, t.s.Effects, mode), t.w) + sgrReset
}

// anchor is the part of the document area to keep in view.
type anchor struct{ from, span int }

// documentRows renders the document with the focus, the edit or the move,
// and returns where the action is.
func (t *tui) documentRows() ([]row, anchor) {
	var rows []row
	var at anchor
	plainRow := func(n int, marker, text string) row {
		return row{text: dimmed(fmt.Sprintf("%s%4d  ", marker, n)) + text, cursor: -1}
	}
	switch t.mode {
	case editMode:
		lines := t.base
		for i := 0; i < t.from; i++ {
			rows = append(rows, plainRow(i+1, "  ", lines[i]))
		}
		at.from = len(rows)
		rows = append(rows, row{cursor: -1}) // room above the edit
		for i, r := range t.ed.rows {
			// the prefix (indentation, "- ") is fixed: only the text is edited
			prefix, text, cursor := r.prefix(), string(r.text), -1
			if r.kind == closerRow {
				text = `'''`
			}
			avail := t.w - gutterWidth - len(prefix) - 1
			start := 0
			if i == t.ed.row {
				start = max(0, t.ed.col-avail)
				cursor = gutterWidth + len(prefix) + t.ed.col - start
			}
			text = string([]rune(text)[min(start, len([]rune(text))):])
			style := sgrBold
			if r.kind == closerRow || r.kind == noteRow {
				style = sgrDim
			}
			rows = append(rows, row{text: sgrYellow + sgrBold + fmt.Sprintf("✎ %4d  ", t.from+i+1) + sgrReset + dimmed(prefix) + style + text + sgrReset, cursor: cursor})
		}
		indent := strings.Repeat(" ", gutterWidth+len(t.ed.cur().prefix()))
		if t.hint != "" {
			rows = append(rows, row{text: dimmed(indent + t.hint), cursor: -1})
		}
		if m := t.menu; m != nil {
			rows = append(rows, t.menuRows(indent)...)
		}
		rows = append(rows, row{cursor: -1}) // room below
		at.span = len(rows) - at.from
		shift := len(t.ed.rows) - (t.to - t.from)
		for i := t.to; i < len(lines); i++ {
			rows = append(rows, plainRow(i+1+shift, "  ", lines[i]))
		}
	case moveMode:
		at.from = -1
		for i, l := range t.work {
			if !t.moving.Contains(i) {
				rows = append(rows, plainRow(i+1, "  ", l))
				continue
			}
			if at.from < 0 {
				at = anchor{len(rows), t.moving.To - t.moving.From}
			}
			ind := indentOf(l)
			text := strings.TrimLeft(l, " ")
			if i == t.moving.From {
				text = "[ " + text
			} else {
				text = "  " + text
			}
			if i == t.moving.To-1 {
				text += " ]"
			}
			rows = append(rows, row{text: sgrCyan + "↕ " + fmt.Sprintf("%4d  ", i+1) + strings.Repeat(" ", ind) + sgrReverse + text + sgrReset, cursor: -1})
		}
	default:
		lines := t.s.Lines()
		u, ok := t.focused()
		for i, l := range lines {
			if ok && u.Contains(i) {
				if i == u.From {
					at = anchor{len(rows), u.To - u.From}
				}
				rows = append(rows, row{text: sgrReverse + padTo(fmt.Sprintf("▸ %4d  %s", i+1, l), t.w) + sgrReset, cursor: -1})
				continue
			}
			rows = append(rows, plainRow(i+1, "  ", l))
		}
		if len(lines) == 0 {
			rows = append(rows, row{text: dimmed("        the document is empty: a adds a line, ? shows the keys"), cursor: -1})
		}
	}
	return rows, at
}

const menuRows = 8

// menuRows lists the candidates around the selected one.
func (t *tui) menuRows(indent string) []row {
	m := t.menu
	first := max(0, min(m.sel-menuRows/2, len(m.items)-menuRows))
	last := min(len(m.items), first+menuRows)
	width := 0
	for _, c := range m.items[first:last] {
		width = max(width, ansi.StringWidth(c.Value))
	}
	var rows []row
	if first > 0 {
		rows = append(rows, row{text: dimmed(indent + fmt.Sprintf("  ↑ %d more", first)), cursor: -1})
	}
	for i := first; i < last; i++ {
		c := m.items[i]
		text := padTo(c.Value, width)
		desc := c.Description
		if desc == "" {
			desc = c.Group
		}
		line := " " + text + "  " + dimmed(desc)
		if i == m.sel {
			line = sgrReverse + " " + text + "  " + desc + sgrReset
		}
		rows = append(rows, row{text: indent + line, cursor: -1})
	}
	if last < len(m.items) {
		rows = append(rows, row{text: dimmed(indent + fmt.Sprintf("  ↓ %d more", len(m.items)-last)), cursor: -1})
	}
	return rows
}

func (t *tui) previewTitle() string {
	title := t.previewState()
	if r := t.pv.Repeats; r > 0 && !t.help && !t.running {
		title += fmt.Sprintf(" · after %d repeat%s", r, map[bool]string{true: "", false: "s"}[r == 1])
	}
	return title
}

func (t *tui) previewState() string {
	switch {
	case t.help:
		return "keys"
	case t.running:
		return "preview: running…"
	case t.pvErr != nil:
		return "preview: error"
	case t.pv.Blocked != nil:
		return "preview: stopped"
	case t.pv.More:
		return fmt.Sprintf("preview: first %d items", len(t.pv.Items))
	case len(t.pv.Items) == 1:
		return "preview: 1 item"
	}
	return fmt.Sprintf("preview: %d items", len(t.pv.Items))
}

// previewLines renders the preview: what the chain printed, what its
// commands wrote to stderr, then the items with their ctx.
func (t *tui) previewLines() []string {
	if t.help {
		return strings.Split(strings.TrimRight(tuiHelp, "\n"), "\n")
	}
	var out []string
	for _, l := range splitLines(t.pv.Printed) {
		out = append(out, dimmed("│ ")+l)
	}
	for _, l := range splitLines(t.pv.Stderr) {
		out = append(out, sgrRed+"! "+l+sgrReset)
	}
	if t.pvErr != nil {
		out = append(out, sgrRed+"  "+t.pvErr.Error()+sgrReset)
		return out
	}
	if b := t.pv.Blocked; b != nil {
		switch {
		case t.s.Effects == lang.Ask && !t.declined:
			out = append(out, sgrYellow+fmt.Sprintf("  line %d runs %q, which has effects. Run it in previews? y / n", b.Line, b.Text)+sgrReset)
		default:
			out = append(out, dimmed(fmt.Sprintf("  the preview stops before line %d: %s has effects (:effects on runs them)", b.Line, b.Op)))
		}
		return out
	}
	for i, it := range t.pv.Items {
		text := strings.ReplaceAll(eval.Text(it.Value), "\n", " ⏎ ")
		line := "  = " + text
		if i < len(t.pv.Ctx) && len(t.pv.Ctx[i]) > 0 {
			c := t.pv.Ctx[i]
			var parts []string
			for _, name := range slices.Sorted(mapsKeys(c)) {
				parts = append(parts, name+"="+eval.Text(c[name]))
			}
			line += dimmed("    (ctx: " + strings.Join(parts, ", ") + ")")
		}
		out = append(out, line)
	}
	if t.pv.More {
		out = append(out, dimmed("  …"))
	}
	if len(out) == 0 && !t.running {
		out = append(out, dimmed("  (nothing yet)"))
	}
	return out
}

// messageLine shows the prompt, or the last message.
func (t *tui) messageLine(cursorY, cursorX *int, y int) string {
	if t.mode == promptMode {
		label := ":"
		if t.promptFor == "save" {
			label = "save as: "
		}
		*cursorY, *cursorX = y, len(label)+t.prompt.col
		return label + t.prompt.text()
	}
	if t.msg == "" {
		return ""
	}
	if t.isErr {
		return sgrRed + t.msg + sgrReset
	}
	return sgrCyan + t.msg + sgrReset
}

// keyHelp lists the keys of the mode, wrapped to the screen.
func (t *tui) keyHelp() []string {
	var keys []string
	switch t.mode {
	case editMode:
		if t.menu != nil {
			keys = []string{"⇥/↓ next", "⇧⇥/↑ previous", "⏎ take", "esc close"}
		} else {
			keys = []string{"⏎ accept", "esc cancel", "⇧⏎ new value line / text line", ". or ⇥ complete", "⇥ with nothing to complete / ⇧⇥: level"}
		}
	case moveMode:
		keys = []string{"↑↓ move", "⇥/⇧⇥ indent", "⏎ accept", "esc cancel"}
	case promptMode:
		keys = []string{"⏎ run", "esc cancel"}
	default:
		keys = []string{"↑↓ focus", "e/⏎ edit", "a/A add after/before", "⇧⏎ add a value line", "d delete", "# comment out / in", "m move", "c copy", "⇥/⇧⇥ indent", "z/Z undo/redo", "^S save", "^R run", ": command", "? help", "q quit"}
	}
	var lines []string
	line := ""
	for _, k := range keys {
		if line != "" && ansi.StringWidth(line)+2+ansi.StringWidth(k) > t.w {
			lines = append(lines, dimmed(line))
			line = ""
		}
		if line != "" {
			line += "  "
		}
		line += k
	}
	return append(lines, dimmed(line))
}

func (t *tui) rule(title string) string {
	head := "── " + title + " "
	return dimmed(head + strings.Repeat("─", max(0, t.w-ansi.StringWidth(head))))
}

func dimmed(s string) string { return sgrDim + s + sgrReset }

func padTo(s string, w int) string {
	return s + strings.Repeat(" ", max(0, w-ansi.StringWidth(s)))
}

func splitLines(s string) []string {
	if s = strings.TrimRight(s, "\n"); s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}

func mapsKeys(m map[string]any) func(func(string) bool) {
	return func(yield func(string) bool) {
		for k := range m {
			if !yield(k) {
				return
			}
		}
	}
}

const tuiHelp = `  Focus (a line is highlighted)
    ↑ ↓  k j  Home End PgUp PgDn   move the focus
    e  ⏎        edit the unit: an operator with its "- " value lines and ''' text
    a  A        add a line after / before
    ⇧⏎ (⌥⏎)     edit the unit with a new value line (or text line) at its end
    d           delete                   m  c    move / copy (↑↓ ⇥ ⇧⇥, ⏎ accepts, esc cancels)
    #           comment the unit out, with its sub-chain; # again puts it back
    ⇥  ⇧⇥       indent in / out          z  Z    undo / redo
    ^S save   ^R run for real   y/n allow a command in previews   q quit
  Edit
    ⏎ accept    esc cancel (back to the last ⇧⏎)
    ⇧⏎ (⌥⏎)  keep what is there, add a "- " value line or a line of a ''' text
    ⏎ right after : ''' or - ''' opens the value's text and its closing '''
    .  at the start: the operators; after ctx: its names
    ⇥  complete (operators, also on an empty line; ctx names; shell words)
    ⇥  ⇧⇥  with nothing to complete: the unit's level; in a ''' text, the line's
  Commands (:)
    :w [file]  :load <file>  :effects ask|on|off  :run  :clear  :q  :q!
`
