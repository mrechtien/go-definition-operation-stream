package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/reeflective/readline"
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
		"set: sq = it * it",
		"# a comment is not previewed",
		"map: it + ctx.sq",
	)
	for _, want := range []string{
		"  = 1\n  = 2\n  = 3\n",
		`error: line 2: map: "x": unknown name "x"`,
		"  = 1    (ctx: sq=1)",
		"  = 12    (ctx: sq=9)",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if got := r.s.Text(); got != "range: 1..3\nset: sq = it * it\n# a comment is not previewed\nmap: it + ctx.sq\n" {
		t.Errorf("document:\n%s", got)
	}
}

func TestReplBlocks(t *testing.T) {
	r := newTestRepl(t)
	out := drive(t, r,
		`exec: """`,
		"echo one",
		":not a command inside a block",
		`"""`,
		":show",
	)
	if !strings.Contains(out, "the preview stops before line 1: exec has effects") {
		t.Errorf("exec ran without asking:\n%s", out)
	}
	if !strings.Contains(out, "   3  :not a command inside a block") {
		t.Errorf("block lines are content:\n%s", out)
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
	file := filepath.Join(dir, "chain.sot")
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
		"  removed: range: 1..10",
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
	if _, err := newRepl(filepath.Join("..", "..", "examples", "01-basics.sot"), &out, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "  = 270") {
		t.Errorf("load previews the example:\n%s", out.String())
	}
	if _, err := newRepl("no/such/file.sot", &out, &out); err == nil {
		t.Error("a missing file was accepted")
	}
}

func TestCompletionsWidenToTheWord(t *testing.T) {
	r := newTestRepl(t)
	drive(t, r, "values: 1", "set: total = it")
	c := completions(r.s, "map: ctx.t")
	if c.PREFIX != "ctx.t" {
		t.Errorf("prefix %q", c.PREFIX)
	}
	var got []string
	c.EachValue(func(comp readline.Completion) readline.Completion { got = append(got, comp.Value); return comp })
	if len(got) != 1 || got[0] != "ctx.total" {
		t.Errorf("values %q", got)
	}
}
