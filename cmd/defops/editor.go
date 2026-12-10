package main

import (
	"errors"
	"strings"
	"unicode"

	"github.com/mrechtien/go-definition-operation-stream/lang"
	"github.com/mrechtien/go-definition-operation-stream/spec"
)

// rowKind is what a line of an edited unit is.
type rowKind int

const (
	// opRow is the operation line.
	opRow rowKind = iota
	// valueRow is a `- ` value line of the operation (under def:, a
	// name=value line).
	valueRow
	// contentRow is a line of a block value's text, or of a list or map
	// written over several lines (the line that closes it too).
	contentRow
	// closerRow is the ''' that closes a block value; it is not edited.
	closerRow
	// noteRow is a comment or blank line within the unit.
	noteRow
)

// erow is a line being edited: a fixed prefix (its indentation, and `- `
// for a value line) and the text after it, which is what can be edited.
type erow struct {
	kind   rowKind
	indent int
	dash   bool
	text   []rune
	// fixed is set on a def: or ops: line: it heads its constants or
	// operations and is not edited
	fixed bool
}

func (r erow) prefix() string {
	p := strings.Repeat(" ", r.indent)
	if r.dash {
		p += "- "
	}
	return p
}

func (r erow) String() string {
	if r.kind == closerRow {
		return r.prefix() + `'''`
	}
	return r.prefix() + string(r.text)
}

// editor holds the unit being edited, with a cursor in the text of a row.
type editor struct {
	rows     []erow
	row, col int
	// valueLines says why an operation takes no `- ` value lines; nil: all
	// do
	valueLines func(name string) error
}

// errNoOperation is addLine's answer for a line that is not an operation,
// such as a comment.
var errNoOperation = errors.New("only an operation takes value lines")

// newEditor reads the lines of a unit: an operation line with the lines
// that belong to it. Value lines go one level below the operation, the
// lines of a block value one level below the line that opens it.
func newEditor(lines []string) editor {
	if len(lines) == 0 {
		lines = []string{""}
	}
	first := lines[0]
	ind := indentOf(first)
	rows := []erow{{kind: opRow, indent: ind, text: []rune(strings.TrimLeft(first, " "))}}
	name, _, _ := strings.Cut(strings.TrimSpace(first), ":")
	consts := strings.TrimSpace(name) == spec.KeywordConsts
	switch strings.TrimSpace(first) {
	case spec.KeywordConsts + ":", spec.KeywordOperation + ":", spec.KeywordIncludes + ":":
		rows[0].fixed = true
	}
	// content reads the lines of a value from line i on: those of a block
	// up to its closing ''' or, with brackets open, those of a list or map
	// up to the one that closes them, keeping their indentation relative to
	// each other.
	content := func(i, base int, brackets []byte) int {
		j := i
		block := len(brackets) == 0
		for j < len(lines) && block && strings.TrimSpace(lines[j]) != `'''` {
			j++
		}
		for j < len(lines) && len(brackets) > 0 {
			if t := strings.TrimSpace(lines[j]); t != "" && !strings.HasPrefix(t, "#") {
				brackets = spec.Brackets(brackets, t)
			}
			j++
		}
		common := -1
		for _, l := range lines[i:j] {
			if strings.TrimSpace(l) != "" && (common < 0 || indentOf(l) < common) {
				common = indentOf(l)
			}
		}
		for _, l := range lines[i:j] {
			rows = append(rows, erow{kind: contentRow, indent: base, text: []rune(strip(l, max(common, 0)))})
		}
		if block && j < len(lines) {
			rows = append(rows, erow{kind: closerRow, indent: base})
			j++
		}
		return j
	}
	i := 1
	if lang.OpenBlock(first) {
		i = content(1, ind+lang.IndentStep, opened(first))
	}
	for i < len(lines) {
		l := lines[i]
		t := strings.TrimSpace(l)
		i++
		switch {
		case strings.HasPrefix(t, "#") || t == "":
			rows = append(rows, erow{kind: noteRow, indent: indentOf(l), text: []rune(strings.TrimLeft(l, " "))})
		case strings.HasPrefix(t, "-"):
			v := strings.TrimSpace(t[1:])
			rows = append(rows, erow{kind: valueRow, indent: ind + lang.IndentStep, dash: true, text: []rune(v)})
			if lang.OpenBlock(t) {
				i = content(i, ind+2*lang.IndentStep, opened(t))
			}
		case consts:
			rows = append(rows, erow{kind: valueRow, indent: ind + lang.IndentStep, text: []rune(t)})
			if lang.OpenBlock(t) {
				i = content(i, ind+2*lang.IndentStep, opened(t)) // name=op: ''' and its text, or a list or map
			}
		default:
			rows = append(rows, erow{kind: noteRow, indent: indentOf(l), text: []rune(strings.TrimLeft(l, " "))})
		}
	}
	if rows[0].fixed && len(rows) == 1 {
		// a def:, ops: or inc: line alone: room for its first constant,
		// operation or path
		rows = append(rows, erow{kind: valueRow, indent: ind + lang.IndentStep, dash: strings.TrimSpace(name) == spec.KeywordIncludes})
	}
	e := editor{rows: rows}
	e.row = e.lastEditable()
	e.col = len(e.rows[e.row].text)
	return e
}

// opened returns the brackets a line leaves open for the lines below it,
// or nil.
func opened(line string) []byte {
	if !spec.OpensBrackets(line) {
		return nil
	}
	return spec.Brackets(nil, strings.TrimSpace(line))
}

// lineEditor edits a single line of free text, such as a command.
func lineEditor(text string) editor {
	return editor{rows: []erow{{kind: noteRow, text: []rune(text)}}, col: len([]rune(text))}
}

// strip removes up to n leading spaces.
func strip(line string, n int) string {
	i := 0
	for i < n && i < len(line) && line[i] == ' ' {
		i++
	}
	return line[i:]
}

// lines returns the unit as document lines. Empty value lines are left
// out: a `- ` without a value means nothing.
func (e *editor) lines() []string {
	var out []string
	for _, r := range e.rows {
		if r.kind == valueRow && strings.TrimSpace(string(r.text)) == "" {
			continue
		}
		out = append(out, strings.TrimRight(r.String(), " "))
	}
	if len(out) == 1 && e.rows[0].fixed {
		return nil // a def: line without constants is not kept
	}
	return out
}

func (e *editor) text() string { return string(e.rows[e.row].text) }

func (e *editor) cur() *erow { return &e.rows[e.row] }

// typed is the text of the cursor's row up to the cursor.
func (e *editor) typed() string { return string(e.cur().text[:e.col]) }

func (e *editor) editable(i int) bool { return e.rows[i].kind != closerRow && !e.rows[i].fixed }

func (e *editor) lastEditable() int {
	for i := len(e.rows) - 1; i > 0; i-- {
		if e.editable(i) {
			return i
		}
	}
	return 0
}

// insert types s at the cursor. In a block value's text, newlines start new
// lines of it; elsewhere they become spaces.
func (e *editor) insert(s string) {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	if e.cur().kind != contentRow {
		s = strings.ReplaceAll(s, "\n", " ")
	}
	parts := strings.Split(s, "\n")
	r := e.cur()
	tail := append([]rune(nil), r.text[e.col:]...)
	r.text = append(r.text[:e.col], []rune(parts[0])...)
	e.col = len(r.text)
	for _, p := range parts[1:] {
		e.openRow(erow{kind: contentRow, indent: e.cur().indent, text: []rune(p)})
	}
	e.cur().text = append(e.cur().text, tail...)
}

// openRow inserts r below the cursor's row and moves to its end.
func (e *editor) openRow(r erow) {
	e.rows = append(e.rows[:e.row+1], append([]erow{r}, e.rows[e.row+1:]...)...)
	e.row++
	e.col = len(r.text)
}

// deleteBack removes n runes before the cursor.
func (e *editor) deleteBack(n int) {
	n = min(n, e.col)
	r := e.cur()
	r.text = append(r.text[:e.col-n], r.text[e.col:]...)
	e.col -= n
}

// backspace deletes the rune before the cursor. At the start of a line, an
// empty value or comment line goes away, and a line of a value's text
// joins the one above.
func (e *editor) backspace() {
	if e.col > 0 {
		e.deleteBack(1)
		return
	}
	r := e.cur()
	if e.row == 0 || r.kind == opRow {
		return
	}
	if e.row == 1 && !e.editable(0) && len(e.rows) == 2 {
		return // the only line that can be edited stays
	}
	prev := e.rows[e.row-1]
	switch {
	case r.kind == contentRow && prev.kind == contentRow:
		e.col = len(prev.text)
		e.rows[e.row-1].text = append(prev.text, r.text...)
		e.removeRow()
	case len(r.text) == 0 && r.kind != contentRow:
		e.removeRow()
		e.col = len(e.cur().text)
	case len(r.text) == 0 && prev.kind != contentRow:
		e.removeRow() // the first line of a value's text, when there are more
		e.col = len(e.cur().text)
	}
}

// removeRow drops the cursor's row; the cursor goes to the row above.
func (e *editor) removeRow() {
	e.rows = append(e.rows[:e.row], e.rows[e.row+1:]...)
	e.row--
	for e.row > 0 && !e.editable(e.row) {
		e.row--
	}
	if !e.editable(e.row) {
		e.down() // below a def: line
	}
	e.col = min(e.col, len(e.cur().text))
}

func (e *editor) del() {
	r := e.cur()
	if e.col < len(r.text) {
		r.text = append(r.text[:e.col], r.text[e.col+1:]...)
		return
	}
	if r.kind == contentRow && e.row+1 < len(e.rows) && e.rows[e.row+1].kind == contentRow {
		r.text = append(r.text, e.rows[e.row+1].text...)
		e.rows = append(e.rows[:e.row+1], e.rows[e.row+2:]...)
	}
}

func (e *editor) left() {
	if e.col > 0 {
		e.col--
	} else if e.up() {
		e.col = len(e.cur().text)
	}
}

func (e *editor) right() {
	if e.col < len(e.cur().text) {
		e.col++
	} else if e.down() {
		e.col = 0
	}
}

// up moves to the editable row above, if there is one.
func (e *editor) up() bool {
	for i := e.row - 1; i >= 0; i-- {
		if e.editable(i) {
			e.row, e.col = i, min(e.col, len(e.rows[i].text))
			return true
		}
	}
	return false
}

// down moves to the editable row below, if there is one.
func (e *editor) down() bool {
	for i := e.row + 1; i < len(e.rows); i++ {
		if e.editable(i) {
			e.row, e.col = i, min(e.col, len(e.rows[i].text))
			return true
		}
	}
	return false
}

func (e *editor) home() {
	// first to the text after leading blanks, then to the start
	lead := len(e.cur().text) - len(strings.TrimLeft(string(e.cur().text), " "))
	if e.col != lead {
		e.col = lead
	} else {
		e.col = 0
	}
}

func (e *editor) end() { e.col = len(e.cur().text) }

func (e *editor) wordLeft() {
	r := e.cur().text
	for e.col > 0 && !isWord(r[e.col-1]) {
		e.col--
	}
	for e.col > 0 && isWord(r[e.col-1]) {
		e.col--
	}
}

func (e *editor) wordRight() {
	r := e.cur().text
	for e.col < len(r) && !isWord(r[e.col]) {
		e.col++
	}
	for e.col < len(r) && isWord(r[e.col]) {
		e.col++
	}
}

func (e *editor) deleteWordBack() {
	at := e.col
	e.wordLeft()
	n := at - e.col
	e.col = at
	e.deleteBack(n)
}

func (e *editor) killToStart() { e.deleteBack(e.col) }

func (e *editor) killToEnd() { e.cur().text = e.cur().text[:e.col] }

func isWord(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' }

// shift moves the whole unit by delta columns, not below 0.
func (e *editor) shift(delta int) {
	if e.rows[0].indent+delta < 0 {
		delta = -e.rows[0].indent
	}
	for i := range e.rows {
		e.rows[i].indent = max(0, e.rows[i].indent+delta)
	}
}

// opens reports whether row i opens a block value whose text is not there
// yet.
func (e *editor) opens(i int) bool {
	r := e.rows[i]
	if r.kind != opRow && r.kind != valueRow {
		return false
	}
	if !lang.OpenBlock(r.String()) {
		return false
	}
	return i+1 >= len(e.rows) || (e.rows[i+1].kind != contentRow && e.rows[i+1].kind != closerRow)
}

// expand opens the text of the value that row i starts, with its closing
// line, and moves into it: for a list or map, a line for its first element,
// one step in, above the line that closes it.
func (e *editor) expand(i int) {
	base := e.rows[i].indent + lang.IndentStep
	e.row = i
	closer := erow{kind: closerRow, indent: base}
	if open := opened(e.rows[i].String()); len(open) > 0 {
		var close []rune
		for k := len(open) - 1; k >= 0; k-- {
			close = append(close, []rune(spec.Closer(string(open[k])))...)
		}
		closer = erow{kind: contentRow, indent: base, text: close}
		e.openRow(erow{kind: contentRow, indent: base, text: []rune(strings.Repeat(" ", lang.IndentStep))})
	} else {
		e.openRow(erow{kind: contentRow, indent: base})
	}
	e.rows = append(e.rows[:e.row+1], append([]erow{closer}, e.rows[e.row+1:]...)...)
}

// addLine adds a line to the unit below the cursor's: within a block value
// (or on the line that opens it, while its text is not there), a line of
// its text; on an operation line that opens one, its first line; otherwise a
// value line of the operation, if it takes values, after the cursor's value
// and its text.
func (e *editor) addLine() error {
	r := e.cur()
	switch {
	case e.closesList(e.row) && e.col == len(r.text):
		// after a list or map: the next value
		if o := e.rows[e.owner(e.row)]; o.kind == valueRow {
			e.insertRow(e.row+1, erow{kind: valueRow, indent: o.indent, dash: o.dash})
			return nil
		}
		return e.addValue()
	case r.kind == contentRow:
		// split the line at the cursor, keeping its indentation
		lead := len(r.text) - len(strings.TrimLeft(string(r.text), " "))
		tail := []rune(strings.TrimLeft(string(r.text[e.col:]), " "))
		r.text = r.text[:e.col]
		e.openRow(erow{kind: contentRow, indent: r.indent, text: append([]rune(strings.Repeat(" ", lead)), tail...)})
		e.col = lead
	case (r.kind == opRow || r.kind == valueRow) && lang.OpenBlock(r.String()):
		if e.opens(e.row) {
			e.expand(e.row)
			return nil
		}
		if r.kind == valueRow {
			// the value's text is there: the next value after it
			j := e.row + 1
			for j < len(e.rows) && e.rows[j].kind == contentRow {
				j++
			}
			if j < len(e.rows) && e.rows[j].kind == closerRow {
				j++
			}
			e.insertRow(j, erow{kind: valueRow, indent: r.indent, dash: r.dash})
			return nil
		}
		e.openRow(erow{kind: contentRow, indent: e.rows[e.row+1].indent})
	default:
		return e.addValue()
	}
	return nil
}

// owner returns the row whose value row i is a line of: the closest row
// above it that is not.
func (e *editor) owner(i int) int {
	for i > 0 && (e.rows[i].kind == contentRow || e.rows[i].kind == closerRow) {
		i--
	}
	return i
}

// closesList reports whether row i is the last line of a list or map
// written over several lines.
func (e *editor) closesList(i int) bool {
	if e.rows[i].kind != contentRow || (i+1 < len(e.rows) && e.rows[i+1].kind == contentRow) {
		return false
	}
	return len(opened(e.rows[e.owner(i)].String())) > 0
}

// addValue adds a value line of the operation, if it takes values, below
// the cursor's row.
func (e *editor) addValue() error {
	op := e.rows[0]
	name, _, _ := strings.Cut(strings.TrimSpace(string(op.text)), ":")
	name = strings.TrimSpace(name)
	if !spec.ValidOperation(name) {
		return errNoOperation // a comment, a blank line
	}
	if op.fixed && name == spec.KeywordOperation {
		return errors.New("an operation's body goes on lines of its own: ⏎ accepts it, then a adds them below it")
	}
	if e.valueLines != nil {
		if err := e.valueLines(name); err != nil {
			return err
		}
	}
	consts := name == spec.KeywordConsts
	e.openRow(erow{kind: valueRow, indent: op.indent + lang.IndentStep, dash: !consts})
	return nil
}

// lastValue returns the last value line (or constant), or 0 if there is
// none.
func (e *editor) lastValue() int {
	for i := len(e.rows) - 1; i > 0; i-- {
		if e.rows[i].kind == valueRow {
			return i
		}
	}
	return 0
}

// insertRow puts r in at row i and moves the cursor to it.
func (e *editor) insertRow(i int, r erow) {
	e.rows = append(e.rows[:i], append([]erow{r}, e.rows[i:]...)...)
	e.row, e.col = i, len(r.text)
}

// lineOf returns the line of the unit that row i is written to.
func (e *editor) lineOf(i int) int {
	n := 0
	for _, r := range e.rows[:i] {
		if r.kind != valueRow || strings.TrimSpace(string(r.text)) != "" {
			n++
		}
	}
	return n
}

// completing is the line completion reads for the cursor's row, up to the
// cursor: a value line or a line of a block value is read as the text after
// its operation's colon, so completion knows whose value it is.
func (e *editor) completing() string {
	r := e.cur()
	if r.kind != valueRow && r.kind != contentRow {
		return r.prefix() + e.typed()
	}
	op := e.rows[0]
	name, _, _ := strings.Cut(string(op.text), ":")
	head := strings.Repeat(" ", op.indent) + strings.TrimSpace(name) + ": "
	if r.kind == valueRow {
		return head + e.typed()
	}
	if op.fixed {
		// a line of a constant's ''' value: read after the constant's line
		for i := e.row - 1; i > 0; i-- {
			if e.rows[i].kind == valueRow {
				return e.rows[i].String() + "\n" + string(r.text[:e.col])
			}
		}
	}
	return head + `'''` + "\n" + string(r.text[:e.col])
}

func indentOf(line string) int { return len(line) - len(strings.TrimLeft(line, " ")) }
