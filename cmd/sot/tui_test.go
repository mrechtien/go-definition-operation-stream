package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/mrechtien/fluent-shell-commands/eval"
)

// newTestTUI opens an editor on a file with the given lines.
func newTestTUI(t *testing.T, lines ...string) *tui {
	t.Helper()
	path := filepath.Join(t.TempDir(), "t.sot")
	if len(lines) > 0 {
		if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	m := &tui{w: 100, h: 30}
	m.s = newSession(path)
	if err := m.load(path); err != nil {
		t.Fatal(err)
	}
	m.do(m.Init())
	return m
}

// do runs a command the way the program would, as far as tests need:
// previews complete at once.
func (m *tui) do(cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	if msg, ok := cmd().(previewMsg); ok {
		m.Update(msg)
	}
}

// press sends keys: names such as "enter", "alt+enter", "esc", "up",
// "tab", "shift+tab", "backspace", or text to type.
func (m *tui) press(keys ...string) {
	special := map[string]tea.KeyPressMsg{
		"enter":     {Code: tea.KeyEnter},
		"alt+enter": {Code: tea.KeyEnter, Mod: tea.ModAlt},
		"esc":       {Code: tea.KeyEscape},
		"up":        {Code: tea.KeyUp},
		"down":      {Code: tea.KeyDown},
		"tab":       {Code: tea.KeyTab},
		"shift+tab": {Code: tea.KeyTab, Mod: tea.ModShift},
		"backspace": {Code: tea.KeyBackspace},
	}
	for _, k := range keys {
		if msg, ok := special[k]; ok {
			_, cmd := m.Update(msg)
			m.do(cmd)
			continue
		}
		for _, r := range k {
			_, cmd := m.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
			m.do(cmd)
		}
	}
}

func (m *tui) previewValues() []string {
	var out []string
	for _, it := range m.pv.Items {
		out = append(out, eval.Text(it.Value))
	}
	return out
}

func wantLines(t *testing.T, m *tui, want ...string) {
	t.Helper()
	if got := m.s.Lines(); !reflect.DeepEqual(got, want) {
		t.Errorf("document:\n%s\nwant:\n%s\n(message: %s)", strings.Join(got, "\n"), strings.Join(want, "\n"), m.msg)
	}
}

func TestTUIAddEditAccept(t *testing.T) {
	m := newTestTUI(t)
	m.press("a", "range: 1..3", "enter")
	wantLines(t, m, "range: 1..3")
	if m.mode != focusMode || !reflect.DeepEqual(m.previewValues(), []string{"1", "2", "3"}) {
		t.Fatalf("mode %v, preview %v", m.mode, m.previewValues())
	}
	m.press("a", "map: it * 2", "enter", "A", "# doubled below", "enter")
	wantLines(t, m, "range: 1..3", "# doubled below", "map: it * 2")
	m.press("down", "e", "backspace", "3", "enter")
	wantLines(t, m, "range: 1..3", "# doubled below", "map: it * 3")
	if !reflect.DeepEqual(m.previewValues(), []string{"3", "6", "9"}) {
		t.Errorf("preview %v", m.previewValues())
	}
}

func TestTUIEscRestores(t *testing.T) {
	m := newTestTUI(t, "range: 1..3")
	m.press("e", "backspace", "backspace", "esc")
	wantLines(t, m, "range: 1..3")
	m.press("a", "map: it", "esc", "m", "up", "esc")
	wantLines(t, m, "range: 1..3")
	if m.mode != focusMode {
		t.Errorf("mode %v", m.mode)
	}
}

func TestTUIRefusedEditStays(t *testing.T) {
	m := newTestTUI(t, "range: 1..3")
	m.press("a", "map: x", "enter")
	if m.mode != editMode || !m.isErr || !strings.Contains(m.msg, `unknown name "x"`) {
		t.Fatalf("mode %v, message %q", m.mode, m.msg)
	}
	m.press("backspace", "it", "enter")
	wantLines(t, m, "range: 1..3", "map: it")
}

func TestTUIEditsAUnit(t *testing.T) {
	m := newTestTUI(t, "set: ctx.a = 1", "  - ctx.b = 2", "map: ctx.b")
	m.press("e")
	if len(m.ed.rows) != 2 || m.ed.row != 1 || m.ed.text() != "ctx.b = 2" {
		t.Fatalf("an operator is edited with its value lines: %+v, row %d", m.ed.rows, m.ed.row)
	}
	// the indentation and "- " are not part of the text
	m.press("backspace")
	if m.ed.text() != "ctx.b = " || m.ed.col != len("ctx.b = ") {
		t.Fatalf("text %q", m.ed.text())
	}
	m.ed.home()
	m.press("backspace")
	if m.ed.row != 1 || m.ed.text() != "ctx.b = " {
		t.Fatalf("backspace at the start of a value keeps its prefix: row %d, %q", m.ed.row, m.ed.text())
	}
	m.ed.end()
	m.press("3", "enter")
	// value lines are put one level below their operator
	wantLines(t, m, "set: ctx.a = 1", "    - ctx.b = 3", "map: ctx.b")
}

func TestTUIAddsValueLines(t *testing.T) {
	m := newTestTUI(t, "set: ctx.a = 1", "    - ctx.b = 2", "map: ctx.c")
	// in focus, shift+enter edits the unit with a new value line at its end
	m.press("alt+enter", "ctx.c = 3", "alt+enter")
	if m.mode != editMode || m.ed.cur().kind != valueRow || m.ed.text() != "" {
		t.Fatalf("a new value line should follow: %+v", m.ed.cur())
	}
	m.press("enter") // the empty value line is dropped
	wantLines(t, m, "set: ctx.a = 1", "    - ctx.b = 2", "    - ctx.c = 3", "map: ctx.c")
	if m.mode != focusMode {
		t.Errorf("mode %v", m.mode)
	}

	// backspace in an empty value line removes it
	m.press("e", "alt+enter", "backspace")
	if len(m.ed.rows) != 3 || m.ed.row != 2 {
		t.Errorf("rows %+v, row %d", m.ed.rows, m.ed.row)
	}
	m.press("esc")

	// a line of a different kind takes no value lines: a new line follows
	m = newTestTUI(t, "# a note")
	m.press("alt+enter")
	if m.mode != editMode || m.from != 1 || m.ed.cur().kind != opRow {
		t.Errorf("from %d, row %+v", m.from, m.ed.cur())
	}
}

func TestTUIEscDropsOnlyTheNewLine(t *testing.T) {
	m := newTestTUI(t, "values: a", "count")
	m.press("alt+enter", "b", "alt+enter", "c", "alt+enter", "d", "esc")
	wantLines(t, m, "values: a", "    - b", "    - c", "count")
	if m.mode != focusMode || m.focus != 0 || !strings.Contains(m.msg, "kept") {
		t.Errorf("mode %v, focus %d, message %q", m.mode, m.focus, m.msg)
	}
	if !reflect.DeepEqual(m.previewValues(), []string{"3"}) {
		t.Errorf("the kept lines are previewed: %v", m.previewValues())
	}
	m.press("z")
	wantLines(t, m, "values: a", "    - b", "count")

	// a line that is not valid is not kept: shift+enter stays on it
	m = newTestTUI(t, "set: ctx.a = 1")
	m.press("alt+enter", "ctx.b = ", "alt+enter")
	if m.mode != editMode || !m.isErr || len(m.ed.rows) != 2 || m.ed.text() != "ctx.b = " {
		t.Fatalf("mode %v, message %q, rows %+v", m.mode, m.msg, m.ed.rows)
	}
	m.press("esc")
	wantLines(t, m, "set: ctx.a = 1")
}

func TestTUINoValueLinesForOperatorsWithoutValues(t *testing.T) {
	m := newTestTUI(t, "values: a", "count")
	m.press("G", "alt+enter")
	if m.mode != focusMode || !m.isErr || !strings.Contains(m.msg, "count takes no values") {
		t.Fatalf("mode %v, message %q", m.mode, m.msg)
	}
	m.press("e", "alt+enter")
	if m.mode != editMode || len(m.ed.rows) != 1 || !strings.Contains(m.msg, "count takes no values") {
		t.Errorf("rows %+v, message %q", m.ed.rows, m.msg)
	}
	m.press("esc")
	wantLines(t, m, "values: a", "count")

	// an operator with one value takes it on its line only
	m = newTestTUI(t, "values: a", "map: it")
	m.press("G", "e", "alt+enter")
	if len(m.ed.rows) != 1 || !strings.Contains(m.msg, "map takes one value, written after the colon") {
		t.Errorf("rows %+v, message %q", m.ed.rows, m.msg)
	}
	// but a ''' value after its colon has lines
	m.press("esc", "e", "backspace", "backspace", `'''`, "alt+enter", "it", "enter")
	wantLines(t, m, "values: a", `map: '''`, "    it", `    '''`)
}

func TestTUIExpandsBlock(t *testing.T) {
	m := newTestTUI(t, "values: a")
	m.press("a", `exec: '''`, "enter")
	if got := m.ed.lines(); !reflect.DeepEqual(got, []string{`exec: '''`, "", `    '''`}) || m.ed.row != 1 {
		t.Fatalf("expanded: %q, row %d", got, m.ed.row)
	}
	// shift+enter adds a line to the value's text; enter accepts
	m.press("tr a-z A-Z", "alt+enter", "cat", "enter")
	wantLines(t, m, "values: a", `exec: '''`, "    tr a-z A-Z", "    cat", `    '''`)

	// editing the value again keeps its closing line, which is not edited
	m.press("e")
	if len(m.ed.rows) != 4 || m.ed.row != 2 {
		t.Fatalf("the whole value is edited: %q, row %d", m.ed.lines(), m.ed.row)
	}
	m.press("down")
	if m.ed.row != 2 {
		t.Errorf("the closing line is skipped: row %d", m.ed.row)
	}
	// shift+enter splits a line of the text, tab indents within it
	m.ed.col = 1
	m.press("alt+enter", "tab")
	if got := m.ed.lines(); !reflect.DeepEqual(got, []string{`exec: '''`, "    tr a-z A-Z", "    c", "        at", `    '''`}) {
		t.Errorf("split: %q", got)
	}
}

func TestTUIExpandsValueBlock(t *testing.T) {
	m := newTestTUI(t, "values: a")
	m.press("e", "alt+enter", `'''`, "enter", "b", "alt+enter", "c", "enter")
	wantLines(t, m, "values: a", `    - '''`, "        b", "        c", `        '''`)
	if !reflect.DeepEqual(m.previewValues(), []string{"a", "b\nc"}) {
		t.Errorf("preview %q", m.previewValues())
	}
}

func TestTUICompletesValueLines(t *testing.T) {
	m := newTestTUI(t, "set: ctx.n = 1", "set: ctx.m = 2")
	m.press("G", "alt+enter", "ctx.")
	if m.menu == nil || m.menu.items[0].Value != "n" {
		t.Errorf("a value line completes for its operator: %+v (hint %q)", m.menu, m.hint)
	}
}

func TestTUIMoveCopyDeleteUndo(t *testing.T) {
	m := newTestTUI(t, "range: 1..3", "map: it * 2", "sum")
	m.press("down", "m", "down", "enter")
	wantLines(t, m, "range: 1..3", "sum", "map: it * 2")
	if m.focus != 2 {
		t.Errorf("focus %d after move", m.focus)
	}
	m.press("z")
	wantLines(t, m, "range: 1..3", "map: it * 2", "sum")
	m.press("Z")
	wantLines(t, m, "range: 1..3", "sum", "map: it * 2")

	m.press("G", "c", "enter")
	wantLines(t, m, "range: 1..3", "sum", "map: it * 2", "map: it * 2")
	m.press("d")
	wantLines(t, m, "range: 1..3", "sum", "map: it * 2")
}

func TestTUIMovesValueLinesWithTheirOperator(t *testing.T) {
	m := newTestTUI(t, "range: 1..2", "set: ctx.a = 1", "    - ctx.b = 2", "map: it + ctx.b")
	m.press("down", "m", "down", "enter")
	wantLines(t, m, "range: 1..2", "map: it + ctx.b", "set: ctx.a = 1", "    - ctx.b = 2")
	if m.focus != 2 {
		t.Errorf("focus %d", m.focus)
	}
	m.press("d")
	wantLines(t, m, "range: 1..2", "map: it + ctx.b")
}

func TestTUIRefusedMoveStays(t *testing.T) {
	m := newTestTUI(t, "range: 1..2", "    map: it")
	m.press("G", "m", "up", "enter")
	if m.mode != moveMode || !m.isErr {
		t.Errorf("a sub-chain above its operator is refused: mode %v, message %q", m.mode, m.msg)
	}
	m.press("esc")
	wantLines(t, m, "range: 1..2", "    map: it")
}

func TestTUICommentsOutUnits(t *testing.T) {
	m := newTestTUI(t, "range: 1..3", "set: ctx.a = 1", "    - ctx.b = 2", "map: it * 2")
	m.press("down", "#")
	wantLines(t, m, "range: 1..3", "# set: ctx.a = 1", "#     - ctx.b = 2", "map: it * 2")
	if m.focus != 1 || !reflect.DeepEqual(m.previewValues(), []string{"2", "4", "6"}) {
		t.Fatalf("focus %d, preview %v", m.focus, m.previewValues())
	}
	m.press("down", "#", "up", "up", "#")
	wantLines(t, m, "# range: 1..3", "# set: ctx.a = 1", "#     - ctx.b = 2", "# map: it * 2")
	if !reflect.DeepEqual(m.previewValues(), []string(nil)) {
		t.Errorf("preview %v", m.previewValues())
	}
	m.press("#", "down", "#", "G", "#")
	wantLines(t, m, "range: 1..3", "set: ctx.a = 1", "    - ctx.b = 2", "map: it * 2")

	// an operator goes with its sub-chain, which would otherwise belong to
	// the operator above
	m = newTestTUI(t, "values: 10", "range: 1..2", "    map: it * 2", "    sum", "count")
	m.press("down", "#")
	wantLines(t, m, "values: 10", "# range: 1..2", "#     map: it * 2", "#     sum", "count")
	if !reflect.DeepEqual(m.previewValues(), []string{"1"}) {
		t.Errorf("preview %v", m.previewValues())
	}
	m.press("#")
	wantLines(t, m, "values: 10", "range: 1..2", "    map: it * 2", "    sum", "count")
}

func TestTUITabCompletesOrIndents(t *testing.T) {
	m := newTestTUI(t, "set: ctx.n = 1")
	// on a new line, tab lists the operators
	m.press("a", "tab")
	if m.menu == nil || m.ed.text() != "" || m.ed.rows[0].indent != 0 {
		t.Fatalf("menu %v, text %q, indent %d", m.menu, m.ed.text(), m.ed.rows[0].indent)
	}
	m.press("esc", "ran", "tab")
	if m.ed.text() != "range: " || m.ed.rows[0].indent != 0 {
		t.Fatalf("after text, tab completes: %q, indent %d", m.ed.text(), m.ed.rows[0].indent)
	}
	m.press("1..3", "tab")
	if m.ed.text() != "range: 1..3" || m.ed.rows[0].indent != 0 {
		t.Errorf("nothing to complete: nothing happens, %q, indent %d", m.ed.text(), m.ed.rows[0].indent)
	}
	m.press("esc", "a", "map: ctx.", "esc", "tab")
	if m.ed.text() != "map: ctx.n" {
		t.Errorf("a single ctx name is inserted: %q", m.ed.text())
	}

	// where there is nothing to complete and no text, tab indents
	m = newTestTUI(t, "range: 1..2", "values: a")
	m.press("G", "alt+enter", "tab")
	if m.ed.cur().kind != valueRow || m.ed.rows[0].indent != 4 || m.menu != nil {
		t.Errorf("the unit goes one level in: indent %d, menu %v", m.ed.rows[0].indent, m.menu)
	}
	m.press("esc")

	// in a value line, tab completes for its operator
	m = newTestTUI(t, "set: ctx.n = 1", "set: ctx.m = 2")
	m.press("G", "alt+enter", "ctx", "tab")
	if m.ed.cur().kind != valueRow || m.ed.text() != "ctx." {
		t.Fatalf("in a value line, tab completes: %q", m.ed.text())
	}
	m.press("tab")
	if m.ed.text() != "ctx.n" {
		t.Errorf("then the ctx name: %q (menu %+v)", m.ed.text(), m.menu)
	}
}

func TestTUIMovesBlocksAsUnits(t *testing.T) {
	m := newTestTUI(t, "values: a", `exec: '''`, "    cat", `    '''`, "count")
	m.press("G", "m", "up", "enter")
	wantLines(t, m, "values: a", "count", `exec: '''`, "    cat", `    '''`)
}

func TestTUIIndentFocused(t *testing.T) {
	m := newTestTUI(t, "range: 1..3", "map: it * 2")
	m.press("down", "tab")
	wantLines(t, m, "range: 1..3", "    map: it * 2")
	m.press("shift+tab")
	wantLines(t, m, "range: 1..3", "map: it * 2")
}

func TestTUIDot(t *testing.T) {
	m := newTestTUI(t, "set: ctx.n = 1")
	m.press("a", ".")
	if m.menu == nil || m.ed.text() != "" {
		t.Fatalf("at the start, . lists the operators: menu %v, text %q", m.menu, m.ed.text())
	}
	m.press("ra")
	if m.menu == nil || len(m.menu.items) != 1 || m.menu.items[0].Value != "range: " {
		t.Fatalf("typing filters the list: %+v", m.menu)
	}
	m.press("enter", "1.")
	if m.ed.text() != "range: 1." || m.menu != nil {
		t.Errorf("elsewhere, . is typed: %q", m.ed.text())
	}
	m.press("esc", "a", "map: ctx.")
	if m.menu == nil || m.menu.items[0].Value != "n" {
		t.Errorf("after ctx, . lists its names: %+v", m.menu)
	}
}

func TestTUIDocumentAreaKeepsItsSize(t *testing.T) {
	m := newTestTUI(t, "range: 1..3", "map: it")
	before := m.docRows()
	m.press("G", "e")
	if m.docRows() != before {
		t.Errorf("the preview moved: %d rows, then %d", before, m.docRows())
	}
	view := ansi.Strip(m.View().Content)
	for _, want := range []string{"✎    2  map: it", "preview: 3 items", "⏎ accept"} {
		if !strings.Contains(view, want) {
			t.Errorf("view lacks %q:\n%s", want, view)
		}
	}
}
