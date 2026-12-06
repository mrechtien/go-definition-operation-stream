package ops_test

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/mrechtien/fluent-shell-commands/engine"
	"github.com/mrechtien/fluent-shell-commands/eval"
	"github.com/mrechtien/fluent-shell-commands/op"
	"github.com/mrechtien/fluent-shell-commands/ops"
	"github.com/mrechtien/fluent-shell-commands/stream"
)

// run compiles src and returns the text of every item it emits, joined by |.
func run(t *testing.T, reg *op.Registry, src string, vars map[string]any) (string, error) {
	t.Helper()
	p, err := engine.New(reg, op.Env{Stdout: &bytes.Buffer{}, Stderr: &bytes.Buffer{}}).Load(src)
	if err != nil {
		return "", err
	}
	s, err := p.Stream(vars)
	if err != nil {
		return "", err
	}
	items, err := stream.Collect(context.Background(), s)
	out := make([]string, len(items))
	for i, it := range items {
		out[i] = eval.Text(it.Value)
	}
	return strings.Join(out, "|"), err
}

func TestCommands(t *testing.T) {
	cases := []struct {
		name, src, want string
	}{
		{"range", "range: 1..4", "1|2|3|4"},
		{"range down", "range: 3..1", "3|2|1"},
		{"range step", "range: 0..10..5", "0|5|10"},
		{"range quoted", `range: "1..2"`, "1|2"},
		{"computed range", "defs: n=2\nmap: 1..ctx.n + 1\nflatten", "1|2|3"},
		{"values", `values: a; 1; {"k":"v"}`, `a|1|{"k":"v"}`},
		{"values long form", "values:\n    - x; y\n    - 2.5", "x; y|2.5"},
		{"values quoted", `values: "a; b"; "line\n2"; "7"`, "a; b|line\n2|7"},
		{"exec block", "range: 1..2\nexec: \"\"\"\n    n=$it\n    echo $((n * 3))\n    \"\"\"", "3|6"},
		{"map filter", "range: 1..6\nfilter: it % 2 == 0\nmap: it * 10", "20|40|60"},
		{"map with colon", "values: a\nmap: {k: it}\ntojson", `{"k":"a"}`},
		{"set", "range: 1..2\nset: n = it\n    - tag = 'x'\nmap: ctx.tag + str(ctx.n)", "x1|x2"},
		{"set sees item as it came in", "values: 1\nset: a = 5\n    - b = ctx?.a ?? 0\nmap: ctx.b", "0"},
		{"lines", "values: a\nmap: it + '\\nb\\n'\nlines", "a|b"},
		{"split", "values: a,b,,c\nsplit: ,", "a|b||c"},
		{"split fields", "exec: printf ' a  b '\nsplit", "a|b"},
		{"flatten list", "values: [1, 2]; [3]\nflatten", "1|2|3"},
		{"flatten map", `values: {"b": 2, "a": 1}` + "\nflatten\nmap: it.key + '=' + str(it.value)", "a=1|b=2"},
		{"json", `values: {"a":[1,2]}` + "\ntojson\nfromjson\nmap: it.a\ntojson", "[1,2]"},
		{"distinct", "values: 1; 1; b; b\ndistinct", "1|b"},
		{"distinct typed", "values: 1\nmap: [it, str(it)]\nflatten\ndistinct", "1|1"},
		{"distinct key", "values: apple; avocado; banana\ndistinct: it[0:1]", "apple|banana"},
		{"skip limit", "range: 1..10\nskip: 2\nlimit: 3", "3|4|5"},
		{"limit 0", "range: 1..10\nlimit: 0", ""},
		{"takeWhile", "range: 1..10\ntakeWhile: it < 4", "1|2|3"},
		{"sort", "values: b; c; a\nsort", "a|b|c"},
		{"sort key", `values: {"n":1}; {"n":3}; {"n":2}` + "\nsort: it.n\nmap: it.n", "1|2|3"},
		{"reverse", "values: b; c; a\nsort\nreverse", "c|b|a"},
		{"count", "range: 1..5\ncount", "5"},
		{"count empty", "range: 1..5\nfilter: false\ncount", "0"},
		{"sum int", "range: 1..4\nsum", "10"},
		{"sum float", "values: 1; 0.5\nsum", "1.5"},
		{"sum expr", `values: {"n":2}; {"n":3}` + "\nsum: it.n", "5"},
		{"max", "values: 3; 1; 2\nmax", "3"},
		{"min key", `values: {"n":2}; {"n":1}` + "\nmin: it.n\nmap: it.n", "1"},
		{"min empty", "values: 1\nfilter: false\nmin", ""},
		{"collect", "range: 1..3\ncollect", "[1,2,3]"},
		{"join", "range: 1..3\njoin: -", "1-2-3"},
		{"join default", "range: 1..3\njoin", "1, 2, 3"},
		{"groupBy", "range: 1..5\ngroupBy: it % 2 == 0 ? 'even' : 'odd'", `{"even":[2,4],"odd":[1,3,5]}`},
		{"reduce", "range: 1..4\nreduce: ctx.acc * it", "24"},
		{"reduce one", "values: 7\nreduce: ctx.acc * it", "7"},
		{"reduce empty", "values: 1\nfilter: false\nreduce: ctx.acc + it", ""},
		{"discard", "range: 1..4\ndiscard", ""},
		{"first", "range: 1..1000000\nfirst: it > 5", "6"},
		{"anyMatch", "range: 1..1000000\nanyMatch: it == 3", "true"},
		{"allMatch", "range: 1..1000000\nallMatch: it < 3", "false"},
		{"noneMatch", "range: 1..3\nnoneMatch: it > 3", "true"},
		{"after terminal", "range: 1..4\ncount\nmap: it * 2", "8"},
		{"exec source", "exec: printf 'x\\ny'\nlines", "x|y"},
		{"exec line is not split", "values: abc\nset: k = 'v'\nexec: tr a-z A-Z; printf '%s' \"-$it-$k\"", "ABC-abc-v"},
		{"exec value line", "values: abc\nexec:\n    - tr a-z A-Z; printf '!'", "ABC!"},
		{"exec env", "range: 1..2\nexec: echo $((it * 2))", "2|4"},
		{"exec env is not code", "values: \"a'b; echo x\"\nexec: printf '%s' \"$it\"", "a'b; echo x"},
		{"join quoted", "range: 1..3\njoin: \" \"", "1 2 3"},
		{"split quoted", "values: \"a; b\"\nsplit: \"; \"", "a|b"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := run(t, ops.Registry(), c.src, nil)
			if err != nil {
				t.Fatal(err)
			}
			if got != c.want {
				t.Fatalf("got %q, want %q", got, c.want)
			}
		})
	}
}

func TestPrint(t *testing.T) {
	var printed bytes.Buffer
	src := "range: 1..3\nset: n = it * 10\nprint: \"item \" + str(it) + \" n=\" + str(ctx.n)\nprint\nfilter: it > 1"
	p, err := engine.New(ops.Registry(), op.Env{Stdout: &printed}).Load(src)
	if err != nil {
		t.Fatal(err)
	}
	s, _ := p.Stream(nil)
	items, err := stream.Collect(context.Background(), s)
	if err != nil {
		t.Fatal(err)
	}
	// print does not change the stream: values and ctx go on as they came
	var got []string
	for _, it := range items {
		n, _ := it.Vars.Get("n")
		got = append(got, eval.Text(it.Value)+"/"+eval.Text(n))
	}
	if strings.Join(got, "|") != "2/20|3/30" {
		t.Fatalf("stream changed: %v", got)
	}
	want := "item 1 n=10\n1\nitem 2 n=20\n2\nitem 3 n=30\n3\n"
	if printed.String() != want {
		t.Fatalf("printed %q, want %q", printed.String(), want)
	}
}

func TestBuildErrors(t *testing.T) {
	cases := map[string]string{
		"unknown command": "nope",
		"bad expression":  "range: 1..2\nmap: it +",
		"unknown name":    "range: 1..2\nmap: x",
		"missing expr":    "range: 1..2\nfilter",
		"too many args":   "range: 1..2\nmap: it\n    - it",
		"computed bound":  "defs: n=2\nrange: 1..ctx.n",
		"two exec lines":  "exec: echo a\n    - echo b",
		"arg not allowed": "range: 1..2\ncount: 3",
		"bad range":       "range: 1-3",
		"bad limit":       "range: 1..2\nlimit: -1",
		"unclosed quote":  "values: \"a",
		"bad print":       "values: 1\nprint: it +",
		"bad set":         "range: 1..2\nset: it",
		"bad sort":        "values: 1\nsort: it.n; up",
		"bad reduce":      "values: 1\nreduce",
	}
	for name, src := range cases {
		if _, err := run(t, ops.Registry(), src, nil); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

func TestRuntimeErrorsNameTheStep(t *testing.T) {
	_, err := run(t, ops.Registry(), "range: 1..2\nmap: it.x\ncount", nil)
	if err == nil || !strings.Contains(err.Error(), "line 2: map:") {
		t.Fatalf("got %v", err)
	}
	_, err = run(t, ops.Registry(), "exec: exit 3", nil)
	if err == nil || !strings.Contains(err.Error(), "exit status 3") {
		t.Fatalf("got %v", err)
	}
}

func TestSubChains(t *testing.T) {
	cases := []struct{ name, src, want string }{
		{"per item", "range: 1..3\n    map: 1..it\n    flatten\n    sum", "1|3|6"},
		{"sees outer ctx", "defs: k=10\nrange: 1..2\nset: base = it\n    map: it * ctx.base * ctx.k", "10|40"},
		{"continues outer chain", "range: 1..2\n    map: it * 10\nmap: it + 1", "11|21"},
		{"nested levels", "range: 1..2\n    range: 1..2\n        map: it * 10\n    sum", "30|30"},
		{"under a def call", "def: d\n    map: it\nvalues: 1\nd\n    map: it + 1", "2"},
	}
	for _, c := range cases {
		got, err := run(t, ops.Registry(), c.src, nil)
		if err != nil || got != c.want {
			t.Errorf("%s: got %q, %v; want %q", c.name, got, err, c.want)
		}
	}
}

func TestScopeBorders(t *testing.T) {
	cases := map[string]string{
		"sub-chain ctx stays inside": "values: 1\n    set: inner = 1\nmap: ctx.inner",
		"def cannot see caller ctx":  "defs: secret=s\ndef: sneaky\n    map: ctx.secret\nvalues: 1\nsneaky",
		"def ctx stays inside":       "def: d; p\n    set: local = 1\nvalues: 1\nd: p = 1\nmap: ctx.local",
	}
	for name, src := range cases {
		if _, err := run(t, ops.Registry(), src, nil); err == nil || !strings.Contains(err.Error(), "ctx has no") {
			t.Errorf("%s: expected a missing ctx error, got %v", name, err)
		}
	}
}

func TestDefs(t *testing.T) {
	src := `
defs: secret=s; n=2
def: inner; p
    set: local = 1
    map: ctx.p + str(it) + str(ctx.local)
map: 1..ctx.n
flatten
set: mine = it
inner: p = ctx.secret
map: it + str(ctx.mine)
`
	if got, err := run(t, ops.Registry(), src, nil); err != nil || got != "s111|s212" {
		t.Fatalf("got %q, %v", got, err)
	}
	if got, err := run(t, ops.Registry(), src, map[string]any{"n": 1, "secret": "o"}); err != nil || got != "o111" {
		t.Fatalf("overrides: got %q, %v", got, err)
	}
	if _, err := run(t, ops.Registry(), src, map[string]any{"undeclared": 1}); err == nil {
		t.Fatal("overriding an undeclared var must fail")
	}
}

func TestConstants(t *testing.T) {
	src := "defs:\n    home=$FSC_TEST_HOME\n    greeting=\"hi\\tthere\"\n    n=2\nvalues: 1\nmap: [ctx.home, ctx.greeting, ctx.n + 1]\ntojson"
	t.Setenv("FSC_TEST_HOME", "/home/x")
	got, err := run(t, ops.Registry(), src, nil)
	if want := `["/home/x","hi\tthere",3]`; err != nil || got != want {
		t.Fatalf("got %q, %v; want %q", got, err, want)
	}
	if got, err := run(t, ops.Registry(), src, map[string]any{"home": "/override"}); err != nil || !strings.Contains(got, "/override") {
		t.Fatalf("override: got %q, %v", got, err)
	}
	_, err = run(t, ops.Registry(), "defs: x=$FSC_TEST_UNSET_VARIABLE\nvalues: 1", nil)
	if err == nil || !strings.Contains(err.Error(), "FSC_TEST_UNSET_VARIABLE is not set") {
		t.Fatalf("unset env: got %v", err)
	}
}

func TestDefErrors(t *testing.T) {
	cases := map[string]string{
		"missing param": "def: c; a\n    count\nc",
		"unknown param": "def: c; a\n    count\nc: a = 1\n    - b = 2",
		"not a binding": "def: c; a\n    count\nc: 1",
		"cycle":         "def: a\n    b\ndef: b\n    a\na",
		"builtin name":  "def: map\n    count\ncount",
		"defined twice": "def: c\n    count\ndef: c\n    count\nc",
	}
	for name, src := range cases {
		if _, err := run(t, ops.Registry(), src, nil); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

// An extension is an op.Def registered next to the builtins.
func TestCustomCommand(t *testing.T) {
	reg := ops.Registry()
	reg.MustRegister(op.Def{
		Name: "repeat", Kind: op.Intermediate, Usage: "<word>", Doc: "emit each item once per letter of the word",
		Build: func(arg op.Arg, _ op.Env) (stream.Stage, error) {
			n := len(arg.Elements()[0])
			return stream.FlatMap(func(_ context.Context, it stream.Item) stream.Stream {
				items := make([]stream.Item, n)
				for i := range items {
					items[i] = it
				}
				return stream.Items(items...)
			}), nil
		},
	})
	got, err := run(t, reg, "values: a; b\nrepeat: xx\njoin: /", nil)
	if err != nil || got != "a/a/b/b" {
		t.Fatalf("got %v, %v", got, err)
	}
}

// A Nested command receives the steps indented below it as its body.
func TestNestedCommand(t *testing.T) {
	reg := ops.Registry()
	reg.MustRegister(op.Def{
		Name: "twice", Kind: op.Intermediate, Nested: true, Doc: "run the body twice per item",
		Build: func(arg op.Arg, _ op.Env) (stream.Stage, error) {
			body, err := arg.Compile()
			if err != nil {
				return nil, err
			}
			return stream.Each(func(in stream.Stream) stream.Stream {
				once := body(in)
				return func(ctx context.Context, yield func(stream.Item) bool) error {
					if err := once(ctx, yield); err != nil {
						return err
					}
					return once(ctx, yield)
				}
			}), nil
		},
	})
	got, err := run(t, reg, "values: 1; 2\ntwice\n    map: it * 10\nsum", nil)
	if err != nil || got != "60" {
		t.Fatalf("got %v, %v", got, err)
	}
	if _, err := run(t, reg, "values: 1\ntwice", nil); err == nil {
		t.Fatal("a nested command without body must fail")
	}
}
