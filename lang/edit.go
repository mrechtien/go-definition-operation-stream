package lang

import (
	"fmt"
	"strings"

	"github.com/mrechtien/go-defops/spec"
)

// Unit is what the document is navigated and edited by: one line, or all
// lines of a block value. From and To are line indexes counted from 0, To
// exclusive.
type Unit struct{ From, To int }

// Contains reports whether line i (from 0) belongs to the unit.
func (u Unit) Contains(i int) bool { return u.From <= i && i < u.To }

// state is a version of the document, for Undo.
type state struct {
	lines []string
	point int
}

// Units splits the document into its units.
func (s *Session) Units() []Unit { return UnitsOf(s.lines) }

// UnitsOf splits lines into units. An operation's unit holds the lines that
// belong to it and cannot be separated from it: its `- ` value lines, the
// lines of its block values, and for def: its constants, with comments and
// blank lines between them. A unit commented out by ToggleComment stays one
// unit. Other lines are units of their own. It works on any lines, also ones
// that do not parse.
func UnitsOf(lines []string) []Unit {
	var units []Unit
	for i := 0; i < len(lines); {
		u := Unit{i, unitEnd(lines, i)}
		units = append(units, u)
		i = u.To
	}
	return units
}

// unitEnd returns where the unit that starts at line i ends.
func unitEnd(lines []string, i int) int {
	t := strings.TrimSpace(lines[i])
	if strings.HasPrefix(t, "#") {
		return commentedEnd(lines, i)
	}
	if t == "" {
		return i + 1
	}
	end := blockEnd(lines, i)
	if strings.HasPrefix(t, "-") {
		return end // a value line without its operation
	}
	name, _, _ := strings.Cut(t, ":")
	consts := strings.TrimSpace(name) == spec.KeywordConsts
	indent := width(lines[i])
	for {
		// comments and blank lines belong to the unit if a value follows
		j := end
		for j < len(lines) && isNote(lines[j]) {
			j++
		}
		if j == len(lines) {
			return end
		}
		next := strings.TrimSpace(lines[j])
		switch {
		case strings.HasPrefix(next, "-"):
			end = blockEnd(lines, j)
		case consts && width(lines[j]) > indent:
			end = blockEnd(lines, j) // a constant, with its ''' value
		default:
			return end
		}
	}
}

// blockEnd returns the line after line i and the value it opens on the
// lines below, if it opens one: a block, or a [ or { list or map.
func blockEnd(lines []string, i int) int {
	var v valueLines
	v.next(lines[i])
	j := i + 1
	for ; j < len(lines) && v.open(); j++ {
		v.next(lines[j])
	}
	return j
}

// valueLines follows the lines of a document as far as a value that goes
// on over several lines is concerned.
type valueLines struct {
	// block is set inside a ''' value
	block bool
	// brackets are those open in a [ or { value
	brackets []byte
}

// open reports whether the lines so far leave a value open.
func (v *valueLines) open() bool { return v.block || len(v.brackets) > 0 }

func (v *valueLines) next(l string) {
	t := strings.TrimSpace(l)
	switch {
	case v.block:
		v.block = t != `'''`
	case len(v.brackets) > 0:
		if t != "" && !strings.HasPrefix(t, "#") {
			v.brackets = spec.Brackets(v.brackets, t)
		}
	case strings.HasPrefix(t, "#"):
	case spec.OpensBrackets(t):
		v.brackets = spec.Brackets(nil, t)
	case strings.HasPrefix(t, "-"):
		v.block = strings.TrimSpace(t[1:]) == `'''`
	default:
		_, rest, ok := strings.Cut(t, ":")
		_, opens, isOp, _ := spec.OperationValue(t, 0)
		// op: ''', name=op: ''' under def:, or peek: exec: '''
		v.block = ok && strings.TrimSpace(rest) == `'''` || isOp && opens
	}
}

// commentedEnd returns where a unit commented out at line i ends: the
// comment lines that follow with their # in the same column, as far as they
// would be one unit without it, with the sub-chain below it.
func commentedEnd(lines []string, i int) int {
	col := width(lines[i])
	j := i
	for j < len(lines) && width(lines[j]) == col && strings.HasPrefix(strings.TrimSpace(lines[j]), "#") {
		j++
	}
	plain := uncomment(lines[i:j], col)
	if t := strings.TrimSpace(plain[0]); t == "" || strings.HasPrefix(t, "#") || strings.HasPrefix(t, "-") {
		return i + 1 // a note, not an operation
	}
	return i + subChainEnd(plain, 0, unitEnd(plain, 0))
}

// CommentSpan returns the lines that commenting out unit u comments out: an
// operation's unit with the sub-chain indented below it, which would
// otherwise belong to the operation above. A unit commented out is put back
// as a whole.
func CommentSpan(lines []string, u Unit) Unit {
	if isNote(lines[u.From]) {
		return u
	}
	return Unit{u.From, subChainEnd(lines, u.From, u.To)}
}

// subChainEnd returns where the lines from end on that are indented deeper
// than line i end, with notes between them.
func subChainEnd(lines []string, i, end int) int {
	w := width(lines[i])
	for j := end; j < len(lines); j++ {
		if isNote(lines[j]) {
			continue
		}
		if width(lines[j]) <= w {
			break
		}
		end = j + 1
	}
	return end
}

// ToggleComment comments out the lines of a unit, with a # in the column of
// its first line, or puts them back if its first line is a comment. A unit
// commented out this way can be put back as it was.
func ToggleComment(lines []string) []string {
	if len(lines) == 0 {
		return nil
	}
	col := width(lines[0])
	if strings.HasPrefix(strings.TrimSpace(lines[0]), "#") {
		return uncomment(lines, col)
	}
	out := make([]string, len(lines))
	for k, l := range lines {
		if strings.TrimSpace(l) == "" {
			out[k] = strings.Repeat(" ", col) + "#"
			continue
		}
		if width(l) < col {
			l = strings.Repeat(" ", col-width(l)) + strings.TrimLeft(l, " \t") // as if it were indented like the first
		}
		at := blanks(l) // a line indented with tabs gets the # before its text
		if strings.Trim(l[:min(col, len(l))], " ") == "" {
			at = col
		}
		out[k] = l[:at] + "# " + l[at:]
	}
	return out
}

// uncomment removes the # in column col, and one space after it, from
// lines.
func uncomment(lines []string, col int) []string {
	out := make([]string, len(lines))
	for k, l := range lines {
		if at := blanks(l); width(l) == col && strings.HasPrefix(l[at:], "#") {
			l = l[:at] + strings.TrimPrefix(l[at+1:], " ")
			if strings.TrimSpace(l) == "" {
				l = ""
			}
		}
		out[k] = l
	}
	return out
}

// blanks is the length in bytes of the leading blanks of line.
func blanks(line string) int { return len(line) - len(strings.TrimLeft(line, " \t")) }

func isNote(line string) bool {
	t := strings.TrimSpace(line)
	return t == "" || strings.HasPrefix(t, "#")
}

// UnitAt returns the unit that holds line i (from 0).
func (s *Session) UnitAt(i int) (Unit, bool) {
	for _, u := range s.Units() {
		if u.Contains(i) {
			return u, true
		}
	}
	return Unit{}, false
}

// Point is where Add inserts: the index (from 0) the next added line gets.
// It starts at the end of the document and moves past every added line.
func (s *Session) Point() int { return s.point }

// Current is the unit just above the point: the line that was added last,
// or that navigation stopped at.
func (s *Session) Current() (Unit, bool) {
	if s.point == 0 {
		return Unit{}, false
	}
	return s.UnitAt(s.point - 1)
}

// MoveTo puts the point before line i (from 0); within a block value, after
// it. It stays within the document.
func (s *Session) MoveTo(i int) {
	i = max(0, min(i, len(s.lines)))
	if u, ok := s.UnitAt(i); ok && u.From < i {
		i = u.To
	}
	s.point = i
}

// Move moves the point by n units: up for negative n, down for positive.
func (s *Session) Move(n int) {
	for ; n < 0 && s.point > 0; n++ {
		u, _ := s.UnitAt(s.point - 1)
		s.point = u.From
	}
	for ; n > 0 && s.point < len(s.lines); n-- {
		u, _ := s.UnitAt(s.point)
		s.point = u.To
	}
}

// Add checks text in the context of the document and inserts it at the
// point. Text is one line, or several, such as a whole block value. If the
// document would be invalid, nothing changes and the error says why. The
// returned Pending tells what the document still lacks, e.g. the end of a
// block value.
func (s *Session) Add(text string) (spec.Pending, error) {
	return s.apply(Unit{s.point, s.point}, inputLines(text))
}

// Replace checks text in place of unit u and puts it there.
func (s *Session) Replace(u Unit, text string) (spec.Pending, error) {
	return s.apply(u, inputLines(text))
}

// Remove removes unit u, if the document stays valid without it.
func (s *Session) Remove(u Unit) error {
	_, err := s.apply(u, nil)
	return err
}

// Clear empties the document; Undo brings it back.
func (s *Session) Clear() {
	if len(s.lines) > 0 {
		_, _ = s.apply(Unit{0, len(s.lines)}, nil)
	}
}

// Set replaces the whole document with lines, if it is valid and leaves no
// block value open. Undo brings the previous version back.
func (s *Session) Set(lines []string) error {
	next := make([]string, len(lines))
	for i, l := range lines {
		next[i] = strings.TrimRight(l, " \t\r")
	}
	text := ""
	if len(next) > 0 {
		text = strings.Join(next, "\n") + "\n"
	}
	_, pending, err := s.check(text)
	if err != nil {
		return err
	}
	if pending.Block > 0 {
		return pending.BlockErr()
	}
	s.push()
	s.lines, s.point = next, min(s.point, len(next))
	return nil
}

// push records the document for Undo; a new change drops what Redo had.
func (s *Session) push() {
	s.undo = append(s.undo, state{s.lines, s.point})
	s.redo = nil
}

// Undo restores the document as it was before the last change.
func (s *Session) Undo() bool {
	if len(s.undo) == 0 {
		return false
	}
	last := s.undo[len(s.undo)-1]
	s.undo = s.undo[:len(s.undo)-1]
	s.redo = append(s.redo, state{s.lines, s.point})
	s.lines, s.point = last.lines, last.point
	return true
}

// Redo restores the change the last Undo took back.
func (s *Session) Redo() bool {
	if len(s.redo) == 0 {
		return false
	}
	next := s.redo[len(s.redo)-1]
	s.redo = s.redo[:len(s.redo)-1]
	s.undo = append(s.undo, state{s.lines, s.point})
	s.lines, s.point = next.lines, next.point
	return true
}

// apply replaces the lines of u with lines, if the document stays valid;
// the point moves past them.
func (s *Session) apply(u Unit, lines []string) (spec.Pending, error) {
	if u.From < 0 || u.From > u.To || u.To > len(s.lines) {
		return spec.Pending{}, fmt.Errorf("lines %d to %d are not in the document", u.From+1, u.To)
	}
	next := make([]string, 0, len(s.lines)-(u.To-u.From)+len(lines))
	next = append(append(append(next, s.lines[:u.From]...), lines...), s.lines[u.To:]...)
	text := ""
	if len(next) > 0 {
		text = strings.Join(next, "\n") + "\n"
	}
	_, pending, err := s.check(text)
	if err != nil {
		return pending, err
	}
	if pending.Block > 0 && u.To < len(s.lines) {
		// the lines below would become the content of the value
		return pending, fmt.Errorf("%w: only the last line may leave it open", pending.BlockErr())
	}
	s.push()
	s.lines, s.point = next, u.From+len(lines)
	return pending, nil
}

// inputLines splits text as typed into document lines.
func inputLines(text string) []string {
	lines := strings.Split(strings.TrimRight(text, "\r\n"), "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRight(l, " \t\r")
	}
	return lines
}

// OpenBlock reports whether text leaves a value open that goes on over
// several lines: a block, opened after a colon or as a value line, or a
// list or map, opened by a [ or { that ends a line; and no later line closes
// it. A front end can keep reading input until it is closed.
func OpenBlock(text string) bool {
	var v valueLines
	for _, l := range strings.Split(text, "\n") {
		v.next(l)
	}
	return v.open()
}

// IndentStep is how much deeper a sub-chain or a value line goes.
const IndentStep = 4

// Indents lists the indentations a new line at the point can take, deepest
// first: one step below the operation above it (a sub-chain or its value
// lines), that operation's own, then each enclosing level out to 0.
func (s *Session) Indents() []int {
	levels, _ := s.indents()
	return levels
}

// indents is Indents, and the line of the operation right above the
// point, or "".
func (s *Session) indents() ([]int, string) {
	var stack []int // indentation of the operations enclosing the point
	above := ""
	consts := -1 // indentation of an open def: block, whose lines are values
	for _, u := range s.Units() {
		if u.From >= s.point {
			break
		}
		line := s.lines[u.From]
		t := strings.TrimSpace(line)
		w := width(line)
		if t == "" || strings.HasPrefix(t, "#") || strings.HasPrefix(t, "-") || (consts >= 0 && w > consts) {
			continue
		}
		consts = -1
		if name, _, _ := strings.Cut(t, ":"); strings.TrimSpace(name) == spec.KeywordConsts {
			consts = w
		}
		for len(stack) > 0 && stack[len(stack)-1] >= w {
			stack = stack[:len(stack)-1]
		}
		stack = append(stack, w)
		above = line
	}
	if len(stack) == 0 {
		return []int{0}, ""
	}
	levels := []int{stack[len(stack)-1] + IndentStep}
	for i := len(stack) - 1; i >= 0; i-- {
		levels = append(levels, stack[i])
	}
	if levels[len(levels)-1] != 0 {
		levels = append(levels, 0)
	}
	return levels, above
}

// Indent is the indentation a new line at the point starts with: that of
// the operation above it, or one step below it where the line can only go
// there: below an operation that takes the steps indented below it (such
// as sidechain or switch) or a clause (case, default), and above the
// sub-chain the operation already has.
func (s *Session) Indent() int {
	if doc, pending, err := spec.ParseDraft(s.textBefore()); err == nil && doc.EndsInOps && pending.Block == 0 {
		switch {
		case doc.DefIndent < 0:
			return IndentStep // the first operation under ops:
		case len(pending.Defs) > 0 && pending.Defs[len(pending.Defs)-1].Name == doc.EndsInDef:
			return doc.DefIndent + IndentStep // the body of the operation above
		}
	}
	levels, above := s.indents()
	if len(levels) > 1 && (s.takesBody(above) || s.subChainAt(width(above))) {
		return levels[0]
	}
	if len(levels) > 1 {
		return levels[1]
	}
	return 0
}

// takesBody reports whether the operation of line takes the steps indented
// below it as its body, or is a clause of one, such as case: a step after
// it goes there. peek with an operation line after its colon has that
// line as its body.
func (s *Session) takesBody(line string) bool {
	name, rest, _ := strings.Cut(strings.TrimSpace(line), ":")
	d, ok := s.reg.Lookup(strings.TrimSpace(name))
	if !ok {
		return false
	}
	return d.Under != "" || (d.Nested && !(d.Wraps && strings.TrimSpace(rest) != ""))
}

// subChainAt reports whether the first line at the point that is not
// blank is indented deeper than indent: the sub-chain of the operation
// above, which a line inserted at its level would take over.
func (s *Session) subChainAt(indent int) bool {
	for _, l := range s.lines[s.point:] {
		if strings.TrimSpace(l) != "" {
			return width(l) > indent
		}
	}
	return false
}

// Deeper is the next indentation inward from current, as far as one step
// below the operation above the point.
func (s *Session) Deeper(current int) int {
	levels := s.Indents()
	for i := len(levels) - 1; i >= 0; i-- {
		if levels[i] > current {
			return levels[i]
		}
	}
	return max(current, levels[0])
}

// Shallower is the next indentation outward from current, down to 0.
func (s *Session) Shallower(current int) int {
	for _, l := range s.Indents() {
		if l < current {
			return l
		}
	}
	return 0
}
