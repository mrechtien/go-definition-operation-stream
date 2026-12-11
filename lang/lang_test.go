package lang_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/mrechtien/go-defops/eval"
	"github.com/mrechtien/go-defops/lang"
	"github.com/mrechtien/go-defops/op"
	"github.com/mrechtien/go-defops/ops"
	"github.com/mrechtien/go-defops/stream"
)

func newSession(t *testing.T, lines ...string) *lang.Session {
	t.Helper()
	s := lang.NewSession(ops.Registry(), op.Env{Stdout: &bytes.Buffer{}, Stderr: &bytes.Buffer{}, Dir: t.TempDir()})
	for _, l := range lines {
		if _, err := s.Add(l); err != nil {
			t.Fatalf("add %q: %v", l, err)
		}
	}
	return s
}

func values(items []stream.Item) []string {
	out := make([]string, len(items))
	for i, it := range items {
		out[i] = eval.Text(it.Value)
	}
	return out
}

func TestAddRejectsInvalidLines(t *testing.T) {
	s := newSession(t, "range: 1..3")
	for _, bad := range []string{
		"nosuchop",
		"map: it +",    // invalid expression
		"map: x",       // unknown name
		"limit: ctx.n", // values are literal
		"- a value",    // range takes one value
	} {
		if _, err := s.Add(bad); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
	if got := s.Text(); got != "range: 1..3\n" {
		t.Errorf("rejected lines changed the document: %q", got)
	}
	s = newSession(t, "range: 1..3", "    map: it", "        map: it")
	if _, err := s.Add("  map: it"); err == nil {
		t.Error("an indentation between two levels was accepted")
	}
}

func TestPendingBlockAndDef(t *testing.T) {
	s := newSession(t)
	p, err := s.Add(`exec: '''`)
	if err != nil || p.Block != 1 {
		t.Fatalf("open block: pending %+v, err %v", p, err)
	}
	if p, _ = s.Add("echo hi"); p.Block != 1 {
		t.Fatalf("block content: pending %+v", p)
	}
	if p, err = s.Add(`'''`); err != nil || p.Any() {
		t.Fatalf("closed block: pending %+v, err %v", p, err)
	}

	s = newSession(t)
	if p, err = s.Add("ops:"); err != nil || p.EmptyOps != 1 {
		t.Fatalf("ops: alone: pending %+v, err %v", p, err)
	}
	if s.Indent() != 4 {
		t.Errorf("the first operation goes below ops: %d", s.Indent())
	}
	if p, err = s.Add("    twice: n"); err != nil || len(p.Defs) != 1 {
		t.Fatalf("def without body: pending %+v, err %v", p, err)
	}
	if s.Indent() != 8 {
		t.Errorf("its body goes below it: %d", s.Indent())
	}
	if p, err = s.Add("        map: it * ctx.n * 2"); err != nil || p.Any() {
		t.Fatalf("def body: pending %+v, err %v", p, err)
	}
}

func TestUndoAndLoad(t *testing.T) {
	s := newSession(t, "range: 1..3", "map: it * 2")
	if !s.Undo() || s.Text() != "range: 1..3\n" {
		t.Fatalf("undo: %q", s.Text())
	}
	if err := s.Load("map: x\n"); err == nil {
		t.Fatal("invalid text was loaded")
	}
	if err := s.Load(""); err != nil || len(s.Lines()) != 0 {
		t.Fatalf("an empty file loads as an empty document: %q, %v", s.Lines(), err)
	}
	if err := s.Load("range: 1..2\nmap: it + 1\n"); err != nil {
		t.Fatal(err)
	}
	pv, err := s.Preview(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got := values(pv.Items); !reflect.DeepEqual(got, []string{"2", "3"}) {
		t.Errorf("preview after load: %v", got)
	}
}

func TestPreviewSample(t *testing.T) {
	s := newSession(t, "range: 1..100", "map: it * 10")
	s.SampleSize = 3
	pv, err := s.Preview(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got := values(pv.Items); !reflect.DeepEqual(got, []string{"10", "20", "30"}) || !pv.More {
		t.Errorf("preview: %v more=%v", got, pv.More)
	}

	empty, err := newSession(t, "def:", "    n=1").Preview(context.Background())
	if err != nil || len(empty.Items) != 0 {
		t.Errorf("a document without steps previews nothing: %+v %v", empty, err)
	}
}

func TestPreviewShowsCtxPerItem(t *testing.T) {
	s := newSession(t, "def:", "    k=1", "set: ctx.arr = []", "range: 1..3", "set: ctx.arr += it", "    set: ctx.inner = it")
	pv, err := s.Preview(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, c := range pv.Ctx {
		got = append(got, eval.Text(c))
	}
	// constants that did not change and values set in sub-chains are not shown
	want := []string{`{"arr":[1]}`, `{"arr":[1,2]}`, `{"arr":[1,2,3]}`}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ctx per item: %v, want %v", got, want)
	}
}

func TestPreviewEffects(t *testing.T) {
	dir := t.TempDir()
	marker := dir + "/runs"
	s := newSession(t, "range: 1..2", "exec: echo x >> "+marker+"; echo $it")
	ctx := context.Background()

	// ask: blocked until approved
	pv, err := s.Preview(ctx)
	if err != nil || pv.Blocked == nil || pv.Blocked.Op != "exec" || pv.Blocked.Line != 2 {
		t.Fatalf("expected a blocked preview, got %+v, %v", pv, err)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("the blocked command ran")
	}
	s.Approve(pv.Blocked)
	for i := 0; i < 2; i++ {
		pv, err = s.Preview(ctx)
		if err != nil || pv.Blocked != nil {
			t.Fatalf("approved preview: %+v, %v", pv, err)
		}
		if got := values(pv.Items); !reflect.DeepEqual(got, []string{"1", "2"}) {
			t.Fatalf("preview: %v", got)
		}
	}
	// results are cached: two previews, one run per item
	data, _ := os.ReadFile(marker)
	if n := strings.Count(string(data), "x"); n != 2 {
		t.Errorf("the command ran %d times, want 2", n)
	}

	// off: never runs; on: runs without asking
	s2 := newSession(t, "exec: echo hi")
	s2.Effects = lang.Deny
	if pv, _ := s2.Preview(ctx); pv.Blocked == nil {
		t.Error("off: the command was not blocked")
	}
	s2.Effects = lang.Allow
	if pv, err := s2.Preview(ctx); err != nil || !reflect.DeepEqual(values(pv.Items), []string{"hi"}) {
		t.Errorf("on: %+v, %v", pv, err)
	}

	// changing the line asks again
	s.Undo()
	if _, err := s.Add("exec: echo y; echo $it"); err != nil {
		t.Fatal(err)
	}
	var blocked *lang.BlockedError
	if pv, _ := s.Preview(ctx); pv.Blocked == nil || !errors.As(error(pv.Blocked), &blocked) {
		t.Error("a changed command ran without approval")
	}
}

func TestRunIgnoresPolicy(t *testing.T) {
	s := newSession(t, "exec: echo real")
	s.Effects = lang.Deny
	out, err := s.Run()
	if err != nil {
		t.Fatal(err)
	}
	items, err := stream.Collect(context.Background(), out)
	if err != nil || !reflect.DeepEqual(values(items), []string{"real"}) {
		t.Errorf("run: %v, %v", values(items), err)
	}
}

func candidates(c lang.Completion) []string {
	out := make([]string, len(c.Candidates))
	for i, cand := range c.Candidates {
		out[i] = cand.Value
	}
	return out
}

func complete(s *lang.Session, line string) lang.Completion {
	return s.Complete(line, len(line))
}

func TestCompleteOperations(t *testing.T) {
	s := newSession(t, "ops:", "    twice: n", "        map: it * ctx.n * 2")
	c := complete(s, "fi")
	if got := candidates(c); !reflect.DeepEqual(got, []string{"filter: ", "first: "}) || c.Prefix != "fi" {
		t.Errorf("fi: %v (prefix %q)", got, c.Prefix)
	}
	if got := candidates(complete(s, "fl")); !reflect.DeepEqual(got, []string{"flatten"}) {
		t.Errorf("an operation without input gets no colon: %v", got)
	}
	if got := candidates(complete(s, "ops.")); !reflect.DeepEqual(got, []string{"ops.twice: "}) {
		t.Errorf("declared ops are offered as ops.<name>: %v", got)
	}
	if got := candidates(complete(s, "tw")); len(got) != 0 {
		t.Errorf("declared ops are called with ops.: %v", got)
	}
	if got := candidates(complete(s, "de")); !reflect.DeepEqual(got, []string{"def:"}) {
		t.Errorf("keywords at the top level: %v", got)
	}
	if got := candidates(complete(s, "op")); !reflect.DeepEqual(got, []string{"ops.twice: "}) {
		t.Errorf("ops calls, and no second ops: %v", got)
	}
	if got := candidates(complete(newSession(t, "range: 1..2"), "op")); !reflect.DeepEqual(got, []string{"ops:"}) {
		t.Errorf("the keyword: %v", got)
	}
	if got := candidates(complete(s, "    def")); len(got) != 0 {
		t.Errorf("keywords only at the top level: %v", got)
	}
	if got := candidates(complete(s, "    ops.")); len(got) != 0 {
		t.Errorf("an op cannot call itself: %v", got)
	}
	if c := complete(s, "map"); !strings.Contains(c.Hint, "map: <expr>") {
		t.Errorf("hint for a complete name: %q", c.Hint)
	}
}

func TestCompleteContext(t *testing.T) {
	s := newSession(t,
		"def:",
		"    size=3",
		"range: 1..2",
		"set: ctx.a = it",
		"map: it",
		"    set: ctx.inner = it",
		"    map: it",
	)
	c := complete(s, "map: ctx.")
	if got := candidates(c); !reflect.DeepEqual(got, []string{"a"}) {
		t.Errorf("top level, constants are not in ctx: %v", got)
	}
	if !strings.Contains(c.Hint, "`it` is the item") || !strings.Contains(c.Hint, "known: ctx.a)") || !strings.Contains(c.Hint, "def.<name>") {
		t.Errorf("expression hint: %q", c.Hint)
	}
	if got := candidates(complete(s, "    filter: ctx?.i")); !reflect.DeepEqual(got, []string{"inner"}) {
		t.Errorf("sub-chain: %v", got)
	}
	if got := candidates(complete(s, "map: i")); !reflect.DeepEqual(got, []string{"it"}) {
		t.Errorf("identifier: %v", got)
	}
	if got := candidates(complete(s, "map: it + c")); !reflect.DeepEqual(got, []string{"ctx."}) {
		t.Errorf("identifier after an operation: %v", got)
	}
	if got := candidates(complete(s, "map: it + d")); !reflect.DeepEqual(got, []string{"def."}) {
		t.Errorf("def:\n    %v", got)
	}
	if got := candidates(complete(s, "map: it + def.")); !reflect.DeepEqual(got, []string{"size"}) {
		t.Errorf("def. lists the constants: %v", got)
	}
	if got := candidates(complete(s, "exec: echo $")); !reflect.DeepEqual(got, []string{"it", "ctx_a", "def_size"}) {
		t.Errorf("shell: %v", got)
	}
	if c := complete(s, "limit: "); len(c.Candidates) != 0 || !strings.Contains(c.Hint, "literal values") {
		t.Errorf("values get a hint only: %+v", c)
	}
	if c := complete(s, "set: "); !reflect.DeepEqual(candidates(c), []string{"ctx."}) || !strings.Contains(c.Hint, "a new ctx name") {
		t.Errorf("set target: %+v", c)
	}
	if got := candidates(complete(s, "set: ctx.")); !reflect.DeepEqual(got, []string{"a"}) {
		t.Errorf("set: ctx. offers the known names to replace: %v", got)
	}
	if got := candidates(complete(s, "set: ctx.b = ctx.")); !reflect.DeepEqual(got, []string{"a"}) {
		t.Errorf("the expression of set: %v", got)
	}
	s2 := newSession(t, "values: 1", "set: ctx.total = it")
	if got := candidates(complete(s2, "map: ctx.")); !reflect.DeepEqual(got, []string{"total"}) {
		t.Errorf("a ctx.<name> set is known below: %v", got)
	}
}

func TestCompleteInDef(t *testing.T) {
	s := newSession(t,
		"def:",
		"    size=3",
		"ops:",
		"    scale: factor",
		"        set: ctx.half = it / 2",
	)
	if got := candidates(complete(s, "        map: ctx.")); !reflect.DeepEqual(got, []string{"half"}) {
		t.Errorf("a body's ctx holds only its sets: %v", got)
	}
	if c := complete(s, "        map: f"); !reflect.DeepEqual(candidates(c), []string{"factor"}) {
		t.Errorf("a body reads its params by name: %+v", c)
	}
	if c := complete(s, "        map: "); !strings.Contains(c.Hint, "params by name: factor") {
		t.Errorf("the hint names the params: %+v", c)
	}
	if got := candidates(complete(s, "        exec: echo $")); !reflect.DeepEqual(got, []string{"it", "factor", "ctx_half", "def_size"}) {
		t.Errorf("a shell line in a body: %v", got)
	}
	if c := complete(s, "    half"); len(c.Candidates) != 0 || !strings.Contains(c.Hint, "declares an operation under ops:") {
		t.Errorf("a line at the level of scale declares one: %+v", c)
	}
	if c := complete(s, "    map"); !strings.Contains(c.Hint, "map is a builtin operation") {
		t.Errorf("a taken name: %+v", c)
	}
	if got := candidates(complete(s, "ops.scale: f")); !reflect.DeepEqual(got, []string{"factor = "}) {
		t.Errorf("def call params: %v", got)
	}
	if got := candidates(complete(s, "ops.scale: factor = def.")); !reflect.DeepEqual(got, []string{"size"}) {
		t.Errorf("def call argument sees the constants: %v", got)
	}
	if got := candidates(complete(s, "        map: def.")); !reflect.DeepEqual(got, []string{"size"}) {
		t.Errorf("a def body sees the constants: %v", got)
	}
}

func TestCompleteValueLines(t *testing.T) {
	s := newSession(t, "range: 1..2", "set: ctx.a = it", "map: it")
	if got := candidates(complete(s, "    - ctx.")); !reflect.DeepEqual(got, []string{"a"}) {
		t.Errorf("value line of an expression operation: %v", got)
	}
	s = newSession(t, `exec: '''`)
	if c := complete(s, "echo $"); len(c.Candidates) != 0 || !strings.Contains(c.Hint, `'''`) {
		t.Errorf("inside a block: %+v", c)
	}
}

func TestCompletePeekLine(t *testing.T) {
	s := newSession(t, "values: 1")
	c := complete(s, "peek: ")
	if !slices.Contains(candidates(c), "exec: ") || slices.Contains(candidates(c), "def:") || !strings.Contains(c.Hint, "peek: exec: mkdir") {
		t.Errorf("after peek: %v, %q", candidates(c), c.Hint)
	}
	if got := candidates(complete(s, "peek: ex")); !reflect.DeepEqual(got, []string{"exec: "}) {
		t.Errorf("peek: ex: %v", got)
	}
	if c := complete(s, "peek: exec: ech"); !c.Shell {
		t.Errorf("the line's shell line: %+v", c)
	}
	if c := complete(s, "peek: map: i"); !slices.Contains(candidates(c), "it") {
		t.Errorf("the line's expression: %+v", c)
	}
	// its - lines are the line's: exec's params
	s = newSession(t, "values: 1", "peek: exec: rsync \"$@\"")
	if got := candidates(complete(s, "    - ou")); !reflect.DeepEqual(got, []string{"output = "}) {
		t.Errorf("- line of peek: exec: %v", got)
	}
	if got := s.LineOperation("peek: peek: exec: x"); got != "exec" {
		t.Errorf("LineOperation: %q", got)
	}
	if got := s.LineOperation("peek"); got != "peek" {
		t.Errorf("LineOperation of the block form: %q", got)
	}
}

func TestUnitsOfGroupsValueLines(t *testing.T) {
	lines := []string{
		"set: ctx.a = 1",    // 0: an operation
		"    - ctx.b = 2",   // 1: its value lines,
		"    # a note",      // 2: a note between them,
		"    - '''",         // 3: a ''' value
		"        x",         // 4
		"        '''",       // 5
		"# after",           // 6: a note after the last value stays apart
		"def:",              // 7: constants are values of defs
		"    n = 1",         // 8
		"map: it",           // 9
		"    - stray",       // 10: one more value line of map
		`exec: '''`,         // 11: an operation's ''' value
		"    - not a value", // 12
		`    '''`,           // 13
	}
	want := []lang.Unit{{0, 6}, {6, 7}, {7, 9}, {9, 11}, {11, 14}}
	if got := lang.UnitsOf(lines); !reflect.DeepEqual(got, want) {
		t.Errorf("units %v, want %v", got, want)
	}
}

func TestToggleComment(t *testing.T) {
	unit := []string{
		"    set: ctx.a = 1",
		"        - ctx.b = 2",
		"",
		`        - '''`,
		"            x",
		`            '''`,
	}
	out := lang.ToggleComment(unit)
	want := []string{
		"    # set: ctx.a = 1",
		"    #     - ctx.b = 2",
		"    #",
		`    #     - '''`,
		"    #         x",
		`    #         '''`,
	}
	if !reflect.DeepEqual(out, want) {
		t.Fatalf("commented:\n%s", strings.Join(out, "\n"))
	}
	// commented out, it stays one unit, among other comments
	doc := append(append([]string{"# a note", "map: it"}, out...), "    # another note", "count")
	if got := lang.UnitsOf(doc); !reflect.DeepEqual(got, []lang.Unit{{0, 1}, {1, 2}, {2, 8}, {8, 9}, {9, 10}}) {
		t.Errorf("units %v", got)
	}
	if back := lang.ToggleComment(out); !reflect.DeepEqual(back, unit) {
		t.Errorf("put back:\n%s", strings.Join(back, "\n"))
	}
}

func TestCommentSpan(t *testing.T) {
	lines := []string{
		"range: 1..2",  // 0
		"    map: it",  // 1: its sub-chain
		"    # a note", // 2
		"",             // 3
		"    sum",      // 4
		"# after",      // 5
		"count",        // 6
	}
	if got := lang.CommentSpan(lines, lang.Unit{From: 0, To: 1}); got != (lang.Unit{From: 0, To: 5}) {
		t.Errorf("an operation goes with its sub-chain: %v", got)
	}
	if got := lang.CommentSpan(lines, lang.Unit{From: 6, To: 7}); got != (lang.Unit{From: 6, To: 7}) {
		t.Errorf("without a sub-chain, the unit: %v", got)
	}
	out := lang.ToggleComment(lines[:5])
	doc := append(out, lines[5:]...)
	if got := lang.UnitsOf(doc); !reflect.DeepEqual(got, []lang.Unit{{0, 5}, {5, 6}, {6, 7}}) {
		t.Errorf("commented out, they are one unit: %v\n%s", got, strings.Join(doc, "\n"))
	}
	if back := lang.ToggleComment(out); !reflect.DeepEqual(back, lines[:5]) {
		t.Errorf("put back:\n%s", strings.Join(back, "\n"))
	}
}

func TestValueLines(t *testing.T) {
	s := newSession(t)
	if err := s.Load("ops:\n    twice: n\n        map: it * ctx.n\n    same\n        map: it\nrange: 1..2"); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{
		"values": "", "set": "", "select": "", "ops.twice": "", "defs": "", "def": "", "unknown": "", "ops.unknown": "",
		"count":     "count takes no values",
		"flatten":   "flatten takes no values",
		"ops.same":  "ops.same takes no values: op same has no params",
		"map":       "map takes one value, written after the colon (map: <expr>), not on - lines",
		"exec":      "", // its params
		"sidechain": `sidechain takes one value, written after the colon (sidechain: <name>, or several lines as a ''' value after the colon), not on - lines`,
	} {
		got := ""
		if err := s.ValueLines(name); err != nil {
			got = err.Error()
		}
		if got != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}
}

func TestPreviewRepeats(t *testing.T) {
	file := filepath.Join(t.TempDir(), "n")
	count := `exec: n=$(cat '` + file + `' 2>/dev/null || echo 0); n=$((n + 1)); echo $n > '` + file + `'; echo $n`
	s := newSession(t, `print: "run"`, count, "repeatIf: predicate = int(it) < 3; max = 5")
	s.Effects = lang.Allow
	pv, err := s.Preview(context.Background())
	if err != nil || pv.Repeats != 2 || len(pv.Items) != 1 || eval.Text(pv.Items[0].Value) != "3" {
		t.Fatalf("got %+v, %v", pv, err)
	}
	if pv.Printed != "run\n" {
		t.Errorf("the preview shows the last run's output: %q", pv.Printed)
	}
	// the next preview takes the command's last result from the cache
	pv, err = s.Preview(context.Background())
	if b, _ := os.ReadFile(file); err != nil || pv.Repeats != 0 || strings.TrimSpace(string(b)) != "3" {
		t.Errorf("got %+v, %v, %s runs", pv, err, b)
	}
}

func TestPreviewParallel(t *testing.T) {
	s := newSession(t, "range: 1..40", "parallel: lanes = 4", "    print", "    map: it * 2", "sum")
	pv, err := s.Preview(context.Background())
	if err != nil || len(pv.Items) != 1 || eval.Text(pv.Items[0].Value) != "1640" || strings.Count(pv.Printed, "\n") != 40 {
		t.Fatalf("got %+v, %v", pv, err)
	}
}

const blockDoc = "range: 1..2\nexec: '''\n    echo $it\n    '''\nmap: it\nsum"

func TestUnits(t *testing.T) {
	s := newSession(t)
	if err := s.Load(blockDoc); err != nil {
		t.Fatal(err)
	}
	want := []lang.Unit{{0, 1}, {1, 4}, {4, 5}, {5, 6}}
	if got := s.Units(); !reflect.DeepEqual(got, want) {
		t.Fatalf("units %v, want %v", got, want)
	}
	if u, ok := s.UnitAt(2); !ok || u != (lang.Unit{1, 4}) {
		t.Errorf("a line inside a block belongs to the block: %v", u)
	}

	// the point moves by units and never lands inside a block
	if s.Point() != 6 {
		t.Fatalf("point starts at the end: %d", s.Point())
	}
	s.Move(-2)
	if s.Point() != 4 {
		t.Errorf("two up from the end: %d", s.Point())
	}
	s.Move(-1)
	if s.Point() != 1 {
		t.Errorf("up over the block: %d", s.Point())
	}
	s.MoveTo(2)
	if s.Point() != 4 {
		t.Errorf("into the block snaps after it: %d", s.Point())
	}
	if u, ok := s.Current(); !ok || u != (lang.Unit{1, 4}) {
		t.Errorf("current: %v", u)
	}
	s.Move(-10)
	if _, ok := s.Current(); ok || s.Point() != 0 {
		t.Errorf("top: %d", s.Point())
	}
	s.Move(10)
	if s.Point() != 6 {
		t.Errorf("bottom: %d", s.Point())
	}
}

func TestEditInTheMiddle(t *testing.T) {
	s := newSession(t)
	if err := s.Load("range: 1..3\nmap: it * 2\nsum"); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	s.MoveTo(1)
	if _, err := s.Add("filter: it > 1"); err != nil {
		t.Fatal(err)
	}
	if s.Point() != 2 || s.Text() != "range: 1..3\nfilter: it > 1\nmap: it * 2\nsum\n" {
		t.Fatalf("insert: point %d, %q", s.Point(), s.Text())
	}
	if pv, _ := s.Preview(ctx); !reflect.DeepEqual(values(pv.Items), []string{"10"}) {
		t.Errorf("preview after insert: %v", values(pv.Items))
	}

	// a whole ''' value is one input
	if _, err := s.Add("exec: '''\n    cat\n    '''"); err != nil {
		t.Fatal(err)
	}
	if u, _ := s.Current(); u != (lang.Unit{2, 5}) {
		t.Errorf("the block is the current unit: %v", u)
	}
	// an open value in the middle would swallow the lines below
	if _, err := s.Add(`exec: '''`); err == nil || !strings.Contains(err.Error(), "not closed") {
		t.Errorf("open block in the middle: %v", err)
	}

	if _, err := s.Replace(lang.Unit{1, 2}, "filter: it >"); err == nil {
		t.Error("an invalid replacement was accepted")
	}
	if _, err := s.Replace(lang.Unit{1, 2}, "filter: it > 2"); err != nil {
		t.Fatal(err)
	}
	if err := s.Remove(lang.Unit{2, 5}); err != nil {
		t.Fatal(err)
	}
	if s.Text() != "range: 1..3\nfilter: it > 2\nmap: it * 2\nsum\n" || s.Point() != 2 {
		t.Fatalf("after replace and remove: point %d, %q", s.Point(), s.Text())
	}

	// removing what other lines need is refused
	s2 := newSession(t)
	if err := s2.Load("values:\n    - 1\nmap: it"); err != nil {
		t.Fatal(err)
	}
	if err := s2.Remove(lang.Unit{0, 1}); err == nil {
		t.Error("removed an operation its value lines need")
	}

	// undo walks back through every change
	for s.Undo() {
	}
	if s.Text() != "range: 1..3\nmap: it * 2\nsum\n" || s.Point() != 1 {
		t.Errorf("undo to the start: point %d, %q", s.Point(), s.Text())
	}
	s.Clear()
	if len(s.Lines()) != 0 || !s.Undo() || len(s.Lines()) != 3 {
		t.Errorf("clear and undo: %q", s.Lines())
	}
}

func TestOpenBlock(t *testing.T) {
	for text, want := range map[string]bool{
		"map: it":                         false,
		`exec: '''`:                       true,
		"exec: '''\n    echo\n    '''":    false,
		"values:\n    - '''\n      a":     true,
		`# exec: '''`:                     false,
		"map: [":                          true,
		"map: [\n    1,\n    # ]\n":       true,
		"map: [\n    1,\n]":               false,
		"- x = {\n    a: [1,\n        2]": true,
		"map: [1, 2]":                     false,
		"peek: exec: '''":                 true,
		"peek: exec: '''\n    a\n    '''": false,
		"print: a: b":                     false,
	} {
		if got := lang.OpenBlock(text); got != want {
			t.Errorf("%q: %v, want %v", text, got, want)
		}
	}
}

func TestCompleteAtThePoint(t *testing.T) {
	s := newSession(t)
	if err := s.Load("range: 1..3\nset: ctx.a = it\nset: ctx.b = it\nmap: it"); err != nil {
		t.Fatal(err)
	}
	s.MoveTo(2) // between the two sets: only a is known here
	if got := candidates(complete(s, "map: ctx.")); !reflect.DeepEqual(got, []string{"a"}) {
		t.Errorf("ctx at the point: %v", got)
	}
}

func TestPreviewPrintsWhatItShows(t *testing.T) {
	var out bytes.Buffer
	s := lang.NewSession(ops.Registry(), op.Env{Stdout: &out, Stderr: &out})
	for _, l := range []string{"range: 1..11", `print: "n=%s", it`} {
		if _, err := s.Add(l); err != nil {
			t.Fatal(err)
		}
	}
	s.SampleSize = 3
	pv, err := s.Preview(context.Background())
	if err != nil || !pv.More {
		t.Fatalf("%+v, %v", pv, err)
	}
	if pv.Printed != "n=1\nn=2\nn=3\n" {
		t.Errorf("printed %q", pv.Printed)
	}

	// an aggregation sees every item, so every print shows
	if _, err := s.Add("count"); err != nil {
		t.Fatal(err)
	}
	if pv, _ := s.Preview(context.Background()); !reflect.DeepEqual(values(pv.Items), []string{"11"}) || strings.Count(pv.Printed, "n=") != 11 {
		t.Errorf("count: %v, printed %q", values(pv.Items), pv.Printed)
	}
	if out.Len() != 0 {
		t.Errorf("a preview writes nothing itself: %q", out.String())
	}
}

func TestSetUndoRedo(t *testing.T) {
	s := newSession(t, "range: 1..3")
	if err := s.Set([]string{"range: 1..3", "map: it * 2"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Set([]string{"map: x"}); err == nil {
		t.Error("an invalid document must be refused")
	}
	if err := s.Set([]string{"exec: '''", "    echo"}); err == nil {
		t.Error("an open ''' value must be refused")
	}
	if !s.Undo() || s.Text() != "range: 1..3\n" {
		t.Fatalf("undo: %q", s.Text())
	}
	if !s.Redo() || s.Text() != "range: 1..3\nmap: it * 2\n" {
		t.Fatalf("redo: %q", s.Text())
	}
	if s.Redo() {
		t.Error("nothing left to redo")
	}
	s.Undo()
	if _, err := s.Add("sum"); err != nil || s.Redo() {
		t.Error("a new change drops what redo had")
	}
}

func TestIndents(t *testing.T) {
	s := newSession(t)
	if err := s.Load("def:\n    n=1\nrange: 1..3\n    set: ctx.a = it\n    exec: '''\n        echo\n        '''\nsum"); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		point  int
		levels []int
		indent int
	}{
		{0, []int{0}, 0},
		{2, []int{4, 0}, 0},    // below def: its value lines are no operations
		{3, []int{4, 0}, 4},    // below range, above its sub-chain: in it
		{4, []int{8, 4, 0}, 4}, // in the sub-chain
		{7, []int{8, 4, 0}, 4}, // below the block, still in the sub-chain
		{8, []int{4, 0}, 0},    // below sum
	}
	for _, c := range cases {
		s.MoveTo(c.point)
		if got := s.Indents(); !reflect.DeepEqual(got, c.levels) || s.Indent() != c.indent {
			t.Errorf("point %d: levels %v indent %d, want %v %d", c.point, got, s.Indent(), c.levels, c.indent)
		}
	}
	s.MoveTo(4)
	for current, next := range map[int]int{8: 4, 4: 0, 0: 0, 6: 4, 12: 8} {
		if got := s.Shallower(current); got != next {
			t.Errorf("shallower than %d: %d, want %d", current, got, next)
		}
	}
	for current, next := range map[int]int{0: 4, 4: 8, 8: 8, 6: 8, 12: 12} {
		if got := s.Deeper(current); got != next {
			t.Errorf("deeper than %d: %d, want %d", current, got, next)
		}
	}
}

func TestUndeclaredIsAcceptedButReported(t *testing.T) {
	s := newSession(t, "def:", "    size=3", "ops:", "    twice", "        map: it * 2", "range: 1..3", "map: it * def.size", "ops.twice")
	if err := s.Problems(); err != nil {
		t.Fatal(err)
	}
	// renaming the constant and the def while they are used: accepted
	lines := s.Lines()
	lines[1], lines[3] = "    n=3", "    double"
	if err := s.Set(lines); err != nil {
		t.Fatalf("the rename is kept: %v", err)
	}
	err := s.Problems()
	if err == nil || err.Error() != "line 7: def.size is not declared; line 8: ops.twice is not declared (constants: n; ops: double)" {
		t.Errorf("problems: %v", err)
	}
	if _, perr := s.Preview(context.Background()); perr == nil || !strings.Contains(perr.Error(), "def.size is not declared") {
		t.Errorf("the preview reports it: %v", perr)
	}
	// other errors are still refused
	lines[5] = "range: x"
	if err := s.Set(lines); err == nil {
		t.Error("an invalid step is refused")
	}
	lines[5], lines[6], lines[7] = "range: 1..3", "map: it * def.n", "ops.double"
	if err := s.Set(lines); err != nil || s.Problems() != nil {
		t.Errorf("fixed: %v, %v", err, s.Problems())
	}
}

func TestCompleteConstLines(t *testing.T) {
	s := newSession(t, "def:", "    n=1")
	if got := candidates(complete(s, "    m=ex")); !reflect.DeepEqual(got, []string{"exec: "}) {
		t.Errorf("an operation line as the value: %v", got)
	}
	if c := complete(s, "    m=12"); len(c.Candidates) != 0 || !strings.Contains(c.Hint, `"a string" in quotes`) {
		t.Errorf("a literal gets the hint: %+v", c)
	}
	if got := candidates(complete(s, "    m=map: def.")); !reflect.DeepEqual(got, []string{"n"}) {
		t.Errorf("the line's own completion: %v", got)
	}
	if got := candidates(complete(s, "    m=de")); !reflect.DeepEqual(got, []string{"def."}) {
		t.Errorf("an expression, no keywords as a value: %v", got)
	}
	if got := candidates(complete(s, "    m=def.n + def.")); !reflect.DeepEqual(got, []string{"n"}) {
		t.Errorf("an expression as the value: %v", got)
	}
}

func TestCompleteNamedParams(t *testing.T) {
	s := newSession(t, "ops:", "    wrap: s; pre = \"<\"", "        map: ctx.pre + ctx.s", "values: 1")
	cases := []struct{ line, want string }{
		{"http: ", "url = |method = |query = |headers = |body = |fail = |response = |timeout = |cookies = "},
		{"http: u", "url = "},
		{"http: url = \"x\"; ", "method = |query = |headers = |body = |fail = |response = |timeout = |cookies = "},
		{"http: url = \"x\"; method = ", `"GET"|"HEAD"|"POST"|"PUT"|"PATCH"|"DELETE"|"OPTIONS"`},
		{"http: url = \"x\"; method = \"p", `"POST"|"PUT"|"PATCH"`},
		{"http: url = def.", ""},
		{"http: url = \"x\"; body = rea", "read: "},
		{"http: url = \"x\"; headers = merge({a: 1}, {b: 2}); ", "method = |query = |body = |fail = |response = |timeout = |cookies = "},
		{"ops.wrap: ", "s = |pre = "},
		{"ops.wrap: pre = \"[\"; ", "s = "},
	}
	for _, c := range cases {
		got := strings.Join(candidates(complete(s, c.line)), "|")
		if got != c.want {
			t.Errorf("%q: got %q, want %q", c.line, got, c.want)
		}
	}
	lines := newSession(t, "http:", "    - url = \"x\"")
	if got := strings.Join(candidates(complete(lines, "    - me")), "|"); got != "method = " {
		t.Errorf("on a - line: %q", got)
	}
	c := complete(s, "http: url = \"x\"; timeout = ")
	if !strings.Contains(c.Hint, `timeout: a duration such as "30s" · default "30s"`) {
		t.Errorf("the hint of a param: %q", c.Hint)
	}
	if c := complete(s, "http: verb = "); !strings.Contains(c.Hint, `http has no param "verb"`) {
		t.Errorf("an unknown param: %q", c.Hint)
	}
	if c := complete(s, "ops.wrap: "); !strings.Contains(c.Hint, `params: s; pre = "<"`) {
		t.Errorf("the hint of a call: %q", c.Hint)
	}
}

func TestPreviewConstants(t *testing.T) {
	s := newSession(t, "def:", "    n=2", "    m=map: def.n * 10")
	pv, err := s.Preview(context.Background())
	if err != nil || len(pv.Consts) != 2 || pv.Defs["n"] != 2 || pv.Defs["m"] != 20 {
		t.Fatalf("without a chain: %+v, %v", pv, err)
	}
	if _, err := s.Add("values: 1"); err != nil {
		t.Fatal(err)
	}
	if pv, err := s.Preview(context.Background()); err != nil || pv.Defs["m"] != 20 || len(pv.Items) != 1 {
		t.Errorf("with a chain: %+v, %v", pv, err)
	}
}

func TestUnitsOfLists(t *testing.T) {
	s := newSession(t)
	doc := "range: 1..2\nmap: {\n    n: it,\n    # a note\n    m: [1,\n        2],\n}\nvalues:\n    - [\n        1,\n      ]\n    - 2\nsum\n"
	if err := s.Load(doc); err != nil {
		t.Fatal(err)
	}
	want := []lang.Unit{{0, 1}, {1, 7}, {7, 12}, {12, 13}}
	if got := s.Units(); !reflect.DeepEqual(got, want) {
		t.Errorf("units %v, want %v", got, want)
	}
}

func TestCompleteSidechainNames(t *testing.T) {
	s := newSession(t,
		"values: 1",
		"sidechain: size",
		"    map: 2",
		"sidechain: parts",
	)
	// inside the last sidechain: its own name and the one before
	if got := candidates(complete(s, "    map: s")); !reflect.DeepEqual(got, []string{"size"}) {
		t.Errorf("inside: %v", got)
	}
	if c := complete(s, "    map: "); !strings.Contains(c.Hint, "sidechain names: parts, size") {
		t.Errorf("the hint names them: %q", c.Hint)
	}
	if got := candidates(complete(s, "exec: echo $p")); !reflect.DeepEqual(got, []string{"parts"}) {
		t.Errorf("a shell line: %v", got)
	}
	// an aggregate step ends them
	s = newSession(t, "values: 1", "sidechain: size", "    map: 2", "count")
	if got := candidates(complete(s, "map: s")); len(got) != 0 {
		t.Errorf("after count: %v", got)
	}
}

func TestSidechainNotes(t *testing.T) {
	s := newSession(t, "values: \"a b\"", "sidechain: w", "    split", "map: w")
	if got := s.Notes(); len(got) != 1 || !strings.Contains(got[1], "sidechain w may give several values per item") {
		t.Errorf("notes %v", got)
	}
}

func TestPreviewCachesPerItemAndNames(t *testing.T) {
	// the same value flows for both items, but the command reads it
	s := newSession(t, "values: 1; 2", "sidechain: s", "    map: 0", `    exec: printf '%s' "$it"`, "map: s")
	s.Effects = lang.Allow
	pv, err := s.Preview(context.Background())
	if err != nil || len(pv.Items) != 2 || eval.Text(pv.Items[0].Value) != "1" || eval.Text(pv.Items[1].Value) != "2" {
		t.Fatalf("got %+v, %v", pv.Items, err)
	}
}

func TestPreviewReadsNoStdin(t *testing.T) {
	s := lang.NewSession(ops.Registry(), op.Env{Stdin: strings.NewReader("a\n"), Stdout: &bytes.Buffer{}, Stderr: &bytes.Buffer{}, Dir: t.TempDir()})
	if _, err := s.Add("stdin: lines = true"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Preview(context.Background()); err == nil || !strings.Contains(err.Error(), "nothing is piped in here") {
		t.Errorf("a preview reads no stdin: %v", err)
	}
}

func TestCompleteSwitch(t *testing.T) {
	s := newSession(t, "range: 1..3", "switch")
	if got := candidates(complete(s, "    ")); !reflect.DeepEqual(got, []string{"case: ", "default"}) {
		t.Errorf("below switch: %v", got)
	}
	if got := candidates(complete(s, "    de")); !reflect.DeepEqual(got, []string{"default"}) {
		t.Errorf("below switch, de: %v", got)
	}
	if got := candidates(complete(s, "de")); slices.Contains(got, "default") || !slices.Contains(got, "def:") {
		t.Errorf("not below switch: %v", got)
	}
	s = newSession(t, "range: 1..3", "switch", "    case: it > 1", "        set: ctx.big = true")
	if got := candidates(complete(s, "        ")); slices.Contains(got, "case: ") || !slices.Contains(got, "map: ") {
		t.Errorf("below a case, its steps: %v", got)
	}
	if got := candidates(complete(s, "    ")); !reflect.DeepEqual(got, []string{"case: ", "default"}) {
		t.Errorf("the next case: %v", got)
	}
	if got := candidates(complete(s, "map: ctx.")); !reflect.DeepEqual(got, []string{"big"}) {
		t.Errorf("a set in a case goes on after the switch: %v", got)
	}
	if got := candidates(complete(s, "    case: i")); !slices.Contains(got, "it") {
		t.Errorf("a case's expression: %v", got)
	}
	// an operation line after a colon is never a clause
	s = newSession(t, "range: 1..3", "switch", "    default")
	if got := candidates(complete(s, "peek: ")); slices.Contains(got, "case: ") || !slices.Contains(got, "map: ") {
		t.Errorf("after peek: %v", got)
	}
}

func TestCompleteDeclaredOpDoc(t *testing.T) {
	s := newSession(t, "ops:", "    # copy a file to the backup", "    copy: f", "        exec: cp \"$f\" b", "    # map: it", "    same", "        map: it")
	c := complete(s, "ops.")
	var got []string
	for _, cand := range c.Candidates {
		got = append(got, cand.Value+" "+cand.Description)
	}
	want := []string{"ops.copy:  declared op, params: f · copy a file to the backup", "ops.same declared op, no params"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %q", got)
	}
}
