package main

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/mrechtien/go-defops/engine"
	"github.com/mrechtien/go-defops/eval"
	"github.com/mrechtien/go-defops/lang"
	"github.com/mrechtien/go-defops/spec"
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
	b = append(b, t.statusLine(), "") // a blank line above the document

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
	b = append(b, "") // and below it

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

// layout: a status line, the document between blank lines, a rule, the
// preview, a message line and the key help.

func (t *tui) fixedRows() int { return 5 + len(t.keyHelp()) }

// docRows is the height of the document area, up to 3/5 of the screen:
// the document's lines plus room for the spacing of an edit, so the
// preview stays in place when an edit starts. Only an edit that needs more
// room, such as one with a completion menu, makes it grow for a while.
func (t *tui) docRows() int {
	lines := t.s.Lines()
	need := shownRows(lines, t.inView(lines)) + 4
	if _, ok := t.headRow(); ok {
		need++
	}
	if t.mode == editMode {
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
	view := map[lang.Section]string{lang.ChainSection: "F2 CHAIN", lang.OpsSection: "F3 OPS", lang.ConstsSection: "F4 DEF", lang.IncSection: "F5 INC"}[t.view]
	rest := fmt.Sprintf(" · %s · effects in previews: %s%s", view, t.s.Effects, mode)
	// a long path gives way first, from the left: the end names the file
	if room := t.w - len([]rune(" defops · ")) - len([]rune(rest)); room > 0 && len([]rune(name)) > room {
		r := []rune(name)
		name = "…" + string(r[len(r)-max(room-1, 0):])
	}
	return sgrReverse + sgrBold + padTo(" defops · "+name+rest, t.w) + sgrReset
}

// anchor is the part of the document area to keep in view.
type anchor struct{ from, span int }

// documentRows renders the document with the focus, the edit or the move,
// and returns where the action is.
func (t *tui) documentRows() ([]row, anchor) {
	var rows []row
	var at anchor
	// plainRow renders line i of the document, numbered n
	plainRow := func(i, n int, text string) row {
		if _, bad := t.invalid[i]; bad {
			return row{text: sgrRed + sgrBold + fmt.Sprintf("✗ %4d  ", n) + sgrReset + text, cursor: -1}
		}
		return row{text: dimmed(fmt.Sprintf("  %4d  ", n)) + text, cursor: -1}
	}
	switch t.mode {
	case editMode:
		lines := t.base
		spans := t.s.Highlight(lines)
		// the rows being edited, highlighted with the lines above them
		full := append([]string(nil), lines[:t.from]...)
		for _, r := range t.ed.rows {
			full = append(full, r.prefix()+string(r.text))
		}
		edSpans := t.s.Highlight(full)[t.from:]
		shown := t.inView(lines)
		rows, _ = t.filtered(rows, lines, shown, 0, t.from, func(i int) row { return plainRow(i, i+1, paint(lines[i], spans[i], "")) })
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
			var shownText string
			if r.kind == closerRow || r.kind == noteRow || r.fixed {
				shownText = dimmed(string([]rune(text)[min(start, len([]rune(text))):]))
			} else {
				painted := paint(prefix+text, edSpans[i], "")
				shownText = ansi.Cut(painted, ansi.StringWidth(prefix)+start, ansi.StringWidth(painted))
			}
			rows = append(rows, row{text: sgrYellow + sgrBold + fmt.Sprintf("✎ %4d  ", t.from+i+1) + sgrReset + dimmed(prefix) + shownText, cursor: cursor})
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
		rows, _ = t.filtered(rows, lines, shown, t.to, len(lines), func(i int) row { return plainRow(i, i+1+shift, paint(lines[i], spans[i], "")) })
	case moveMode:
		shown := t.inView(t.work)
		for i := t.moving.From; i < t.moving.To; i++ {
			shown[i] = true
		}
		var pos []int
		rows, pos = t.filtered(rows, t.work, shown, 0, len(t.work), func(i int) row {
			l := t.work[i]
			if !t.moving.Contains(i) {
				return row{text: dimmed(fmt.Sprintf("  %4d  ", i+1)) + l, cursor: -1}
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
			return row{text: sgrCyan + "↕ " + fmt.Sprintf("%4d  ", i+1) + strings.Repeat(" ", ind) + sgrReverse + text + sgrReset, cursor: -1}
		})
		at = anchor{pos[t.moving.From], t.moving.To - t.moving.From}
	default:
		lines := t.s.Lines()
		spans := t.s.Highlight(lines)
		u, ok := t.focused()
		var pos []int
		rows, pos = t.filtered(rows, lines, t.inView(lines), 0, len(lines), func(i int) row {
			if ok && u.Contains(i) {
				gutter := fmt.Sprintf("▸ %4d  ", i+1)
				if _, bad := t.invalid[i]; bad {
					gutter = sgrRed + fmt.Sprintf("✗ %4d  ", i+1)
				}
				return row{text: focusRow(gutter, lines[i], spans[i]), cursor: -1}
			}
			return plainRow(i, i+1, paint(lines[i], spans[i], ""))
		})
		if ok && !isHeadRow(u) {
			at = anchor{pos[u.From], u.To - u.From}
		}
		if d, shown := t.headRow(); shown {
			// the def: or ops: row, written with its first declaration
			r := len(rows)
			if d < len(lines) {
				r = pos[d]
			}
			kw, note := headKeyword[t.view]+":", "   (e, ⏎ or a adds "+article(headWhat[t.view])+")"
			text := dimmed("        " + kw + note)
			if isHeadRow(u) {
				text = focusRow("▸       ", kw, []lang.Span{{From: 0, To: len(kw), Token: lang.Keyword}}) + dimmed(note)
				at = anchor{r, 1}
			} else if at.from >= r {
				at.from++
			}
			rows = append(rows[:r], append([]row{{text: text, cursor: -1}}, rows[r:]...)...)
		}
		if !ok {
			rows = append(rows, row{text: dimmed("        " + t.emptyView(len(lines) == 0)), cursor: -1})
		}
	}
	return rows, at
}

// article puts a or an before a word.
func article(word string) string {
	if strings.ContainsAny(word[:1], "aeiou") {
		return "an " + word
	}
	return "a " + word
}

// focusRow renders a line of the focused unit: the marker and line number
// in bold, and the line's text, not its indentation, on the current-line
// band, styled by its spans.
func focusRow(gutter, line string, spans []lang.Span) string {
	ind := indentOf(line)
	text := line[ind:]
	if text == "" {
		return sgrBold + gutter + sgrReset
	}
	shifted := make([]lang.Span, 0, len(spans))
	for _, s := range spans {
		if s.From >= ind {
			shifted = append(shifted, lang.Span{From: s.From - ind, To: s.To - ind, Token: s.Token})
		}
	}
	return sgrBold + gutter + sgrReset + line[:ind] + paint(text, shifted, sgrLine)
}

// emptyView says what to do when the view shows nothing.
func (t *tui) emptyView(empty bool) string {
	switch {
	case empty:
		return "the document is empty: a adds a line, F1 shows the keys"
	case t.view == lang.ConstsSection:
		return "no constants yet: a adds one"
	case t.view == lang.OpsSection:
		return "no operations declared yet: a adds one under ops:, name: params, with its body indented below it"
	case t.view == lang.IncSection:
		return "no includes yet: a adds a path"
	}
	return "no chain yet: a adds its first operation"
}

// filtered appends to rows the lines from..to that are shown, with one row
// for each run of lines of one section that are not, and returns where each
// line went (indexed from from).
func (t *tui) filtered(rows []row, lines []string, shown []bool, from, to int, render func(i int) row) ([]row, []int) {
	secs := lang.SectionsOf(lines)
	pos := make([]int, to-from)
	gap := 0
	var gapOf lang.Section
	flush := func() {
		if gap > 0 {
			rows = append(rows, gapRow(gap, gapOf))
			gap = 0
		}
	}
	for i := from; i < to; i++ {
		if !shown[i] {
			if gap > 0 && secs[i] != gapOf {
				flush()
			}
			pos[i-from] = len(rows)
			gap, gapOf = gap+1, secs[i]
			continue
		}
		flush()
		pos[i-from] = len(rows)
		rows = append(rows, render(i))
	}
	flush()
	return rows, pos
}

// gapRow stands for n lines of section s that are not shown.
func gapRow(n int, s lang.Section) row {
	plural := "s"
	if n == 1 {
		plural = ""
	}
	return row{text: dimmed(fmt.Sprintf("        ⋯ %d line%s of %s (%s)", n, plural, label(s), viewKey[s])), cursor: -1}
}

// shownRows counts the rows the shown lines take, a gap row for each run of
// hidden lines of one section included.
func shownRows(lines []string, shown []bool) int {
	secs := lang.SectionsOf(lines)
	n := 0
	for i, s := range shown {
		if s || i == 0 || shown[i-1] || secs[i] != secs[i-1] {
			n++
		}
	}
	return n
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
	case t.view == lang.IncSection:
		inc, err := t.includes()
		switch {
		case err != nil:
			return "includes: error"
		case len(inc) == 1:
			return "includes: 1 file"
		}
		return fmt.Sprintf("includes: %d files", len(inc))
	case t.running:
		return "preview: running…"
	case errors.As(t.pvErr, new(*engine.MissingError)):
		return "preview: needs values"
	case t.pvErr != nil:
		return "preview: error"
	case t.pv.Blocked != nil:
		return "preview: stopped"
	case t.view == lang.ConstsSection:
		if len(t.pv.Consts) == 1 {
			return "values: 1 constant"
		}
		return fmt.Sprintf("values: %d constants", len(t.pv.Consts))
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
	if t.view == lang.IncSection {
		return t.incLines()
	}
	var out []string
	for _, l := range splitLines(t.pv.Printed) {
		out = append(out, dimmed("│ ")+l)
	}
	for _, l := range splitLines(t.pv.Stderr) {
		out = append(out, sgrRed+"! "+l+sgrReset)
	}
	var missing *engine.MissingError
	if errors.As(t.pvErr, &missing) {
		out = append(out, sgrYellow+"  previews need a value for each constant declared without one: v on its line in def: (F4) gives one, kept for this session, never saved"+sgrReset)
		if t.view == lang.ConstsSection {
			return append(out, t.constLines()...)
		}
		for _, c := range missing.Consts {
			line := "    " + c.Name
			if c.Doc != "" {
				line += dimmed("    " + c.Doc)
			}
			out = append(out, line)
		}
		return out
	}
	if t.pvErr != nil {
		out = append(out, sgrRed+"  "+t.pvErr.Error()+sgrReset)
		return out
	}
	if t.view == lang.ConstsSection {
		return append(out, t.constLines()...)
	}
	if b := t.pv.Blocked; b != nil {
		return append(out, t.blockedLine(b))
	}
	for i, it := range t.pv.Items {
		text := strings.ReplaceAll(eval.Text(it.Value), "\n", " ⏎ ")
		line := "  = " + text
		if names := namesText(it); names != "" {
			line += dimmed("    with " + names)
		}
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

// constLines shows the constants' values, in their order: what the defs
// page has instead of the chain's items. A value an operation line works out
// says which; one a step with effects has not given yet shows as …
func (t *tui) constLines() []string {
	var out []string
	if b := t.pv.Blocked; b != nil {
		out = append(out, t.blockedLine(b))
	}
	width := 0
	for _, k := range t.pv.Consts {
		width = max(width, len(k.Name))
	}
	for _, k := range t.pv.Consts {
		value := dimmed("…")
		given, isGiven := t.s.Values[k.Name]
		switch v, ok := t.pv.Defs[k.Name]; {
		case ok:
			value = constText(v)
		case isGiven:
			value = given
		case k.Required:
			value = sgrYellow + "?" + sgrReset
		case k.Value != "" && !k.Expr && k.Chain == nil && !strings.HasPrefix(k.Value, "$"):
			value = k.Value // a literal, as written, when no run worked it out
		}
		line := "  " + padTo(k.Name, width) + " = " + strings.ReplaceAll(value, "\n", " ⏎ ")
		switch {
		case isGiven:
			line += dimmed("    (preview value: v changes it)")
		case k.Required:
			line += dimmed("    (required: v gives it a value for previews)")
		case k.Chain != nil:
			line += dimmed(fmt.Sprintf("    (%s, line %d)", k.Chain.Op, k.Line))
		}
		out = append(out, line)
	}
	if len(t.pv.Consts) == 0 && !t.running {
		out = append(out, dimmed("  (no constants yet)"))
	}
	return out
}

// blockedLine asks to allow the step with effects the preview stopped
// before, or says it stopped there.
func (t *tui) blockedLine(b *lang.BlockedError) string {
	if t.s.Effects == lang.Ask && !t.declined {
		return sgrYellow + fmt.Sprintf("  line %d runs %q, which has effects. Run it in previews? y / n", b.Line, b.Text) + sgrReset
	}
	return dimmed(fmt.Sprintf("  the preview stops before line %d: %s has effects (:effects on runs them)", b.Line, b.Op))
}

// constText writes a constant's value the way def: declares it: strings
// in quotes, other values in their text form.
func constText(v any) string {
	if s, ok := v.(string); ok {
		return strconv.Quote(s)
	}
	return eval.Text(v)
}

// messageLine shows the prompt, or the last message.
func (t *tui) messageLine(cursorY, cursorX *int, y int) string {
	if t.mode == promptMode {
		label := ":"
		if t.promptFor == "save" {
			label = "save as: "
		}
		if name, ok := strings.CutPrefix(t.promptFor, valuePrompt); ok {
			label = name + " for previews and ^R, not saved (empty: none) = "
		}
		*cursorY, *cursorX = y, len(label)+t.prompt.col
		return label + t.prompt.text()
	}
	if t.mode == focusMode && (t.msg == "" || t.isErr) {
		// the problem of the focused lines, if they have one
		if u, ok := t.focused(); ok {
			for i := u.From; i < u.To; i++ {
				if why, bad := t.invalid[i]; bad {
					return sgrRed + fmt.Sprintf("line %d: %s", i+1, why) + sgrReset
				}
			}
			for i := u.From; i < u.To; i++ {
				if note, ok := t.notes[i]; ok {
					return sgrYellow + fmt.Sprintf("line %d: %s", i+1, note) + sgrReset
				}
			}
		}
	}
	if t.msg == "" {
		return ""
	}
	msg := t.msg
	if first, rest, several := strings.Cut(msg, "\n"); several {
		msg = fmt.Sprintf("%s (and %d more)", first, strings.Count(rest, "\n")+1)
	}
	if t.isErr {
		return sgrRed + msg + sgrReset
	}
	return sgrCyan + msg + sgrReset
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
		keys = []string{"↑↓ focus", "e/⏎ edit", "a/A add after/before", "⇧⏎ add a value line", "d delete", "# comment out / in", "m move", "c copy", "⇥/⇧⇥ indent", "z/Z undo/redo", "^S save", "^R run", ": command", "F1/? help", "F2 chain", "F3 ops", "F4 def", "F5 inc", "q quit"}
	}
	var lines []string
	line := ""
	for _, k := range keys {
		if line != "" && ansi.StringWidth(line)+2+ansi.StringWidth(k) > t.w {
			lines = append(lines, sgrBold+line+sgrReset)
			line = ""
		}
		if line != "" {
			line += "  "
		}
		line += k
	}
	return append(lines, sgrBold+line+sgrReset)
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

const tuiHelp = `  Views (any time but during an edit or a move)
    F1 (or ? in focus) this help   F2 the chain (the start)   F3 the operations, ops:   F4 the constants, def:
    F5 the includes, inc:
  Focus (a line is highlighted)
    ↑ ↓  k j  Home End PgUp PgDn   move the focus
    e  ⏎        edit the unit: an operation with its "- " value lines and ''' text
    a  A        add a line after / before
    ⇧⏎ (⌥⏎)     edit the unit with a new value line (or text line) at its end
    d           delete                   m  c    move / copy (↑↓ ⇥ ⇧⇥, ⏎ accepts, esc cancels)
    #           comment the unit out, with its sub-chain; # again puts it back
    ⇥  ⇧⇥       indent in / out          z  Z    undo / redo
    ^S save   ^R run for real   y/n allow a command in previews   q quit
    v           in def: (F4), the focused constant's value for previews and ^R (kept for the session, never saved)
  Edit
    ⏎ accept    esc cancel (back to the last ⇧⏎)
    ⇧⏎ (⌥⏎)  keep what is there, add a "- " value line or a line of a ''' text
    ⏎ right after : ''' or - ''' opens the value's text and its closing '''
    .  at the start: the operations; after ctx: its names
    $  in an expression: the constants, def.<name>; in a shell line: $it, ctx, $def_<name>
    ⇥  complete (operations, also on an empty line; ctx names; shell words)
    ⇥  ⇧⇥  with nothing to complete: the unit's level; in a ''' text, the line's
  Commands (:)
    :w [file]  :load <file>  :effects ask|on|off  :run  :clear  :q  :q!
    :value [name[=value]]  a constant's value for previews and ^R (name alone: none; nothing: list them)
`

// includes returns what the document includes, read again only when the
// document changed.
func (t *tui) includes() ([]spec.Included, error) {
	if text := t.s.Text(); text != t.incText || t.incStale {
		t.incText, t.incStale = text, false
		t.inc, t.incErr = t.s.Includes()
	}
	return t.inc, t.incErr
}

// incLines renders the includes view's pane: each file included, by which
// file if not by this one, and what it declares.
func (t *tui) incLines() []string {
	inc, err := t.includes()
	if err != nil {
		return []string{sgrRed + "  " + err.Error() + sgrReset}
	}
	var out []string
	for _, f := range inc {
		line := "  " + f.Path
		if f.By != "" {
			line += dimmed(fmt.Sprintf("    (from %s, line %d)", f.By, f.Line))
		}
		out = append(out, line)
		if len(f.Consts) > 0 {
			out = append(out, dimmed("      def: ")+strings.Join(f.Consts, ", "))
		}
		if len(f.Operations) > 0 {
			out = append(out, dimmed("      ops: ")+strings.Join(f.Operations, ", "))
		}
		if len(f.Consts)+len(f.Operations) == 0 {
			out = append(out, dimmed("      declares nothing"))
		}
	}
	return out
}
