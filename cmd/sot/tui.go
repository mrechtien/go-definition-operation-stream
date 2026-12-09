package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/signal"
	"path/filepath"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/mrechtien/fluent-shell-commands/eval"
	"github.com/mrechtien/fluent-shell-commands/lang"
	"github.com/mrechtien/fluent-shell-commands/op"
	"github.com/mrechtien/fluent-shell-commands/ops"
	"github.com/mrechtien/fluent-shell-commands/spec"
	"github.com/mrechtien/fluent-shell-commands/stream"
)

// mode is what the keys act on.
type mode int

const (
	// focusMode acts on the focused line: move the focus, edit, add,
	// delete, move or copy it.
	focusMode mode = iota
	// editMode types into the line being edited.
	editMode
	// moveMode moves a line (or its copy) to another place.
	moveMode
	// promptMode reads a command or a file name below the document.
	promptMode
)

// tui is the full-screen editor of `sot edit`: the document on top, the
// preview of its output below.
type tui struct {
	s     *lang.Session
	path  string
	saved string // the text as last loaded or saved
	w, h  int
	mode  mode
	focus int // the first line of the focused unit
	// view is the section shown: the chain (F2) or the defs (F3)
	view lang.Section
	// onDefs: the focus is on the defs: row the defs view shows when the
	// document has none
	onDefs bool

	// edit mode: the editor replaces the lines from..to of base, the
	// document as it was when the edit began; fresh lines are new ones.
	ed       editor
	base     []string
	from, to int
	fresh    bool
	kept     bool // lines were accepted while adding more (shift+enter)
	menu     *menu
	hint     string

	// move mode: the document as moved so far, and the moved unit in it
	work   []string
	moving lang.Unit

	// prompt mode: a command (after :) or the file to save to
	prompt    editor
	promptFor string

	// the preview of the document's output
	gen      int
	cancel   context.CancelFunc
	pv       lang.Preview
	pvErr    error
	running  bool
	declined bool // the user did not allow the blocked step

	msg      string
	isErr    bool
	quitting bool // q was pressed with unsaved changes
	help     bool
	top      int // the first row of the document area shown
}

// menu lists completion candidates below the line being edited.
type menu struct {
	prefix string // the text before the cursor a candidate replaces
	items  []lang.Candidate
	sel    int
}

type previewMsg struct {
	gen int
	pv  lang.Preview
	err error
}

type ranMsg struct{ err error }

func runTUI(path string) error {
	t := &tui{w: 80, h: 24}
	t.s = newSession(path)
	if path != "" {
		if err := t.load(path); err != nil {
			return err
		}
	}
	_, err := tea.NewProgram(t).Run()
	if t.cancel != nil {
		t.cancel()
	}
	return err
}

// newSession starts a session whose commands and relative paths resolve
// against the directory of path, like sot run does.
func newSession(path string) *lang.Session {
	dir := ""
	if path != "" {
		dir = filepath.Dir(path)
	}
	return lang.NewSession(ops.Registry(), op.Env{Dir: dir})
}

func (t *tui) load(path string) error {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		t.path, t.saved = path, ""
		t.info("new file " + path)
		return nil
	}
	if err != nil {
		return err
	}
	s := newSession(path)
	s.Effects = t.s.Effects
	if err := s.Load(string(data)); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	t.s, t.path, t.saved, t.focus, t.view = s, path, s.Text(), 0, lang.ChainSection
	return nil
}

func (t *tui) Init() tea.Cmd {
	t.problems()
	return t.preview()
}

// preview runs the preview of the document in the background; a newer one
// replaces it.
func (t *tui) preview() tea.Cmd {
	if t.cancel != nil {
		t.cancel()
	}
	t.gen++
	gen := t.gen
	ctx, cancel := context.WithCancel(context.Background())
	t.cancel = cancel
	t.s.SampleSize = max(lang.DefaultSampleSize, t.previewRows()-2)
	run := t.s.Previewer()
	t.running, t.declined = true, false
	return func() tea.Msg {
		pv, err := run(ctx)
		return previewMsg{gen, pv, err}
	}
}

func (t *tui) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		t.w, t.h = msg.Width, msg.Height
		return t, nil
	case previewMsg:
		if msg.gen == t.gen {
			t.pv, t.pvErr, t.running = msg.pv, msg.err, false
		}
		return t, nil
	case ranMsg:
		if msg.err != nil {
			t.fail(msg.err)
		}
		return t, nil
	case tea.PasteMsg:
		switch t.mode {
		case editMode:
			t.ed.insert(msg.Content)
			t.edited()
		case promptMode:
			t.prompt.insert(strings.ReplaceAll(msg.Content, "\n", " "))
		}
		return t, nil
	case tea.KeyPressMsg:
		before := t.s.Text()
		cmd := t.key(msg)
		if t.s.Text() != before {
			t.problems()
		}
		return t, cmd
	}
	return t, nil
}

// problems shows what the document uses but does not declare, after every
// change: the change is kept, the error stays until it is fixed.
func (t *tui) problems() {
	if err := t.s.Problems(); err != nil {
		t.fail(err)
	}
}

func (t *tui) key(msg tea.KeyPressMsg) tea.Cmd {
	k := msg.String()
	if k != "q" && k != "ctrl+c" {
		t.quitting = false
	}
	switch k {
	case "f1":
		t.help = !t.help
		return nil
	case "f2":
		t.help = false
		t.show(lang.ChainSection)
		return nil
	case "f3":
		t.help = false
		t.show(lang.DefsSection)
		return nil
	}
	if t.help {
		t.help = false
		return nil
	}
	switch t.mode {
	case editMode:
		return t.editKey(msg)
	case moveMode:
		return t.moveKey(msg)
	case promptMode:
		return t.promptKey(msg)
	}
	return t.focusKey(msg)
}

// --- focus mode

func (t *tui) focusKey(msg tea.KeyPressMsg) tea.Cmd {
	t.msg = ""
	switch msg.String() {
	case "up", "k":
		t.step(-1)
	case "down", "j":
		t.step(1)
	case "home", "g":
		t.step(-len(t.s.Lines()) - 1)
	case "end", "G":
		t.step(len(t.s.Lines()) + 1)
	case "pgup":
		t.step(-max(1, t.docRows()-1))
	case "pgdown":
		t.step(max(1, t.docRows()-1))
	case "e", "enter":
		t.edit()
	case "shift+enter", "alt+enter":
		t.extend()
	case "a":
		t.add(true)
	case "A":
		t.add(false)
	case "d", "delete":
		return t.remove()
	case "#":
		return t.toggleComment()
	case "m":
		t.startMove(false)
	case "c":
		t.startMove(true)
	case "z":
		return t.undo(t.s.Undo, "nothing to undo")
	case "Z":
		return t.undo(t.s.Redo, "nothing to redo")
	case "tab":
		return t.reindent(true)
	case "shift+tab":
		return t.reindent(false)
	case "y":
		if b := t.pv.Blocked; b != nil && !t.declined && t.s.Effects == lang.Ask {
			t.s.Approve(b)
			return t.preview()
		}
	case "n":
		if t.pv.Blocked != nil {
			t.declined = true
		}
	case "ctrl+s":
		return t.save("")
	case "ctrl+r":
		return t.run()
	case ":":
		t.startPrompt("command", "")
	case "?":
		t.help = true
	case "q", "ctrl+c":
		if t.dirty() && !t.quitting {
			t.quitting = true
			t.info("unsaved changes: q again quits, ctrl+s saves")
			return nil
		}
		return tea.Quit
	}
	return nil
}

func (t *tui) dirty() bool { return t.s.Text() != t.saved }

// show switches to the view of section s. Only focus mode switches: an
// edit or a move ends first.
func (t *tui) show(s lang.Section) {
	if t.mode != focusMode {
		t.info("F2 and F3 switch the view once the " + map[mode]string{editMode: "edit", moveMode: "move", promptMode: "command"}[t.mode] + " is done (⏎ or esc)")
		return
	}
	if t.view != s {
		t.view, t.focus, t.onDefs = s, 0, false
	}
	t.msg = ""
}

// inView marks the lines of the view's section.
func (t *tui) inView(lines []string) []bool {
	shown := make([]bool, len(lines))
	for i, s := range lang.SectionsOf(lines) {
		shown[i] = s == t.view
	}
	return shown
}

// units returns the units of the view.
func (t *tui) units() []lang.Unit {
	shown := t.inView(t.s.Lines())
	var units []lang.Unit
	for _, u := range t.s.Units() {
		if shown[u.From] {
			units = append(units, u)
		}
	}
	return units
}

// defsRow returns the line where the defs view shows a defs: row when the
// document has none: above the first operator, below the comments that open
// the file. Its first constant writes it.
func (t *tui) defsRow() (int, bool) {
	if t.view != lang.DefsSection {
		return 0, false
	}
	lines := t.s.Lines()
	for _, l := range lines {
		if name, _, ok := strings.Cut(l, ":"); ok && strings.TrimRight(name, " ") == spec.KeywordConsts {
			return 0, false
		}
	}
	return firstOperator(lines), true
}

// isDefsRow reports whether u is the defs: row of defsRow, the only unit
// without lines.
func isDefsRow(u lang.Unit) bool { return u.From == u.To }

// slots returns what the focus steps through: the units of the view, and
// the defs: row if it is shown, with its index (or -1).
func (t *tui) slots() ([]lang.Unit, int) {
	units := t.units()
	at, ok := t.defsRow()
	if !ok {
		return units, -1
	}
	i := 0
	for i < len(units) && units[i].From < at {
		i++
	}
	return append(append(append([]lang.Unit{}, units[:i]...), lang.Unit{From: at, To: at}), units[i:]...), i
}

// focused returns the focused unit: the one of the view that holds the
// focus line, or else the next one, or the last one.
func (t *tui) focused() (lang.Unit, bool) {
	slots, d := t.slots()
	if len(slots) == 0 {
		return lang.Unit{}, false
	}
	return slots[t.focusIndex(slots, d)], true
}

func (t *tui) focusIndex(slots []lang.Unit, defsRow int) int {
	if t.onDefs && defsRow >= 0 {
		return defsRow
	}
	last := defsRow
	for i, u := range slots {
		if i == defsRow {
			continue
		}
		if u.Contains(t.focus) || u.From > t.focus {
			return i
		}
		last = i
	}
	return last
}

// step moves the focus by n units of the view.
func (t *tui) step(n int) {
	slots, d := t.slots()
	if len(slots) == 0 {
		return
	}
	i := max(0, min(len(slots)-1, t.focusIndex(slots, d)+n))
	t.focus, t.onDefs = slots[i].From, i == d
}

// reveal focuses the unit that holds line i, switching the view to its
// section if needed: an ops: typed in the chain goes to the defs.
func (t *tui) reveal(i int) {
	lines := t.s.Lines()
	if len(lines) > 0 {
		i = max(0, min(i, len(lines)-1))
		if s := lang.SectionsOf(lines)[i]; s != t.view {
			t.view = s
			t.info(fmt.Sprintf("line %d is in the %s: showing the %s now (%s shows the %s)", i+1, s, s, viewKey[1-s], 1-s))
		}
	}
	t.refocus(i)
}

// viewKey is the key that shows a section.
var viewKey = map[lang.Section]string{lang.ChainSection: "F2", lang.DefsSection: "F3"}

// refocus puts the focus on the unit that holds line i.
func (t *tui) refocus(i int) {
	t.onDefs = false
	t.focus = max(0, min(i, len(t.s.Lines())-1))
	if u, ok := t.focused(); ok {
		t.focus = u.From
	}
}

// edit starts editing the focused unit; in an empty document, a new line.
func (t *tui) edit() {
	u, ok := t.focused()
	if !ok {
		t.add(true)
		return
	}
	if isDefsRow(u) {
		t.addConsts(u.From)
		return
	}
	t.beginEdit(u.From, u.To, t.s.Lines()[u.From:u.To], false)
}

// extend edits the focused unit with a new line at its end: a value line
// of the operator, or a line of its block value.
func (t *tui) extend() {
	u, ok := t.focused()
	if !ok {
		t.add(true)
		return
	}
	if isDefsRow(u) {
		t.addConsts(u.From)
		return
	}
	t.beginEdit(u.From, u.To, t.s.Lines()[u.From:u.To], false)
	switch err := t.ed.addLine(); {
	case errors.Is(err, errNoOperator):
		t.add(true) // a comment: a new line after it instead
		return
	case err != nil:
		t.mode = focusMode
		t.fail(err)
		return
	}
	t.edited()
}

// add starts editing a new line after (or before) the focused unit. After
// it, the line starts at the level of the operator above; before it, at the
// unit's level.
func (t *tui) add(after bool) {
	lines := t.s.Lines()
	u, ok := t.focused()
	if !ok {
		at := len(lines) // the chain goes at the end
		if t.view == lang.DefsSection {
			// the defs go before the chain, below the comments that open it
			at = firstOperator(lines)
		}
		t.beginEdit(at, at, nil, true)
		return
	}
	if isDefsRow(u) {
		if after {
			t.addConsts(u.From)
		} else {
			t.beginEdit(u.From, u.From, nil, true)
		}
		return
	}
	at, indent := u.From, indentOf(lines[u.From])
	if after {
		at = u.To
		t.s.MoveTo(at)
		indent = t.s.Indent()
	}
	t.beginEdit(at, at, []string{strings.Repeat(" ", indent)}, true)
}

// firstOperator returns the first line that is not a comment or blank, or
// the end.
func firstOperator(lines []string) int {
	for i, l := range lines {
		if t := strings.TrimSpace(l); t != "" && !strings.HasPrefix(t, "#") {
			return i
		}
	}
	return len(lines)
}

// addConsts starts the defs: block with its first constant at line at. The
// defs: line is fixed: only constants are typed.
func (t *tui) addConsts(at int) {
	t.beginEdit(at, at, []string{spec.KeywordConsts + ":"}, true)
}

// onlyWithConsts refuses an action on the defs: row that is not written
// yet.
func (t *tui) onlyWithConsts() bool {
	if u, ok := t.focused(); ok && isDefsRow(u) {
		t.info("defs: is written with its first constant: e, ⏎ or a adds one")
		return true
	}
	return false
}

func (t *tui) beginEdit(from, to int, lines []string, fresh bool) {
	t.mode, t.base, t.from, t.to, t.fresh, t.kept = editMode, t.s.Lines(), from, to, fresh, false
	t.ed, t.menu, t.msg = newEditor(lines), nil, ""
	t.ed.valueLines = func(name string) error {
		t.s.MoveTo(t.from)
		return t.s.ValueLines(name)
	}
	t.edited()
}

// remove deletes the focused unit.
func (t *tui) remove() tea.Cmd {
	if t.onlyWithConsts() {
		return nil
	}
	u, ok := t.focused()
	if !ok {
		return nil
	}
	lines := t.s.Lines()
	next := append(append([]string{}, lines[:u.From]...), lines[u.To:]...)
	if err := t.s.Set(next); err != nil {
		t.fail(err)
		return nil
	}
	t.refocus(u.From)
	t.info(fmt.Sprintf("deleted %s (z undoes)", lineLabel(u)))
	return t.preview()
}

// toggleComment comments the focused unit out, all its lines and the
// sub-chain below it, or puts them back.
func (t *tui) toggleComment() tea.Cmd {
	if t.onlyWithConsts() {
		return nil
	}
	u, ok := t.focused()
	if !ok {
		return nil
	}
	lines := t.s.Lines()
	u = lang.CommentSpan(lines, u)
	out := lang.ToggleComment(lines[u.From:u.To])
	next := append(append(append([]string{}, lines[:u.From]...), out...), lines[u.To:]...)
	if err := t.s.Set(next); err != nil {
		t.fail(err)
		return nil
	}
	t.refocus(u.From)
	if strings.HasPrefix(strings.TrimSpace(out[0]), "#") {
		t.info(fmt.Sprintf("commented out %s (# puts it back)", lineLabel(u)))
	} else {
		t.info(fmt.Sprintf("put back %s", lineLabel(u)))
	}
	return t.preview()
}

func lineLabel(u lang.Unit) string {
	if u.To-u.From == 1 {
		return fmt.Sprintf("line %d", u.From+1)
	}
	return fmt.Sprintf("lines %d-%d", u.From+1, u.To)
}

// undo runs Undo or Redo and focuses the first line that changed.
func (t *tui) undo(do func() bool, nothing string) tea.Cmd {
	before := t.s.Lines()
	if !do() {
		t.info(nothing)
		return nil
	}
	after := t.s.Lines()
	i := 0
	for i < len(before) && i < len(after) && before[i] == after[i] {
		i++
	}
	t.reveal(i)
	return t.preview()
}

// reindent moves the focused unit one level in or out.
func (t *tui) reindent(deeper bool) tea.Cmd {
	if t.onlyWithConsts() {
		return nil
	}
	u, ok := t.focused()
	if !ok {
		return nil
	}
	lines := t.s.Lines()
	current := indentOf(lines[u.From])
	t.s.MoveTo(u.From)
	next := t.s.Shallower(current)
	if deeper {
		next = t.s.Deeper(current)
	}
	if next == current {
		return nil
	}
	shift(lines[u.From:u.To], next-current)
	if err := t.s.Set(lines); err != nil {
		t.fail(err)
		return nil
	}
	return t.preview()
}

// shift indents lines by delta columns, not below 0.
func shift(lines []string, delta int) {
	for i, l := range lines {
		n := max(0, indentOf(l)+delta)
		lines[i] = strings.Repeat(" ", n) + strings.TrimLeft(l, " ")
	}
}

// --- edit mode

func (t *tui) editKey(msg tea.KeyPressMsg) tea.Cmd {
	k := msg.String()
	if m := t.menu; m != nil {
		switch k {
		case "tab", "down":
			m.sel = (m.sel + 1) % len(m.items)
			return nil
		case "shift+tab", "up":
			m.sel = (m.sel - 1 + len(m.items)) % len(m.items)
			return nil
		case "enter":
			t.accept(m.items[m.sel])
			return nil
		case "esc":
			t.menu = nil
			return nil
		}
	}
	switch k {
	case "esc", "ctrl+c":
		t.mode, t.menu = focusMode, nil
		if t.kept {
			t.reveal(t.from)
			t.info("the last line was dropped; the lines before it are kept (z undoes them)")
		} else {
			t.info("edit cancelled")
		}
		return nil
	case "enter":
		return t.enter()
	case "shift+enter", "alt+enter":
		return t.addLine()
	case "tab":
		t.tab()
	case "shift+tab":
		t.outdent()
	case "left":
		t.ed.left()
	case "right":
		t.ed.right()
	case "up":
		t.ed.up()
	case "down":
		t.ed.down()
	case "home", "ctrl+a":
		t.ed.home()
	case "end", "ctrl+e":
		t.ed.end()
	case "alt+left", "ctrl+left", "alt+b":
		t.ed.wordLeft()
	case "alt+right", "ctrl+right", "alt+f":
		t.ed.wordRight()
	case "backspace", "ctrl+h":
		t.ed.backspace()
	case "delete", "ctrl+d":
		t.ed.del()
	case "ctrl+w", "alt+backspace":
		t.ed.deleteWordBack()
	case "ctrl+u":
		t.ed.killToStart()
	case "ctrl+k":
		t.ed.killToEnd()
	default:
		switch text := msg.Text; {
		case text == ".":
			t.dot()
			return nil
		case text == "$":
			t.dollar()
			return nil
		case text != "":
			t.ed.insert(text)
		default:
			return nil
		}
	}
	t.edited()
	return nil
}

// edited updates the menu and the hint after a change of the text or the
// cursor.
func (t *tui) edited() {
	c := t.complete()
	t.hint = c.Hint
	if t.menu == nil {
		return
	}
	if len(c.Candidates) == 0 || (len(c.Candidates) == 1 && c.Candidates[0].Value == c.Prefix) {
		t.menu = nil // nothing left to choose
		return
	}
	t.menu = &menu{prefix: c.Prefix, items: c.Candidates}
}

// complete returns the completion at the cursor, in the context of the
// lines above the edited ones.
func (t *tui) complete() lang.Completion {
	t.s.MoveTo(t.from)
	line := t.ed.completing()
	return t.s.Complete(line, len(line))
}

// dot handles ".": where an operator starts, it lists the operators (it is
// never part of one); after def it is typed and lists the defs to call,
// after ctx or defs the names in them.
func (t *tui) dot() {
	before := t.ed.typed()
	if t.ed.cur().kind == opRow && palette(before) && strings.TrimSpace(before) != spec.KeywordOperator {
		if c := t.complete(); len(c.Candidates) > 0 {
			t.menu = &menu{prefix: c.Prefix, items: c.Candidates}
			return
		}
	}
	t.ed.insert(".")
	t.edited()
	if ctxRef.MatchString(before) || (t.ed.cur().kind == opRow && strings.TrimSpace(before) == spec.KeywordOperator) {
		if c := t.complete(); len(c.Candidates) > 0 {
			t.menu = &menu{prefix: c.Prefix, items: c.Candidates}
		}
	}
}

// dollar types "$" and lists what it can stand for: in an expression the
// constants from the defs (taking one writes ctx.<name>), in a shell line
// the item and the ctx names.
func (t *tui) dollar() {
	t.ed.insert("$")
	t.edited()
	if c := t.complete(); len(c.Candidates) > 0 {
		t.menu = &menu{prefix: c.Prefix, items: c.Candidates}
	}
}

// tab completes: an operator (also on a new, empty line), a ctx name, a
// shell word. Where there is nothing to complete, it indents, as long as no
// text is before the cursor: in a line of a block value, the line within the
// value (in its leading blanks, it always indents); anywhere else, the unit
// one level in.
func (t *tui) tab() {
	r := t.ed.cur()
	blank := strings.TrimSpace(t.ed.typed()) == ""
	if r.kind != contentRow || !blank {
		if c := t.complete(); len(c.Candidates) > 0 {
			t.tabComplete(c)
			return
		}
		if !blank && r.kind != contentRow {
			return // after text, nothing to complete
		}
	}
	if r.kind == contentRow {
		r.text = append([]rune(strings.Repeat(" ", lang.IndentStep)), r.text...)
		t.ed.col += lang.IndentStep
		return
	}
	t.s.MoveTo(t.from)
	current := t.ed.rows[0].indent
	t.ed.shift(t.s.Deeper(current) - current)
}

// outdent undoes tab: a line of a block value moves out within the value,
// anything else moves the unit one level out.
func (t *tui) outdent() {
	if r := t.ed.cur(); r.kind == contentRow {
		lead := len(r.text) - len(strings.TrimLeft(string(r.text), " "))
		n := min(lead, lang.IndentStep)
		r.text = r.text[n:]
		t.ed.col = max(0, t.ed.col-n)
		return
	}
	t.s.MoveTo(t.from)
	current := t.ed.rows[0].indent
	t.ed.shift(t.s.Shallower(current) - current)
}

// tabComplete inserts the only candidate, or what all share and lists
// them.
func (t *tui) tabComplete(c lang.Completion) {
	switch len(c.Candidates) {
	case 0:
		return
	case 1:
		t.accept(c.Candidates[0])
		return
	}
	common := c.Candidates[0].Value
	for _, cand := range c.Candidates[1:] {
		for !strings.HasPrefix(cand.Value, common) {
			common = common[:len(common)-1]
		}
	}
	if len(common) > len(c.Prefix) {
		t.ed.deleteBack(len([]rune(c.Prefix)))
		t.ed.insert(common)
		c.Prefix = common
	}
	t.menu = &menu{prefix: c.Prefix, items: c.Candidates}
}

// accept replaces what the menu completes with cand.
func (t *tui) accept(cand lang.Candidate) {
	prefix := ""
	if t.menu != nil {
		prefix = t.menu.prefix
	} else {
		prefix = t.complete().Prefix
	}
	if strings.HasSuffix(t.ed.typed(), prefix) {
		t.ed.deleteBack(len([]rune(prefix)))
	}
	t.ed.insert(cand.Value)
	t.menu = nil
	t.edited()
}

// enter accepts the edit. Only right after a line opening a block whose text is not
// there yet, it opens the text with its closing line instead.
func (t *tui) enter() tea.Cmd {
	if t.ed.opens(t.ed.row) && t.ed.col == len(t.ed.cur().text) {
		t.ed.expand(t.ed.row)
		t.edited()
		return nil
	}
	return t.commit()
}

// addLine adds a line to the unit: a value line, or a line of a block
// value. What is there is accepted first, so that Esc drops only the new
// line. Before a value line it must be valid; a block value's text may be
// unfinished.
func (t *tui) addLine() tea.Cmd {
	text := t.ed.cur().kind == contentRow || lang.OpenBlock(t.ed.cur().String())
	cmd, err := t.keep()
	if err != nil && !text {
		t.fail(err)
		return nil
	}
	if err := t.ed.addLine(); err != nil {
		t.fail(err)
		return cmd
	}
	t.edited()
	return cmd
}

// keep puts the edited lines into the document, if it stays valid, and
// goes on editing them there.
func (t *tui) keep() (tea.Cmd, error) {
	rows := t.ed.lines()
	unchanged := !t.fresh && strings.Join(rows, "\n") == strings.Join(t.base[t.from:t.to], "\n")
	if unchanged || (t.fresh && strings.TrimSpace(strings.Join(rows, "")) == "") {
		return nil, nil
	}
	next := append(append(append([]string{}, t.base[:t.from]...), rows...), t.base[t.to:]...)
	if err := t.s.Set(next); err != nil {
		return nil, err
	}
	t.base, t.to, t.fresh, t.kept, t.msg = t.s.Lines(), t.from+len(rows), false, true, ""
	return t.preview(), nil
}

// commit puts the edited lines into the document, if it stays valid, and
// ends the edit.
func (t *tui) commit() tea.Cmd {
	cmd, err := t.keep()
	if err != nil {
		t.fail(err)
		return nil
	}
	t.mode, t.menu = focusMode, nil
	if cmd != nil || t.kept {
		t.msg = ""
		t.reveal(t.from)
	}
	return cmd
}

// --- move mode

func (t *tui) startMove(copying bool) {
	if t.onlyWithConsts() {
		return
	}
	u, ok := t.focused()
	if !ok {
		return
	}
	t.work, t.moving = t.s.Lines(), u
	if copying {
		dup := append([]string{}, t.work[u.From:u.To]...)
		t.work = append(t.work[:u.To], append(dup, t.work[u.To:]...)...)
		t.moving = lang.Unit{From: u.To, To: u.To + len(dup)}
	}
	t.mode, t.msg = moveMode, ""
}

func (t *tui) moveKey(msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "up", "k":
		t.moveBy(-1)
	case "down", "j":
		t.moveBy(1)
	case "tab":
		t.shiftMoving(lang.IndentStep)
	case "shift+tab":
		t.shiftMoving(-lang.IndentStep)
	case "enter":
		if err := t.s.Set(t.work); err != nil {
			t.fail(err)
			return nil
		}
		t.mode, t.msg = focusMode, ""
		t.reveal(t.moving.From)
		return t.preview()
	case "esc", "ctrl+c":
		t.mode = focusMode
		t.info("move cancelled")
	}
	return nil
}

// moveBy moves the moved unit past n neighbouring units.
func (t *tui) moveBy(n int) {
	block := append([]string{}, t.work[t.moving.From:t.moving.To]...)
	rest := append(append([]string{}, t.work[:t.moving.From]...), t.work[t.moving.To:]...)
	// only the units of the view count: the block goes past hidden ones
	shown := t.inView(rest)
	var units []lang.Unit
	for _, u := range lang.UnitsOf(rest) {
		if shown[u.From] {
			units = append(units, u)
		}
	}
	// the index in units before which the block sits now
	at := len(units)
	for i, u := range units {
		if u.From >= t.moving.From {
			at = i
			break
		}
	}
	at = max(0, min(len(units), at+n))
	line := len(rest)
	switch {
	case at < len(units):
		line = units[at].From
	case len(units) > 0:
		line = units[len(units)-1].To
	}
	t.work = append(rest[:line], append(block, rest[line:]...)...)
	t.moving = lang.Unit{From: line, To: line + len(block)}
}

func (t *tui) shiftMoving(delta int) {
	lines := t.work[t.moving.From:t.moving.To]
	if indentOf(lines[0])+delta < 0 {
		return
	}
	shift(lines, delta)
}

// --- prompt mode

func (t *tui) startPrompt(kind, text string) {
	t.mode, t.promptFor, t.prompt, t.msg = promptMode, kind, lineEditor(text), ""
}

func (t *tui) promptKey(msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "esc", "ctrl+c":
		t.mode = focusMode
		return nil
	case "enter":
		t.mode = focusMode
		text := strings.TrimSpace(t.prompt.text())
		if t.promptFor == "save" {
			if text == "" {
				return nil
			}
			return t.save(text)
		}
		return t.command(text)
	case "left":
		t.prompt.left()
	case "right":
		t.prompt.right()
	case "home", "ctrl+a":
		t.prompt.col = 0
	case "end", "ctrl+e":
		t.prompt.end()
	case "backspace", "ctrl+h":
		if t.prompt.col == 0 && t.prompt.text() == "" {
			t.mode = focusMode
		}
		t.prompt.deleteBack(1)
	case "ctrl+w", "alt+backspace":
		t.prompt.deleteWordBack()
	default:
		if msg.Text != "" {
			t.prompt.insert(msg.Text)
		}
	}
	return nil
}

// command runs what was typed after ":".
func (t *tui) command(text string) tea.Cmd {
	name, arg, _ := strings.Cut(text, " ")
	arg = strings.TrimSpace(arg)
	switch name {
	case "":
	case "w", "save":
		return t.save(arg)
	case "load", "e", "edit":
		if arg == "" {
			t.fail(errors.New(":load expects a file"))
			return nil
		}
		if err := t.load(arg); err != nil {
			t.fail(err)
			return nil
		}
		return t.preview()
	case "effects":
		switch arg {
		case "ask":
			t.s.Effects = lang.Ask
		case "on":
			t.s.Effects = lang.Allow
		case "off":
			t.s.Effects = lang.Deny
		case "":
		default:
			t.fail(fmt.Errorf(":effects expects ask, on or off, got %q", arg))
			return nil
		}
		t.info("effects in previews: " + t.s.Effects.String())
		return t.preview()
	case "run":
		return t.run()
	case "clear":
		t.s.Clear()
		t.focus = 0
		t.info("the document is empty (z undoes)")
		return t.preview()
	case "q", "quit":
		return t.focusKey(tea.KeyPressMsg{Code: 'q', Text: "q"})
	case "q!", "quit!":
		return tea.Quit
	case "h", "help":
		t.help = true
	default:
		t.fail(fmt.Errorf("unknown command :%s (? lists the keys and commands)", name))
	}
	return nil
}

func (t *tui) save(path string) tea.Cmd {
	if path == "" {
		path = t.path
	}
	if path == "" {
		t.startPrompt("save", "")
		return nil
	}
	text := t.s.Text()
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.fail(err)
		return nil
	}
	t.path, t.saved = path, text
	t.info("saved " + path)
	return nil
}

// run runs the document for real in the terminal, then comes back.
func (t *tui) run() tea.Cmd {
	return tea.Exec(&runner{s: t.s}, func(err error) tea.Msg { return ranMsg{err} })
}

// runner runs the document with the terminal handed over, like sot run,
// and waits for Enter before the editor comes back.
type runner struct {
	s           *lang.Session
	in          io.Reader
	out, errOut io.Writer
}

func (r *runner) SetStdin(in io.Reader)   { r.in = in }
func (r *runner) SetStdout(out io.Writer) { r.out = out }
func (r *runner) SetStderr(out io.Writer) { r.errOut = out }

func (r *runner) Run() error {
	out, err := r.s.RunTo(r.out, r.errOut)
	if err == nil {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		err = out(ctx, func(it stream.Item) bool {
			if it.Value != nil {
				fmt.Fprintln(r.out, eval.Text(it.Value))
			}
			return true
		})
		stop()
	}
	if err != nil {
		fmt.Fprintf(r.errOut, "error: %v\n", err)
	}
	fmt.Fprint(r.out, "\n[done: press Enter to go back to the editor] ")
	_, _ = bufio.NewReader(r.in).ReadString('\n')
	return nil
}

func (t *tui) info(s string)  { t.msg, t.isErr = s, false }
func (t *tui) fail(err error) { t.msg, t.isErr = err.Error(), true }
