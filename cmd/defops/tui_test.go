package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/mrechtien/go-defops/eval"
	"github.com/mrechtien/go-defops/lang"
)

// newTestTUI opens an editor on a file with the given lines.
func newTestTUI(t *testing.T, lines ...string) *tui {
	t.Helper()
	path := filepath.Join(t.TempDir(), "t.dos")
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
// "tab", "shift+tab", "backspace", "f1".."f5", or text to type.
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
		"end":       {Code: tea.KeyEnd},
		"f1":        {Code: tea.KeyF1},
		"f2":        {Code: tea.KeyF2},
		"f3":        {Code: tea.KeyF3},
		"f4":        {Code: tea.KeyF4},
		"f5":        {Code: tea.KeyF5},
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
		t.Fatalf("an operation is edited with its value lines: %+v, row %d", m.ed.rows, m.ed.row)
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
	// value lines are put one level below their operation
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
	m := newTestTUI(t, "values: \"a\"", "count")
	m.press("alt+enter", `"b"`, "alt+enter", `"c"`, "alt+enter", `"d"`, "esc")
	wantLines(t, m, "values: \"a\"", `    - "b"`, `    - "c"`, "count")
	if m.mode != focusMode || m.focus != 0 || !strings.Contains(m.msg, "kept") {
		t.Errorf("mode %v, focus %d, message %q", m.mode, m.focus, m.msg)
	}
	if !reflect.DeepEqual(m.previewValues(), []string{"3"}) {
		t.Errorf("the kept lines are previewed: %v", m.previewValues())
	}
	m.press("z")
	wantLines(t, m, "values: \"a\"", `    - "b"`, "count")

	// a line that is not valid is not kept: shift+enter stays on it
	m = newTestTUI(t, "set: ctx.a = 1")
	m.press("alt+enter", "ctx.b = ", "alt+enter")
	if m.mode != editMode || !m.isErr || len(m.ed.rows) != 2 || m.ed.text() != "ctx.b = " {
		t.Fatalf("mode %v, message %q, rows %+v", m.mode, m.msg, m.ed.rows)
	}
	m.press("esc")
	wantLines(t, m, "set: ctx.a = 1")
}

func TestTUINoValueLinesForOperationsWithoutValues(t *testing.T) {
	m := newTestTUI(t, "values: \"a\"", "count")
	m.press("G", "alt+enter")
	if m.mode != focusMode || !m.isErr || !strings.Contains(m.msg, "count takes no values") {
		t.Fatalf("mode %v, message %q", m.mode, m.msg)
	}
	m.press("e", "alt+enter")
	if m.mode != editMode || len(m.ed.rows) != 1 || !strings.Contains(m.msg, "count takes no values") {
		t.Errorf("rows %+v, message %q", m.ed.rows, m.msg)
	}
	m.press("esc")
	wantLines(t, m, "values: \"a\"", "count")

	// an operation with one value takes it on its line only
	m = newTestTUI(t, "values: \"a\"", "map: it")
	m.press("G", "e", "alt+enter")
	if len(m.ed.rows) != 1 || !strings.Contains(m.msg, "map takes one value, written after the colon") {
		t.Errorf("rows %+v, message %q", m.ed.rows, m.msg)
	}
	// but a ''' value after its colon has lines
	m.press("esc", "e", "backspace", "backspace", `'''`, "alt+enter", "it", "enter")
	wantLines(t, m, "values: \"a\"", `map: '''`, "    it", `    '''`)
}

func TestTUIExpandsBlock(t *testing.T) {
	m := newTestTUI(t, "values: \"a\"")
	m.press("a", `exec: '''`, "enter")
	if got := m.ed.lines(); !reflect.DeepEqual(got, []string{`exec: '''`, "", `    '''`}) || m.ed.row != 1 {
		t.Fatalf("expanded: %q, row %d", got, m.ed.row)
	}
	// shift+enter adds a line to the value's text; enter accepts
	m.press("tr a-z A-Z", "alt+enter", "cat", "enter")
	wantLines(t, m, "values: \"a\"", `exec: '''`, "    tr a-z A-Z", "    cat", `    '''`)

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
	m := newTestTUI(t, "values: \"a\"")
	m.press("e", "alt+enter", `'''`, "enter", "b", "alt+enter", "c", "enter")
	wantLines(t, m, "values: \"a\"", `    - '''`, "        b", "        c", `        '''`)
	if !reflect.DeepEqual(m.previewValues(), []string{"a", "b\nc"}) {
		t.Errorf("preview %q", m.previewValues())
	}
}

func TestTUIExpandsList(t *testing.T) {
	m := newTestTUI(t, "range: 1..2")
	m.press("a", "map: [", "enter")
	if got := m.ed.lines(); !reflect.DeepEqual(got, []string{"map: [", "", "    ]"}) || m.ed.row != 1 || m.ed.col != 4 {
		t.Fatalf("expanded: %q, row %d col %d", got, m.ed.row, m.ed.col)
	}
	m.press("it,", "alt+enter", "it * 2", "enter")
	wantLines(t, m, "range: 1..2", "map: [", "        it,", "        it * 2", "    ]")
	if !reflect.DeepEqual(m.previewValues(), []string{"[1,2]", "[2,4]"}) {
		t.Errorf("preview %q", m.previewValues())
	}
}

func TestTUIExpandsValueList(t *testing.T) {
	m := newTestTUI(t, "values: \"a\"")
	m.press("e", "alt+enter", "{", "enter", `"k": 1,`, "enter")
	wantLines(t, m, "values: \"a\"", "    - {", `            "k": 1,`, "        }")
	// at the end of the line that closes it, the next value follows
	m.press("e", "alt+enter", `"b"`, "enter")
	wantLines(t, m, "values: \"a\"", "    - {", `            "k": 1,`, "        }", `    - "b"`)
	if !reflect.DeepEqual(m.previewValues(), []string{"a", `{"k":1}`, "b"}) {
		t.Errorf("preview %q", m.previewValues())
	}
}

func TestTUICompletesValueLines(t *testing.T) {
	m := newTestTUI(t, "set: ctx.n = 1", "set: ctx.m = 2")
	m.press("G", "alt+enter", "ctx.")
	if m.menu == nil || m.menu.items[0].Value != "n" {
		t.Errorf("a value line completes for its operation: %+v (hint %q)", m.menu, m.hint)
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

func TestTUIMovesValueLinesWithTheirOperation(t *testing.T) {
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
		t.Errorf("a sub-chain above its operation is refused: mode %v, message %q", m.mode, m.msg)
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

	// an operation goes with its sub-chain, which would otherwise belong to
	// the operation above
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
	// on a new, empty line, tab indents: . lists the operations there
	m.press("a", "tab")
	if m.menu != nil || m.ed.text() != "" || m.ed.rows[0].indent != 4 {
		t.Fatalf("menu %v, text %q, indent %d", m.menu, m.ed.text(), m.ed.rows[0].indent)
	}
	m.press("tab")
	if m.ed.rows[0].indent != 4 {
		t.Errorf("not deeper than one step below the operation above: indent %d", m.ed.rows[0].indent)
	}
	m.press("shift+tab", "ran", "tab")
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
	m = newTestTUI(t, "range: 1..2", "values: \"a\"")
	m.press("G", "alt+enter", "tab")
	if m.ed.cur().kind != valueRow || m.ed.rows[0].indent != 4 || m.menu != nil {
		t.Errorf("the unit goes one level in: indent %d, menu %v", m.ed.rows[0].indent, m.menu)
	}
	m.press("esc")

	// in a value line, tab completes for its operation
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
	m := newTestTUI(t, "values: \"a\"", `exec: '''`, "    cat", `    '''`, "count")
	m.press("G", "m", "up", "enter")
	wantLines(t, m, "values: \"a\"", "count", `exec: '''`, "    cat", `    '''`)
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
		t.Fatalf("at the start, . lists the operations: menu %v, text %q", m.menu, m.ed.text())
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

func screen(m *tui) string { return ansi.Strip(m.View().Content) }

func wantScreen(t *testing.T, m *tui, want []string, not []string) {
	t.Helper()
	view := screen(m)
	for _, w := range want {
		if !strings.Contains(view, w) {
			t.Errorf("screen lacks %q:\n%s", w, view)
		}
	}
	for _, w := range not {
		if strings.Contains(view, w) {
			t.Errorf("screen shows %q:\n%s", w, view)
		}
	}
}

func TestTUIViews(t *testing.T) {
	m := newTestTUI(t, "# header", "def:", "    size=3", "ops:", "    twice", "        map: it * 2", "range: 1..3", "ops.twice")
	wantScreen(t, m, []string{"F2 CHAIN", "⋯ 3 lines of def: (F4)", "⋯ 3 lines of ops: (F3)", "7  range: 1..3", "8  ops.twice"}, []string{"size=3", "    twice"})
	if u, _ := m.focused(); u.From != 6 {
		t.Errorf("the focus starts on the chain: line %d", u.From+1)
	}
	m.press("f3")
	wantScreen(t, m, []string{"F3 OPS", "⋯ 3 lines of def: (F4)", "4  ops:", "5      twice", "⋯ 2 lines of the chain (F2)"}, []string{"range: 1..3", "size=3"})
	m.press("f4")
	wantScreen(t, m, []string{"F4 DEF", "1  # header", "3      size=3", "⋯ 3 lines of ops: (F3)", "⋯ 2 lines of the chain (F2)"}, []string{"range: 1..3", "    twice"})
	m.press("f3", "G")
	if u, _ := m.focused(); u.From != 5 {
		t.Errorf("G goes to the last line of ops: line %d", u.From+1)
	}
	m.press("down")
	if u, _ := m.focused(); u.From != 5 {
		t.Errorf("the focus stays in ops: line %d", u.From+1)
	}

	// a line that belongs to the other section switches the view
	m.press("a", "shift+tab", "shift+tab", "map: it + 1", "enter")
	wantLines(t, m, "# header", "def:", "    size=3", "ops:", "    twice", "        map: it * 2", "map: it + 1", "range: 1..3", "ops.twice")
	if m.view != lang.ChainSection || !strings.Contains(m.msg, "line 7 belongs to the chain, so F2 shows it now") {
		t.Errorf("view %v, message %q", m.view, m.msg)
	}

	// F1 shows the help, any key closes it; F2 to F4 wait for an edit
	m.press("f1")
	if !m.help {
		t.Error("F1 shows the help")
	}
	m.press("f1", "e", "f3")
	if m.help || m.view != lang.ChainSection || m.mode != editMode {
		t.Errorf("help %v, view %v, mode %v", m.help, m.view, m.mode)
	}
	m.press("esc", "f3")
	if m.view != lang.OpsSection {
		t.Errorf("F3 shows ops: %v", m.view)
	}
}

func TestTUIDefsRow(t *testing.T) {
	m := newTestTUI(t, "# my chain", "range: 1..3")
	m.press("f4")
	wantScreen(t, m, []string{"▸       def:   (e, ⏎ or a adds a constant)", "⋯ 2 lines of the chain (F2)"}, nil)
	if m.dirty() {
		t.Error("showing the defs: row does not change the document")
	}
	m.press("d")
	if !strings.Contains(m.msg, "written with its first constant") {
		t.Errorf("d on the defs: row: %q", m.msg)
	}

	// the defs: line is fixed: the edit starts on its first constant
	m.press("e")
	if m.ed.row != 1 || !m.ed.rows[0].fixed {
		t.Fatalf("row %d, rows %+v", m.ed.row, m.ed.rows)
	}
	m.press("up", "x=1", "esc")
	wantLines(t, m, "# my chain", "range: 1..3")
	m.press("a", "n=2", "alt+enter", "m=3", "enter")
	wantLines(t, m, "# my chain", "def:", "    n=2", "    m=3", "range: 1..3")
	wantScreen(t, m, []string{"2  def:"}, []string{"adds a constant"})

	// backspace keeps the cursor off def:; without constants it goes away
	m.press("e", "backspace", "backspace", "backspace", "backspace")
	if m.ed.row == 0 {
		t.Fatal("the cursor is on def:")
	}
	m.press("backspace", "backspace", "backspace", "backspace")
	if m.ed.row != 1 || len(m.ed.rows) != 2 {
		t.Fatalf("the last constant line stays: row %d, %+v", m.ed.row, m.ed.rows)
	}
	m.press("enter")
	wantLines(t, m, "# my chain", "range: 1..3")
}

func TestTUIMovesWithinTheView(t *testing.T) {
	m := newTestTUI(t, "def:", "    size=3", "range: 1..3", "ops:", "    twice", "        map: it * 2", "ops.twice")
	m.press("f2", "m", "down", "enter") // past ops.twice, not past ops:
	wantLines(t, m, "def:", "    size=3", "ops:", "    twice", "        map: it * 2", "ops.twice", "range: 1..3")

	// an operation under ops: moves with its body, past the others
	m = newTestTUI(t, "ops:", "    a", "        map: it", "    b: n", "        map: it * ctx.n", "range: 1..2")
	m.press("f3", "down", "m", "down", "enter")
	wantLines(t, m, "ops:", "    b: n", "        map: it * ctx.n", "    a", "        map: it", "range: 1..2")

	// constants move among the constants, def: with its block
	m = newTestTUI(t, "def:", "    a=1", "    b=2", "range: 1..3")
	m.press("f4", "down", "m", "down", "enter")
	wantLines(t, m, "def:", "    b=2", "    a=1", "range: 1..3")
}

func TestTUIDollarListsConstants(t *testing.T) {
	m := newTestTUI(t, "def:", "    size=3", "range: 1..3")
	m.press("G", "a", "map: it * $")
	if m.menu == nil || len(m.menu.items) != 1 || m.menu.items[0].Value != "def.size" {
		t.Fatalf("$ lists the constants: %+v", m.menu)
	}
	m.press("enter", "enter")
	wantLines(t, m, "def:", "    size=3", "range: 1..3", "map: it * def.size")
	m.press("a", "exec: echo $")
	if m.menu == nil || m.menu.items[0].Value != "it" {
		t.Fatalf("in a shell line, $ lists it and the ctx names: %+v", m.menu)
	}
	m.press("down", "enter")
	if m.ed.text() != "exec: echo $def_size" {
		t.Errorf("shell lines read $def_<name>: %q", m.ed.text())
	}
}

func TestTUIReportsUndeclared(t *testing.T) {
	m := newTestTUI(t, "def:", "    size=3", "ops:", "    twice", "        map: it * 2", "range: 1..3", "map: it * def.size", "ops.twice")
	// renaming a constant in use: kept, and reported
	m.press("f4", "down", "e", "backspace", "backspace", "backspace", "backspace", "backspace", "backspace", "n=3", "enter")
	wantLines(t, m, "def:", "    n=3", "ops:", "    twice", "        map: it * 2", "range: 1..3", "map: it * def.size", "ops.twice")
	if !m.isErr || !strings.Contains(m.msg, "line 7: def.size is not declared") {
		t.Errorf("message %q", m.msg)
	}
	// still reported after the next edit, until it is fixed
	m.press("f3", "g", "down", "e", "backspace", "backspace", "backspace", "backspace", "backspace", "double", "enter")
	if !strings.Contains(m.msg, "def.size is not declared; line 8: ops.twice is not declared") {
		t.Errorf("message %q", m.msg)
	}
	m.press("f2", "G", "e", "backspace", "backspace", "backspace", "backspace", "backspace", "double", "enter")
	m.press("up", "e", "backspace", "backspace", "backspace", "backspace", "n", "enter")
	wantLines(t, m, "def:", "    n=3", "ops:", "    double", "        map: it * 2", "range: 1..3", "map: it * def.n", "ops.double")
	if m.msg != "" {
		t.Errorf("fixed, but: %q", m.msg)
	}
}

func TestTUIDefDotListsDefs(t *testing.T) {
	m := newTestTUI(t, "ops:", "    twice", "        map: it * 2", "range: 1..3")
	m.press("G", "a", "ops.")
	if m.ed.text() != "ops." || m.menu == nil || m.menu.items[0].Value != "ops.twice" {
		t.Fatalf("text %q, menu %+v", m.ed.text(), m.menu)
	}
}

func TestTUIDefsPageShowsValues(t *testing.T) {
	m := newTestTUI(t, "def:", "    n=2", "    s=\"a b\"", "    l=values: 1; 2", "range: 1..3")
	wantScreen(t, m, []string{"preview: 3 items", "= 1"}, []string{"values:"})
	m.press("f4")
	wantScreen(t, m, []string{"values: 3 constants", `  n = 2`, `  s = "a b"`, "  l = [1,2]    (values, line 4)"}, []string{"= 3"})
	m.press("e")
	wantScreen(t, m, []string{"values: 3 constants", "  l = [1,2]"}, nil)
}

func TestTUIEditsConstBlocks(t *testing.T) {
	m := newTestTUI(t, "def:", "    cfg=fromYAML: '''", "        a: 1", "        '''", "    n=2", "values: 1")
	m.press("f4", "down")
	if u, _ := m.focused(); u.From != 1 || u.To != 4 {
		t.Fatalf("the block belongs to its constant: %+v", u)
	}
	m.press("down", "e", "up") // from n=2, past the closing line
	if r := m.ed.cur(); r.kind != contentRow || string(r.text) != "a: 1" {
		t.Fatalf("the block's line: %+v", m.ed.cur())
	}
	m.press("end", "alt+enter", "b: 2", "enter")
	wantLines(t, m, "def:", "    cfg=fromYAML: '''", "        a: 1", "        b: 2", "        '''", "    n=2", "values: 1")
	if m.pv.Defs["cfg"] == nil {
		t.Fatalf("values: %+v (%v)", m.pv.Defs, m.pvErr)
	}
	if u, _ := m.focused(); u.From != 1 {
		t.Errorf("the focus stays on the constant edited: %+v", u)
	}
	// a new constant with a block: Enter after ''' opens its text
	m.press("G", "alt+enter", "s=exec: '''", "enter", "echo hi", "enter")
	wantLines(t, m, "def:", "    cfg=fromYAML: '''", "        a: 1", "        b: 2", "        '''", "    n=2", "    s=exec: '''", "        echo hi", "        '''", "values: 1")
}

func TestTUIFocusesConstants(t *testing.T) {
	m := newTestTUI(t, "def:", "    cfg=fromYAML: '''", "        a: 1", "        '''", "    n=2", "range: 1..2")
	m.press("f4", "down")
	wantScreen(t, m, []string{"▸    2      cfg=fromYAML", "▸    4          '''", "     1  def:", "     5      n=2"}, nil)

	// ⇧⏎ on a constant with a ''' value: a new constant after its text
	m.press("alt+enter")
	if r := m.ed.cur(); r.kind != valueRow || m.ed.row != 4 {
		t.Fatalf("row %d: %+v", m.ed.row, r)
	}
	m.press("s=\"x\"", "enter")
	wantLines(t, m, "def:", "    cfg=fromYAML: '''", "        a: 1", "        '''", "    s=\"x\"", "    n=2", "range: 1..2")

	// a and A add next to the focused constant, after def: the first
	m.press("g", "a", "f=1", "enter")
	wantLines(t, m, "def:", "    f=1", "    cfg=fromYAML: '''", "        a: 1", "        '''", "    s=\"x\"", "    n=2", "range: 1..2")
	if u, _ := m.focused(); u.From != 1 {
		t.Errorf("the new constant is focused: %+v", u)
	}
	m.press("A", "e=0", "enter")
	wantLines(t, m, "def:", "    e=0", "    f=1", "    cfg=fromYAML: '''", "        a: 1", "        '''", "    s=\"x\"", "    n=2", "range: 1..2")

	// d deletes the constant; the last one takes def: with it
	m.press("down", "down", "d")
	wantLines(t, m, "def:", "    e=0", "    f=1", "    s=\"x\"", "    n=2", "range: 1..2")
	m = newTestTUI(t, "def:", "    n=2", "range: 1..2")
	m.press("f4", "down", "d")
	wantLines(t, m, "range: 1..2")
}

func TestTUIAddsOps(t *testing.T) {
	m := newTestTUI(t, "def:", "    n=1", "range: 1..3")
	m.press("f3")
	wantScreen(t, m, []string{"F3 OPS", "▸       ops:   (e, ⏎ or a adds an operation)", "⋯ 2 lines of def: (F4)"}, nil)
	if m.dirty() {
		t.Error("showing the ops: row does not change the document")
	}
	m.press("d")
	if !strings.Contains(m.msg, "ops: is written with its first operation") {
		t.Errorf("d on the ops: row: %q", m.msg)
	}

	// ops: is fixed: the edit starts on its first operation, below def:
	m.press("a")
	if m.ed.row != 1 || !m.ed.rows[0].fixed {
		t.Fatalf("row %d, rows %+v", m.ed.row, m.ed.rows)
	}
	if !strings.Contains(m.hint, "declares an operation under ops:") {
		t.Errorf("hint %q", m.hint)
	}
	m.press("x: n", "enter")
	wantLines(t, m, "def:", "    n=1", "ops:", "    x: n", "range: 1..3")
	if u, _ := m.focused(); u.From != 3 || m.view != lang.OpsSection {
		t.Errorf("the operation is focused: %+v, view %v", u, m.view)
	}
	// its body goes below it, the next operation at its level
	m.press("a", "map: it * ctx.n", "enter")
	wantLines(t, m, "def:", "    n=1", "ops:", "    x: n", "        map: it * ctx.n", "range: 1..3")
	m.press("a", "shift+tab", "y", "enter", "a", "count", "enter")
	wantLines(t, m, "def:", "    n=1", "ops:", "    x: n", "        map: it * ctx.n", "    y", "        count", "range: 1..3")

	// e on ops: does not edit it; d deletes an operation with its body,
	// the last one ops: with it
	m.press("g", "e")
	if m.mode != focusMode || !strings.Contains(m.msg, "ops: is fixed") {
		t.Errorf("mode %v, message %q", m.mode, m.msg)
	}
	m.press("down", "d")
	wantLines(t, m, "def:", "    n=1", "ops:", "    y", "        count", "range: 1..3")
	m.press("d")
	wantLines(t, m, "def:", "    n=1", "range: 1..3")
}

func TestTUICommentedOutStaysInTheChain(t *testing.T) {
	m := newTestTUI(t, "ops:", "    twice", "        map: it * 2", "range: 1..3")
	m.press("#")
	wantLines(t, m, "ops:", "    twice", "        map: it * 2", "# range: 1..3")
	if u, ok := m.focused(); !ok || u.From != 3 || m.view != lang.ChainSection {
		t.Fatalf("focus %+v (%v), view %v", u, ok, m.view)
	}
	wantScreen(t, m, []string{"▸    4  # range: 1..3"}, nil)
	m.press("#")
	wantLines(t, m, "ops:", "    twice", "        map: it * 2", "range: 1..3")
}

func TestTUIAddBeforeAHeadAddsBelowIt(t *testing.T) {
	m := newTestTUI(t, "def:", "    n=1", "ops:", "    x", "        count", "range: 1..3")
	m.press("f4", "A", "m=2", "enter")
	wantLines(t, m, "def:", "    m=2", "    n=1", "ops:", "    x", "        count", "range: 1..3")
	m.press("f3", "A", "y", "enter")
	wantLines(t, m, "def:", "    m=2", "    n=1", "ops:", "    y", "    x", "        count", "range: 1..3")

	// also on the rows shown before def: or ops: is written
	m = newTestTUI(t, "range: 1..3")
	m.press("f4", "A", "n=1", "enter", "f3", "A", "x", "enter")
	wantLines(t, m, "def:", "    n=1", "ops:", "    x", "range: 1..3")
}

func TestTUIRefusesTakenOperationNames(t *testing.T) {
	doc := []string{"ops:", "    x", "        count", "range: 1..3"}
	for _, tc := range []struct{ name, msg string }{
		{"map", "line 2: ops: map has the name of a builtin operation"},
		{"x", "ops: x is declared twice"},
	} {
		m := newTestTUI(t, doc...)
		m.press("f3", "a", tc.name, "enter")
		if m.mode != editMode || !m.isErr || !strings.Contains(m.msg, tc.msg) {
			t.Errorf("%s: not saved: mode %v, message %q", tc.name, m.mode, m.msg)
		}
		m.press("alt+enter")
		if len(m.ed.rows) != 1 || !strings.Contains(m.msg, tc.msg) {
			t.Errorf("%s: no line added: rows %+v, message %q", tc.name, m.ed.rows, m.msg)
		}
		m.press("esc")
		wantLines(t, m, doc...)
	}

	// on the ops: row shown before ops: is written, too
	m := newTestTUI(t, "range: 1..3")
	m.press("f3", "a", "map", "enter")
	if m.mode != editMode || !strings.Contains(m.msg, "map has the name of a builtin operation") {
		t.Errorf("mode %v, message %q", m.mode, m.msg)
	}

	// and when an operation with a body is renamed
	m = newTestTUI(t, doc...)
	m.press("f3", "down", "e", "backspace", "count", "enter")
	if m.mode != editMode || !strings.Contains(m.msg, "count has the name of a builtin operation") {
		t.Errorf("mode %v, message %q", m.mode, m.msg)
	}
}

func TestTUIIncludes(t *testing.T) {
	m := newTestTUI(t, "range: 1..3")
	dir := filepath.Dir(m.path)
	for name, src := range map[string]string{
		"lib/math.dos":  "def:\n    k=2\nops:\n    twice\n        map: it * 2\n",
		"lib/other.dos": "def:\n    j=1\n",
		"lib/notes.txt": "not offered",
	} {
		if err := os.MkdirAll(filepath.Join(dir, filepath.Dir(name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	m.press("f5")
	wantScreen(t, m, []string{"F5 INC", "▸       inc:   (e, ⏎ or a adds a path)", "includes: 0 files"}, nil)

	// inc: is fixed; ⇥ completes paths, with what each file declares
	m.press("a")
	if r := m.ed.cur(); !m.ed.rows[0].fixed || r.kind != valueRow || !r.dash {
		t.Fatalf("rows %+v", m.ed.rows)
	}
	m.press("tab")
	if m.ed.text() != "lib/" {
		t.Fatalf("the only entry: %q", m.ed.text())
	}
	m.press("tab")
	if m.menu == nil || len(m.menu.items) != 2 || m.menu.items[0].Value != "lib/math.dos" || m.menu.items[0].Description != "def: k · ops: twice" || m.menu.items[1].Description != "def: j" {
		t.Fatalf("menu %+v", m.menu)
	}
	m.press("esc", "m", "tab", "enter")
	wantLines(t, m, "inc:", "    - lib/math.dos", "range: 1..3")
	wantScreen(t, m, []string{"includes: 1 file", "  lib/math.dos", "def: k", "ops: twice"}, nil)

	// what it declares is used like the document's own
	m.press("f2", "G", "a", "ops.twice", "enter")
	wantScreen(t, m, []string{"= 2", "= 4", "= 6"}, nil)

	// a, A and ⇧⏎ add paths next to the focused one
	m.press("f5", "down", "alt+enter", "lib/other.dos", "enter")
	wantLines(t, m, "inc:", "    - lib/math.dos", "    - lib/other.dos", "range: 1..3", "ops.twice")
}

func TestTUIBrokenIncludeIsReported(t *testing.T) {
	// a file whose include is gone still opens, to be fixed
	m := newTestTUI(t, "inc:", "    - gone.dos", "range: 1..3")
	if !m.isErr || !strings.Contains(m.msg, "line 2: inc: gone.dos: no such file") {
		t.Errorf("message %q", m.msg)
	}
	m.press("f5")
	wantScreen(t, m, []string{"includes: error", "line 2: inc: gone.dos: no such file"}, nil)
}

func TestTUIKeepsAParallelDraft(t *testing.T) {
	m := newTestTUI(t, "values: 1")
	m.press("G", "a", "parallel: lanes = 2", "enter")
	if m.mode != focusMode {
		t.Fatalf("the line is kept: mode %v, message %q", m.mode, m.msg)
	}
	wantLines(t, m, "values: 1", "parallel: lanes = 2")
	if !strings.Contains(screen(m), "✗    2  parallel: lanes = 2") {
		t.Errorf("the line is marked:\n%s", screen(m))
	}
	if msg := m.messageLine(new(int), new(int), 0); !strings.Contains(msg, "line 2: parallel: expects the steps that run in lanes indented below it") {
		t.Errorf("the focused line tells why: %q", msg)
	}
	m.press("a", "map: it", "enter") // below parallel, a line starts in its body
	wantLines(t, m, "values: 1", "parallel: lanes = 2", "    map: it")
	if strings.Contains(screen(m), "✗") || len(m.invalid) != 0 {
		t.Errorf("fixed by the steps below: %v\n%s", m.invalid, screen(m))
	}
}

func TestTUINotesSidechains(t *testing.T) {
	m := newTestTUI(t, "values: \"a b\"", "sidechain: w", "    split", "map: w")
	m.focus = 0
	m.press("down")
	if m.focus != 1 || !strings.Contains(m.messageLine(new(int), new(int), 0), "line 2: sidechain w may give several values per item") {
		t.Errorf("focus %d, message %q", m.focus, m.messageLine(new(int), new(int), 0))
	}
	m.press("down")
	if strings.Contains(m.messageLine(new(int), new(int), 0), "several values") {
		t.Errorf("only on the sidechain: %q", m.messageLine(new(int), new(int), 0))
	}
}

// TestPreviewValues checks the values previews give constants: a required
// one has none until v gives it one, which the document never holds.
func TestPreviewValues(t *testing.T) {
	m := newTestTUI(t, "def:", "    # the folder to back up", "    src", "    keep=3", "values: 1", "map: def.src + \"/\" + str(def.keep)")
	wantScreen(t, m, []string{"previews need a value for each constant declared without one", "src    the folder to back up"}, nil)

	m.press("f4")
	wantScreen(t, m, []string{"src  = ?", "(required: v gives it a value for previews)", "keep = 3"}, nil)
	m.press("down", "v")
	if m.mode != promptMode || !strings.Contains(screen(m), "src for previews and ^R, not saved") {
		t.Fatalf("v on src asks for its value:\n%s", screen(m))
	}
	m.press("/home", "enter")
	m.do(m.preview())
	wantScreen(t, m, []string{`src  = "/home"`, "(preview value: v changes it)"}, []string{"= ?"})
	if strings.Contains(m.s.Text(), "/home") || m.dirty() {
		t.Errorf("a preview value goes into the document:\n%s", m.s.Text())
	}
	m.press("f2")
	m.do(m.preview())
	wantScreen(t, m, []string{"= /home/3"}, nil)

	// a value for a constant with its own, and :value to list and clear
	m.press(":", "value keep=7", "enter")
	m.do(m.preview())
	wantScreen(t, m, []string{"= /home/7"}, nil)
	m.press(":", "value", "enter")
	if !strings.Contains(m.msg, "values for previews: keep=7, src=/home") {
		t.Errorf(":value lists them: %q", m.msg)
	}
	m.press(":", "value src", "enter")
	m.do(m.preview())
	wantScreen(t, m, []string{"previews need a value"}, nil)

	// v only on a constant
	m.press("v")
	if m.mode != focusMode || !strings.Contains(m.msg, "focus one in def: (F4)") {
		t.Errorf("v outside def:: %v, %q", m.mode, m.msg)
	}
	m.press("f4", "down", "down", "down", "v", "backspace", "enter")
	m.do(m.preview())
	if _, ok := m.s.Values["keep"]; ok {
		t.Errorf("an empty value takes it away: %v", m.s.Values)
	}
}

func TestTUINewLineGoesIntoABody(t *testing.T) {
	m := newTestTUI(t, "range: 1..3")
	m.press("a", "switch", "enter", "a")
	if m.ed.rows[0].indent != 4 {
		t.Fatalf("below switch, a line starts at its clauses: indent %d", m.ed.rows[0].indent)
	}
	m.press("c", "tab")
	if m.ed.text() != "case: " {
		t.Errorf("below switch, only its clauses complete: %q", m.ed.text())
	}
	m.press("esc", "a", "d", "tab")
	if m.ed.text() != "default" {
		t.Errorf("default completes: %q", m.ed.text())
	}
	m.press("esc", "a", "case: it > 1", "enter", "a")
	if m.ed.rows[0].indent != 8 {
		t.Errorf("below case, a line starts in its steps: indent %d", m.ed.rows[0].indent)
	}
	m.press("map: it * 10", "enter")
	wantLines(t, m, "range: 1..3", "switch", "    case: it > 1", "        map: it * 10")
	if !reflect.DeepEqual(m.previewValues(), []string{"1", "20", "30"}) {
		t.Errorf("preview %v (%s)", m.previewValues(), m.msg)
	}

	m = newTestTUI(t, "range: 1..3", "sidechain: sq", "map: sq")
	m.press("down", "a")
	if m.ed.rows[0].indent != 4 {
		t.Errorf("below sidechain, a line starts in its body: indent %d", m.ed.rows[0].indent)
	}
	m.press("map: it * it", "enter")
	wantLines(t, m, "range: 1..3", "sidechain: sq", "    map: it * it", "map: sq")

	m = newTestTUI(t, "range: 1..3", "peek: print: it")
	m.press("G", "a")
	if m.ed.rows[0].indent != 0 {
		t.Errorf("peek with its line has its body: indent %d", m.ed.rows[0].indent)
	}
}
