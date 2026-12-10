package eval

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/mrechtien/go-definition-operation-stream/stream"
)

func TestExprSeesItAndCtx(t *testing.T) {
	ctx := WithCtx(context.Background(), NewContext(map[string]any{"a": 1, "b": 2}))
	got, err := MustCompile("it + ctx.a + ctx.b").Eval(ctx, stream.Of(100))
	if err != nil || got != 103 {
		t.Fatalf("got %v, %v; want 103", got, err)
	}
	got, err = MustCompile("ctx.acc + ctx.a").EvalWith(ctx, stream.Of(0), map[string]any{"acc": 10})
	if err != nil || got != 11 {
		t.Fatalf("EvalWith: got %v, %v; want 11", got, err)
	}
	if _, ok := CtxOf(ctx).Get("acc"); ok {
		t.Fatal("EvalWith changed ctx")
	}
}

func TestOnlyItAndCtxAreNames(t *testing.T) {
	_, err := Compile("it + other")
	if err == nil || !strings.Contains(err.Error(), `unknown name "other"`) {
		t.Fatalf("got %v", err)
	}
}

func TestMissingCtxEntryIsAnError(t *testing.T) {
	_, err := MustCompile("ctx.missing").Eval(context.Background(), stream.Of(1))
	if err == nil || !strings.Contains(err.Error(), `ctx has no "missing"`) {
		t.Fatalf("got %v", err)
	}
	got, err := MustCompile("ctx?.missing ?? 'default'").Eval(context.Background(), stream.Of(1))
	if err != nil || got != "default" {
		t.Fatalf("optional access: got %v, %v", got, err)
	}
}

func TestFunctionsAndLetAreNotNames(t *testing.T) {
	got, err := MustCompile(`let x = upper(it); str(len(x)) + x`).Eval(context.Background(), stream.Of("ab"))
	if err != nil || got != "2AB" {
		t.Fatalf("got %v, %v", got, err)
	}
}

func TestContextCopies(t *testing.T) {
	c := NewContext(map[string]any{"a": 1})
	view := c.Map()
	cp := c.Copy()
	c.Set("a", 2)
	cp.Set("b", 3)
	if view["a"] != 1 {
		t.Error("a view changed after Set")
	}
	if v, _ := cp.Get("a"); v != 1 {
		t.Errorf("copy sees a = %v, want 1", v)
	}
	if _, ok := c.Get("b"); ok {
		t.Error("a Set on the copy reached the original")
	}
	if got := CtxOf(context.Background()); got.Len() != 0 {
		t.Error("no ctx must read as empty")
	}
}

func TestText(t *testing.T) {
	cases := map[string]any{"": nil, "a": "a", "7": 7.0, "1.5": 1.5, "true": true, `["a",1]`: []any{"a", 1}}
	for want, in := range cases {
		if got := Text(in); got != want {
			t.Errorf("Text(%#v) = %q, want %q", in, got, want)
		}
	}
	if got := Unquote(`"a\tb"`); got != "a\tb" {
		t.Errorf("Unquote: got %q", got)
	}
	if got := Unquote(`a "b"`); got != `a "b"` {
		t.Errorf("Unquote must keep unquoted text: got %q", got)
	}
}

func TestParseLiteral(t *testing.T) {
	cases := map[string]any{
		"42": 42, "-1": -1, "1.5": 1.5, "2e3": 2000.0, "007": 7, "true": true, "false": false,
		`"a; \"b\"\n"`: "a; \"b\"\n", `"7"`: "7", ` "padded" `: "padded",
		`[1,"a"]`: []any{1.0, "a"}, `{"k":1}`: map[string]any{"k": 1.0}, "[1,]": []any{1.0},
	}
	for in, want := range cases {
		if got, err := ParseLiteral(in); err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("ParseLiteral(%q) = %#v, %v; want %#v", in, got, err, want)
		}
	}
	for _, in := range []string{"abc", "inf", "1..3", `"open`, "{not json", "1,234.5", "+1", "nil", ""} {
		if got, err := ParseLiteral(in); err == nil {
			t.Errorf("ParseLiteral(%q) = %#v, want an error", in, got)
		}
	}
}

func TestFromText(t *testing.T) {
	cases := []struct {
		like any
		text string
		want any
	}{
		{"", "1.10", "1.10"},
		{"", `a "b"`, `a "b"`},
		{0, "8080", 8080},
		{1.5, "2", 2},
		{false, "true", true},
		{[]any{}, "[1]", []any{1.0}},
		{nil, "7", 7},
	}
	for _, c := range cases {
		if got, err := FromText(c.like, c.text); err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("FromText(%#v, %q) = %#v, %v; want %#v", c.like, c.text, got, err, c.want)
		}
	}
	for _, c := range []struct {
		like any
		text string
	}{{0, "abc"}, {0, `"8080"`}, {true, "1"}, {nil, "abc"}} {
		if got, err := FromText(c.like, c.text); err == nil {
			t.Errorf("FromText(%#v, %q) = %#v, want an error", c.like, c.text, got)
		}
	}
}

func TestParseBinding(t *testing.T) {
	b, err := ParseBinding(" total = it == 1 ")
	if err != nil || b.Name != "total" || b.Expr.String() != "it == 1" {
		t.Fatalf("got %+v, %v", b, err)
	}
	for _, bad := range []string{"no equals", "a == b", "1x = 2", "x = "} {
		if _, err := ParseBinding(bad); err == nil {
			t.Errorf("%q: expected an error", bad)
		}
	}
}

func TestCompileFormat(t *testing.T) {
	it := stream.Item{Value: map[string]any{"name": "ada", "tags": []any{"x", "y"}, "n": 3}}
	for args, want := range map[string]string{
		`"plain"`: "plain",
		`"%s has %d tags", it.name, len(it.tags)`: "ada has 2 tags",
		`"%v", it.tags`:                         `["x","y"]`,
		`"%05.1f|%-4s|%x", 3.14159, "ab", 255`:  "003.1|ab  |ff",
		`"100%% %s", "sure"`:                    "100% sure",
		`"a" + "b"`:                             "ab",
		`"%s|%v|%q", 1, 2.5, 3`:                 `1|2.5|"3"`,
		`"%s", it`:                              `{"n":3,"name":"ada","tags":["x","y"]}`,
		`"[%-5s|%5s]", it.n, true`:              "[3    | true]",
		`"%d|%03d|%.2f|%t", it.n, 7, 1.5, true`: "3|007|1.50|true",
		`"%d", "x"`:                             "%!d(string=x)",
	} {
		e, err := CompileFormat(args)
		if err != nil {
			t.Errorf("%s: %v", args, err)
			continue
		}
		if got, err := e.Eval(context.Background(), it); err != nil || got != want {
			t.Errorf("%s: got %q, %v; want %q", args, got, err, want)
		}
	}
	for args, want := range map[string]string{
		`it.name`:           `expected a "format" string first`,
		`"%s" + it.name, 1`: `the format must be a "string literal"`,
		`"%d", it +`:        `expected "format", <expr>, ...`,
		`"%s", nope`:        `unknown name "nope"`,
	} {
		if _, err := CompileFormat(args); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v, want %q", args, err, want)
		}
	}
	// sprintf is a function in every expression, too
	e := MustCompile(`sprintf("%03d", it)`)
	if got, _ := e.Eval(context.Background(), stream.Item{Value: 7}); got != "007" {
		t.Errorf("sprintf: %q", got)
	}
}

func TestParseAssignment(t *testing.T) {
	for src, name := range map[string]string{
		"ctx.total = it":      "total",
		"ctx.short = it == 1": "short",
		"ctx.a = ctx.b ?? 0":  "a",
		"ctx.l += it":         "l",
		"ctx.m[it.id] = it":   "m",
		"ctx.a.b[0] = 1":      "a",
		`ctx["x"] = 1`:        "x",
		"ctx.f = it >= 1":     "f",
		`ctx.s = "a=b"`:       "s",
		"ctx.m[it == 1] = 1":  "m",
	} {
		a, err := ParseAssignment(src)
		if err != nil || a.Name != name {
			t.Errorf("%q: got %+v, %v", src, a, err)
		}
	}
	for src, want := range map[string]string{
		"it = 1":         "it is read-only; use map",
		"id = 1":         "write ctx.id: a ctx name is always written ctx.<name>",
		"l += it":        "write ctx.l: a ctx name",
		"m[it] = 1":      "write ctx.m[it]",
		"it.x = 1":       "it is read-only; use map",
		"ctx.it = 1":     "it is the item and read-only",
		"ctx = 1":        "ctx is the whole context",
		"ctx?.a = 1":     "?. reads a value that may be missing",
		"ctx.a?.b = 1":   "?. reads a value that may be missing",
		"ctx.f() = 1":    "a call gives a value",
		"ctx.l[1:2] = 1": "a slice cannot be set",
		"ctx.m[x] = 1":   `unknown name "x"`,
		"ctx.a":          "expected ctx.<name> = <expr>",
		"ctx.a == 1":     "expected ctx.<name> = <expr>",
		"= 1":            "the target is missing",
		"1 = 1":          `cannot set "1"`,
	} {
		if _, err := ParseAssignment(src); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: got %v, want %q", src, err, want)
		}
	}
}

func TestApplyAssignment(t *testing.T) {
	start := map[string]any{
		"l": []int{1, 2},
		"m": map[string]any{"a": []any{1}},
		"n": 1,
		"f": 1.5,
		"s": "x",
	}
	cases := []struct {
		set, read, want string
	}{
		{"ctx.l += 3", "ctx.l", "[1,2,3]"},
		{"ctx.l += [3]", "ctx.l", "[1,2,[3]]"},
		{"ctx.l[-1] = 9", "ctx.l", "[1,9]"},
		{"ctx.l[1.0] += 5", "ctx.l", "[1,7]"},
		{"ctx.n += 2", "ctx.n", "3"},
		{"ctx.n += 0.5", "ctx.n", "1.5"},
		{"ctx.f += 1", "ctx.f", "2.5"},
		{"ctx.s += 'y'", "ctx.s", "xy"},
		{"ctx.m.b = 2", "ctx.m", `{"a":[1],"b":2}`},
		{"ctx.m['a'][0] = 'z'", "ctx.m", `{"a":["z"]}`},
		{"ctx.m.a += it", "ctx.m.a", "[1,7]"},
		{"ctx.new = []", "ctx.new", "[]"},
		{"ctx.new = {}", "ctx.new", "{}"},
	}
	for _, c := range cases {
		ctx := WithCtx(context.Background(), NewContext(start))
		before := Text(start)
		if err := mustParse(t, c.set).Apply(ctx, stream.Of(7)); err != nil {
			t.Errorf("%s: %v", c.set, err)
			continue
		}
		if got, err := MustCompile(c.read).Eval(ctx, stream.Of(7)); err != nil || Text(got) != c.want {
			t.Errorf("%s: %s = %s, %v; want %s", c.set, c.read, Text(got), err, c.want)
		}
		if Text(start) != before {
			t.Errorf("%s changed a value in place: %s", c.set, Text(start))
		}
	}
	for set, want := range map[string]string{
		"ctx.x += 1":     "ctx.x does not exist yet",
		"ctx.x[0] = 1":   `ctx has no "x"`,
		"ctx.l[5] = 1":   "ctx.l: position 5 is out of range (len 2)",
		"ctx.l[-3] = 1":  "position -3 is out of range",
		"ctx.l.a = 1":    "ctx.l is a list: use a position [n]",
		"ctx.l[0.5] = 1": "ctx.l is a list: use a position [n]",
		"ctx.m[1] = 1":   "ctx.m is a map: its keys are strings",
		"ctx.m.b += 1":   `ctx.m has no key "b"`,
		"ctx.m.b.c = 1":  `ctx.m has no key "b"`,
		"ctx.n.a = 1":    "ctx.n is a number, not a list or map",
		"ctx.s += 1":     "ctx.s is a string: += adds a string",
		"ctx.n += 'a'":   "ctx.n is a number: += adds a number",
		"ctx.m += 1":     "ctx.m is a map: += adds to a list, number or string",
	} {
		ctx := WithCtx(context.Background(), NewContext(start))
		if err := mustParse(t, set).Apply(ctx, stream.Of(7)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v, want %q", set, err, want)
		}
	}
}

func mustParse(t *testing.T, src string) *Assignment {
	t.Helper()
	a, err := ParseAssignment(src)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestCompilePrint(t *testing.T) {
	ctx := WithCtx(context.Background(), NewContext(map[string]any{"m": map[string]any{"a": []any{1, "x"}}}))
	it := stream.Item{Value: 7}
	for args, want := range map[string]string{
		"ctx.m":                `{"a":[1,"x"]}`,
		"ctx":                  `{"m":{"a":[1,"x"]}}`,
		"it * 2":               "14",
		`"n=" + str(it)`:       "n=7",
		`"plain"`:              "plain",
		`"%03d|%s", it, ctx.m`: `007|{"a":[1,"x"]}`,
	} {
		e, err := CompilePrint(args)
		if err != nil {
			t.Errorf("%s: %v", args, err)
			continue
		}
		v, err := e.Eval(ctx, it)
		if got := Text(v); err != nil || got != want {
			t.Errorf("%s: got %q, %v; want %q", args, got, err, want)
		}
	}
	for args, want := range map[string]string{
		"it +":         "invalid expression",
		"it, ctx":      `expected a "format" string first`,
		`it, "%d"`:     `expected a "format" string first`,
		`"%d" + "", 1`: "", // a constant format is fine
	} {
		_, err := CompilePrint(args)
		if want == "" {
			if err != nil {
				t.Errorf("%s: %v", args, err)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v, want %q", args, err, want)
		}
	}
}

func TestCompilePredicate(t *testing.T) {
	e, err := CompilePredicate("# > it && # <= p", "p")
	if err != nil {
		t.Fatal(err)
	}
	ctx := WithParams(context.Background(), map[string]any{"p": 10})
	for x, want := range map[int]bool{3: false, 5: true, 10: true, 11: false} {
		got, err := e.EvalOn(ctx, stream.Of(3), x)
		if err != nil || got != want {
			t.Errorf("%d: got %v, %v; want %v", x, got, err, want)
		}
	}
	if e.String() != "# > it && # <= p" {
		t.Errorf("the source as written: %q", e.String())
	}
	_, err = CompilePredicate("# > nope")
	if err == nil || strings.Contains(err.Error(), "map(") || !strings.Contains(err.Error(), `"# > nope": unknown name "nope"`) {
		t.Errorf("errors show the source as written: %v", err)
	}
}

func TestJSONTrailingCommas(t *testing.T) {
	v, err := JSON("{\n  \"a\": [1, 2,],\n  \"b,\": \",]\",\n}")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"a": []any{1.0, 2.0}, "b,": ",]"}
	if !reflect.DeepEqual(v, want) {
		t.Errorf("got %v", v)
	}
	if _, err := JSON("[1,,]"); err == nil {
		t.Error("only a comma before ] or } is dropped")
	}
}

func TestMergeAndConcat(t *testing.T) {
	cases := map[string]string{
		`merge({a: 1, b: 1}, {b: 2})`: `{"a":1,"b":2}`,
		`merge(it, {seen: true})`:     `{"seen":true,"x":1}`,
		`merge({a: 1}, nil)`:          `{"a":1}`,
		`merge({a: 1})`:               `{"a":1}`,
		`concat([1], [2, 3], 4..5)`:   `[1,2,3,4,5]`,
		`concat([1], nil)`:            `[1]`,
	}
	for src, want := range cases {
		e, err := Compile(src)
		if err != nil {
			t.Fatalf("%s: %v", src, err)
		}
		v, err := e.Eval(WithCtx(context.Background(), NewContext(nil)), stream.Item{Value: map[string]any{"x": 1}})
		if err != nil || Text(v) != want {
			t.Errorf("%s: got %s, %v; want %s", src, Text(v), err, want)
		}
	}
	for src, msg := range map[string]string{`merge({a: 1}, 1)`: "merges maps, got the number 1", `concat([1], {a: 1})`: "joins lists, got a map"} {
		e, err := Compile(src)
		if err == nil {
			_, err = e.Eval(WithCtx(context.Background(), NewContext(nil)), stream.Item{})
		}
		if err == nil || !strings.Contains(err.Error(), msg) {
			t.Errorf("%s: got %v, want %q", src, err, msg)
		}
	}
}
