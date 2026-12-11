package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func drive(t *testing.T, r *repl, lines ...string) string {
	t.Helper()
	var out bytes.Buffer
	r.out = &out
	if err := scripted(r, strings.NewReader(strings.Join(lines, "\n")+"\n")); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

func newTestRepl(t *testing.T) *repl {
	t.Helper()
	r, err := newRepl("", &bytes.Buffer{}, &bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestReplBuildsAndPreviews(t *testing.T) {
	r := newTestRepl(t)
	out := drive(t, r,
		"range: 1..3",
		"map: x", // rejected
		"set: ctx.sq = it * it",
		"# a comment is not previewed",
		"map: it + ctx.sq",
	)
	for _, want := range []string{
		"  = 1\n  = 2\n  = 3\n",
		`not added: line 2: map: "x": unknown name "x"`,
		"  = 1    (ctx: sq=1)",
		"  = 12    (ctx: sq=9)",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if got := r.s.Text(); got != "range: 1..3\nset: ctx.sq = it * it\n# a comment is not previewed\nmap: it + ctx.sq\n" {
		t.Errorf("document:\n%s", got)
	}
}

func TestReplBlocks(t *testing.T) {
	r := newTestRepl(t)
	out := drive(t, r,
		`exec: '''`,
		"echo one",
		":not a command inside a block",
		`'''`,
		":show",
	)
	if !strings.Contains(out, "the preview stops before line 1: exec has effects") {
		t.Errorf("exec ran without asking:\n%s", out)
	}
	if !strings.Contains(out, "   3  :not a command inside a block") {
		t.Errorf("block lines are content:\n%s", out)
	}
}

func TestReplLists(t *testing.T) {
	r := newTestRepl(t)
	out := drive(t, r, "values: 1; 2", "map: [", "    it,", "    it * 10,", "]")
	if !strings.Contains(out, "  = [1,10]\n  = [2,20]\n") {
		t.Errorf("a list typed line by line:\n%s", out)
	}
}

func TestReplAsksForEffects(t *testing.T) {
	r := newTestRepl(t)
	var questions []string
	r.ask = func(q string) bool { questions = append(questions, q); return true }
	out := drive(t, r, "values: 1; 2", `exec: echo "n$it"`, "map: it + \"!\"")
	if len(questions) != 1 || !strings.Contains(questions[0], `line 2 runs "exec: echo \"n$it\""`) {
		t.Errorf("questions: %q", questions)
	}
	if !strings.Contains(out, "  = n1!\n  = n2!\n") {
		t.Errorf("output:\n%s", out)
	}
}

func TestReplCommands(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "chain.dos")
	r := newTestRepl(t)
	out := drive(t, r,
		"range: 1..10",
		":preview 2",
		":undo",
		":undo",
		"values: 3; 4",
		":save "+file,
		":clear",
		":show",
		":load "+file,
		":effects off",
		":effects maybe",
		":run",
		":nope",
		":quit",
		"values: never read",
	)
	for _, want := range []string{
		"  = 1\n  = 2\n  ...\n",
		"  undone\n  nothing to undo\n",
		"  the document is empty",
		"  saved " + file,
		"   1  values: 3; 4",
		"effects in previews: off",
		`:effects expects ask, on or off, got "maybe"`,
		"3\n4\n",
		"unknown command :nope",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	data, _ := os.ReadFile(file)
	if string(data) != "values: 3; 4\n" {
		t.Errorf("saved %q", data)
	}
	if strings.Contains(r.s.Text(), "never read") {
		t.Error("lines after :quit were handled")
	}
}

func TestReplLoadOnStart(t *testing.T) {
	var out bytes.Buffer
	if _, err := newRepl(filepath.Join("..", "..", "examples", "01-basics.dos"), &out, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "  = 270") {
		t.Errorf("load previews the example:\n%s", out.String())
	}
	if _, err := newRepl("no/such/file.dos", &out, &out); err == nil {
		t.Error("a missing file was accepted")
	}
}

func TestReplNavigation(t *testing.T) {
	r := newTestRepl(t)
	out := drive(t, r,
		"range: 1..3",
		`exec: '''`,
		"    echo $it",
		`    '''`,
		"sum",
		":1", // the point goes below line 1
		"filter: it > 1",
		":show",
	)
	want := "     1  range: 1..3\n     2  filter: it > 1\n▸       (new lines go in here)\n     3  exec: '''\n"
	if !strings.Contains(out, want) {
		t.Fatalf("insert below line 1:\n%s", out)
	}

	// the block is one unit: deleting any of its lines deletes it all
	out = drive(t, r, ":d 4", ":show")
	if !strings.Contains(out, "deleted lines 3-5") || strings.Contains(out, "echo") {
		t.Errorf("delete the block:\n%s", out)
	}
	if got := r.s.Text(); got != "range: 1..3\nfilter: it > 1\nsum\n" {
		t.Errorf("after delete: %q", got)
	}

	// edit: the next input replaces the line
	out = drive(t, r, ":e 2", "filter: it >", "filter: it > 2")
	if !strings.Contains(out, "editing line 2, the next input replaces it: filter: it > 1") ||
		!strings.Contains(out, "not changed: line 2") || !strings.Contains(out, "  = 3\n") {
		t.Errorf("edit:\n%s", out)
	}
	if got := r.s.Text(); got != "range: 1..3\nfilter: it > 2\nsum\n" {
		t.Errorf("after edit: %q", got)
	}

	// deleting a line others need is refused; undo walks back
	out = drive(t, r, ":d 1", ":u", ":u", ":$", ":show")
	if !strings.Contains(out, ":delete: line 1:") && !strings.Contains(out, "deleted line 1") {
		t.Errorf("delete line 1:\n%s", out)
	}
	if got := r.s.Text(); got != "range: 1..3\nfilter: it > 1\nsum\n" {
		t.Errorf("after undo: %q", got)
	}

	for _, bad := range []string{":d 9", ":e x", ":d 3-1"} {
		if out := drive(t, r, bad); !strings.Contains(out, "expected a line number") && !strings.Contains(out, "the document has 3 lines") {
			t.Errorf("%s: %s", bad, out)
		}
	}
	if out := drive(t, r, ":0", ":d"); !strings.Contains(out, "there is no line above the point") {
		t.Errorf(":d at the top: %s", out)
	}
}

func TestDotOpensPalette(t *testing.T) {
	for before, want := range map[string]bool{
		"":            true,
		"    ":        true,
		"    ma":      true,
		"map: it":     false,
		"range: 1":    false,
		"- ctx":       false,
		"exec: x\n":   false,
		"# a comment": false,
	} {
		if got := palette(before); got != want {
			t.Errorf("palette(%q) = %v, want %v", before, got, want)
		}
	}
	for before, want := range map[string]bool{
		"map: ctx":    true,
		"ctx":         true,
		"map: ctx?":   true,
		"map: myctx":  false,
		"map: it.ctx": false,
	} {
		if got := ctxRef.MatchString(before); got != want {
			t.Errorf("ctxRef(%q) = %v, want %v", before, got, want)
		}
	}
}

func TestReplEditKeepsThePoint(t *testing.T) {
	r := newTestRepl(t)
	drive(t, r, "range: 1..3", "map: it", "sum")
	drive(t, r, ":e 1", `exec: '''`, "    seq 1 $it", `    '''`) // 1 line becomes 3
	if got, want := r.s.Point(), 5; got != want {
		t.Errorf("point after the edit: %d, want %d (the end)", got, want)
	}
	drive(t, r, ":1", ":e 3", ":show") // :1 is in the block: the point goes below it; a command cancels the edit
	if r.editing != nil || r.s.Point() != 3 {
		t.Errorf("after cancel: editing %v, point %d", r.editing, r.s.Point())
	}
}

func TestReplShowsNames(t *testing.T) {
	r := newTestRepl(t)
	out := drive(t, r, "values: 1; 2", "sidechain: d", "    map: it * 10")
	if !strings.Contains(out, "  = 1    with d=10\n  = 2    with d=20\n") {
		t.Errorf("the preview shows what a sidechain bound:\n%s", out)
	}
}

// TestReplValues checks :value, and the values defops edit takes after the
// file: what previews give constants, never part of the document.
func TestReplValues(t *testing.T) {
	path := filepath.Join(t.TempDir(), "v.dos")
	if err := os.WriteFile(path, []byte("def:\n    src\nvalues: 1\nmap: def.src + \"!\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	in := strings.NewReader(":preview\n:value src=b\n:value\n:value src\n")
	if err := editCmd([]string{path, "src=a"}, in, &out, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"= a!",
		"src=b in previews and runs, for this session (never saved)",
		"= b!",
		"values for previews: src=b",
		"src: no value for previews",
		"the constant src has no value",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, out.String())
		}
	}
	if b, _ := os.ReadFile(path); strings.Contains(string(b), "src=") {
		t.Errorf("the file got a value:\n%s", b)
	}
	for _, args := range [][]string{{path, "other.dos"}, {path, "1x=2"}} {
		if err := editCmd(args, strings.NewReader(""), &bytes.Buffer{}, &bytes.Buffer{}); err == nil {
			t.Errorf("defops edit %v: expected an error", args)
		}
	}
}
