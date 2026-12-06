package lang_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/mrechtien/fluent-shell-commands/eval"
	"github.com/mrechtien/fluent-shell-commands/lang"
	"github.com/mrechtien/fluent-shell-commands/op"
	"github.com/mrechtien/fluent-shell-commands/ops"
	"github.com/mrechtien/fluent-shell-commands/stream"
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
	p, err := s.Add(`exec: """`)
	if err != nil || p.Block != 1 {
		t.Fatalf("open block: pending %+v, err %v", p, err)
	}
	if p, _ = s.Add("echo hi"); p.Block != 1 {
		t.Fatalf("block content: pending %+v", p)
	}
	if p, err = s.Add(`"""`); err != nil || p.Any() {
		t.Fatalf("closed block: pending %+v, err %v", p, err)
	}

	s = newSession(t)
	if p, err = s.Add("def: twice; n"); err != nil || len(p.Defs) != 1 {
		t.Fatalf("def without body: pending %+v, err %v", p, err)
	}
	if p, err = s.Add("    map: it * ctx.n * 2"); err != nil || p.Any() {
		t.Fatalf("def body: pending %+v, err %v", p, err)
	}
}

func TestUndoAndLoad(t *testing.T) {
	s := newSession(t, "range: 1..3", "map: it * 2")
	if l, ok := s.Undo(); !ok || l != "map: it * 2" {
		t.Fatalf("undo: %q %v", l, ok)
	}
	if err := s.Load("map: x\n"); err == nil {
		t.Fatal("invalid text was loaded")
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

	empty, err := newSession(t, "defs:", "    n=1").Preview(context.Background())
	if err != nil || len(empty.Items) != 0 {
		t.Errorf("a document without steps previews nothing: %+v %v", empty, err)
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

func TestCompleteOperators(t *testing.T) {
	s := newSession(t, "def: twice; n", "    map: it * ctx.n * 2")
	c := complete(s, "fi")
	if got := candidates(c); !reflect.DeepEqual(got, []string{"filter: ", "first: "}) || c.Prefix != "fi" {
		t.Errorf("fi: %v (prefix %q)", got, c.Prefix)
	}
	if got := candidates(complete(s, "fl")); !reflect.DeepEqual(got, []string{"flatten"}) {
		t.Errorf("an operator without input gets no colon: %v", got)
	}
	if got := candidates(complete(s, "tw")); !reflect.DeepEqual(got, []string{"twice: "}) {
		t.Errorf("defs are offered: %v", got)
	}
	if got := candidates(complete(s, "de")); !reflect.DeepEqual(got, []string{"defs:", "def: "}) {
		t.Errorf("keywords at the top level: %v", got)
	}
	if got := candidates(complete(s, "    de")); len(got) != 0 {
		t.Errorf("keywords only at the top level: %v", got)
	}
	if got := candidates(complete(s, "    tw")); len(got) != 0 {
		t.Errorf("a def cannot call itself: %v", got)
	}
	if c := complete(s, "map"); !strings.Contains(c.Hint, "map: <expr>") {
		t.Errorf("hint for a complete name: %q", c.Hint)
	}
}

func TestCompleteContext(t *testing.T) {
	s := newSession(t,
		"defs:",
		"    size=3",
		"range: 1..2",
		"set: a = it",
		"map: it",
		"    set: inner = it",
		"    map: it",
	)
	c := complete(s, "map: ctx.")
	if got := candidates(c); !reflect.DeepEqual(got, []string{"a", "size"}) {
		t.Errorf("top level: %v", got)
	}
	if !strings.Contains(c.Hint, "`it` is the item") || !strings.Contains(c.Hint, "ctx.a, ctx.size") {
		t.Errorf("expression hint: %q", c.Hint)
	}
	if got := candidates(complete(s, "    filter: ctx?.i")); !reflect.DeepEqual(got, []string{"inner"}) {
		t.Errorf("sub-chain: %v", got)
	}
	if got := candidates(complete(s, "map: i")); !reflect.DeepEqual(got, []string{"it"}) {
		t.Errorf("identifier: %v", got)
	}
	if got := candidates(complete(s, "map: it + c")); !reflect.DeepEqual(got, []string{"ctx."}) {
		t.Errorf("identifier after an operator: %v", got)
	}
	if got := candidates(complete(s, "exec: echo $")); !reflect.DeepEqual(got, []string{"it", "a", "size"}) {
		t.Errorf("shell: %v", got)
	}
	if c := complete(s, "limit: "); len(c.Candidates) != 0 || !strings.Contains(c.Hint, "literal values") {
		t.Errorf("values get a hint only: %+v", c)
	}
	if c := complete(s, "set: "); len(c.Candidates) != 0 || !strings.Contains(c.Hint, "new ctx name") {
		t.Errorf("set name: %+v", c)
	}
}

func TestCompleteInDef(t *testing.T) {
	s := newSession(t,
		"defs:",
		"    size=3",
		"def: scale; factor",
		"    set: half = it / 2",
	)
	if got := candidates(complete(s, "    map: ctx.")); !reflect.DeepEqual(got, []string{"factor", "half"}) {
		t.Errorf("def body sees params and its sets only: %v", got)
	}
	if got := candidates(complete(s, "scale: f")); !reflect.DeepEqual(got, []string{"factor = "}) {
		t.Errorf("def call params: %v", got)
	}
	if got := candidates(complete(s, "scale: factor = ctx.")); !reflect.DeepEqual(got, []string{"size"}) {
		t.Errorf("def call argument sees the caller's ctx: %v", got)
	}
}

func TestCompleteValueLines(t *testing.T) {
	s := newSession(t, "range: 1..2", "set: a = it", "map: it")
	if got := candidates(complete(s, "    - ctx.")); !reflect.DeepEqual(got, []string{"a"}) {
		t.Errorf("value line of an expression operator: %v", got)
	}
	s = newSession(t, `exec: """`)
	if c := complete(s, "echo $"); len(c.Candidates) != 0 || !strings.Contains(c.Hint, `"""`) {
		t.Errorf("inside a block: %+v", c)
	}
}
