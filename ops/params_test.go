package ops_test

import (
	"strings"
	"testing"

	"github.com/mrechtien/go-definition-operation-stream/ops"
)

func TestOpsParams(t *testing.T) {
	const decl = "ops:\n    wrap: s; pre = \"<\"; post = def.close\n        map: pre + s + post\ndef:\n    close=\">\"\n"
	cases := []struct{ name, src, want string }{
		{"defaults", decl + "values: 1\nops.wrap: s = \"a\"", "<a>"},
		{"inline list", decl + "values: 1\nops.wrap: s = \"a\"; pre = \"[\"; post = \"]\"", "[a]"},
		{"value lines", decl + "values: 1\nops.wrap:\n    - s = \"a\"\n    - post = \"!\"", "<a!"},
		{"operation line", decl + "values: 1\nops.wrap: s = exec: echo hi", "<hi>"},
		{"operation line keeps its ;", "ops:\n    show: l; n = 0\n        map: [l, n]\nvalues: 1\nops.show: l = values: \"x\"; \"y\"; n = 2\ntojson", `[["x","y"],2]`},
		{"an operation line sees the item", decl + "values: 5\nops.wrap: s = map: str(it * 10)", "<50>"},
		{"template", decl + "values: 5\nops.wrap: s = \"n={{it}}\"", "<n=5>"},
		{"a default reads the caller", "ops:\n    get: key = it.k\n        map: key\nvalues: {\"k\": 3}\nops.get", "3"},
	}
	for _, c := range cases {
		got, err := run(t, ops.Registry(), c.src, nil)
		if err != nil || got != c.want {
			t.Errorf("%s: got %q, %v; want %q", c.name, got, err, c.want)
		}
	}
	errs := map[string]string{
		"missing":       decl + "values: 1\nops.wrap: pre = \"x\"",
		"unknown":       decl + "values: 1\nops.wrap: s = 1; nope = 2",
		"twice":         decl + "values: 1\nops.wrap: s = 1; s = 2",
		"not a param":   decl + "values: 1\nops.wrap: \"a\"",
		"bad op line":   decl + "values: 1\nops.wrap: s = nosuch: x",
		"no value":      decl + "values: 1\nops.wrap: s = filter: false",
		"empty default": "ops:\n    w: a =\n        map: 1\nvalues: 1",
	}
	want := map[string]string{
		"missing":       "missing param s = <value> (params: s; pre = \"<\"; post = def.close)",
		"unknown":       `op wrap has no param "nope"`,
		"twice":         "param s is given twice",
		"not a param":   `expected <param> = <value>, got "\"a\""`,
		"bad op line":   `param s: "nosuch" is not an operation`,
		"no value":      "param s: filter gave no value",
		"empty default": "param a: the default value is missing after =",
	}
	for name, src := range errs {
		_, err := run(t, ops.Registry(), src, nil)
		if err == nil || !strings.Contains(err.Error(), want[name]) {
			t.Errorf("%s: got %v, want %q", name, err, want[name])
		}
	}
}

// TestParamsByName checks that a declared operation's body reads its params
// by their bare names, read-only, and that they stay in that body.
func TestParamsByName(t *testing.T) {
	cases := []struct{ name, src, want string }{
		{"in a sub-chain", "ops:\n    f: p\n        values: 1\n            map: p + it\nvalues: 0\nops.f: p = 10", "11"},
		{"in a template", "ops:\n    f: p\n        map: \"p={{p}}\"\nvalues: 0\nops.f: p = 3", "p=3"},
		{"in set and print", "ops:\n    f: p\n        set: ctx.x = p * 2\n        map: ctx.x\nvalues: 0\nops.f: p = 3", "6"},
		{"as a position", "ops:\n    f: i\n        set: ctx.l = [1, 2, 3]\n            - ctx.l[i] = 0\n        map: ctx.l\nvalues: 0\nops.f: i = 1\ntojson", "[1,0,3]"},
		{"passed on to another", "ops:\n    inner: x\n        map: x * 2\n    outer: p\n        ops.inner: x = p + 1\nvalues: 0\nops.outer: p = 4", "10"},
		{"in a shell line", "ops:\n    f: p\n        set: ctx.c = \"c\"\n        exec: printf '%s' \"$p-$ctx_c-$it\"\nvalues: \"i\"\nops.f: p = \"x\"", "x-c-i"},
		{"ctx starts empty", "ops:\n    f: p\n        map: ctx\nvalues: 0\nset: ctx.outer = 1\nops.f: p = 1\ntojson", "{}"},
	}
	for _, c := range cases {
		got, err := run(t, ops.Registry(), c.src, nil)
		if err != nil || got != c.want {
			t.Errorf("%s: got %q, %v; want %q", c.name, got, err, c.want)
		}
	}
	errs := map[string]string{
		"not in the chain":        "values: 1\nmap: p",
		"not in another body":     "ops:\n    inner\n        map: p\n    outer: p\n        ops.inner\nvalues: 0\nops.outer: p = 1",
		"read-only":               "ops:\n    f: p\n        set: p = 1\nvalues: 0\nops.f: p = 1",
		"a function name":         "ops:\n    f: len\n        map: 1\nvalues: 0",
		"a word of expressions":   "ops:\n    f: not\n        map: 1\nvalues: 0",
		"a shell prefix":          "ops:\n    f: ctx_x\n        map: 1\nvalues: 0",
		"ctx.<param> hints":       "ops:\n    f: p\n        map: ctx.p\nvalues: 0\nops.f: p = 1",
		"unknown names list them": "ops:\n    f: p; q\n        map: r\nvalues: 0\nops.f: p = 1; q = 2",
	}
	want := map[string]string{
		"not in the chain":        `unknown name "p": use it, ctx.<name> or def.<name>`,
		"not in another body":     `unknown name "p": use it, ctx.<name> or def.<name>`,
		"read-only":               "p is a param, read-only",
		"a function name":         `"len" is reserved`,
		"a word of expressions":   `"not" is reserved`,
		"a shell prefix":          `"ctx_x" starts with ctx_`,
		"ctx.<param> hints":       "p is a param: read it by name, p",
		"unknown names list them": `unknown name "r": use it, ctx.<name>, def.<name> or a name known here (p, q)`,
	}
	for name, src := range errs {
		_, err := run(t, ops.Registry(), src, nil)
		if err == nil || !strings.Contains(err.Error(), want[name]) {
			t.Errorf("%s: got %v, want %q", name, err, want[name])
		}
	}
}

func TestExpressionConstants(t *testing.T) {
	src := "def:\n    host=\"example.com\"\n    port=8080\n    url=\"https://{{def.host}}:{{def.port}}/api\"\n    next=def.port + 1\n    both=[def.host, def.next]\nvalues: 1\nmap: [def.url, def.next, def.both]\ntojson"
	got, err := run(t, ops.Registry(), src, nil)
	want := `["https://example.com:8080/api",8081,["example.com",8081]]`
	if err != nil || got != want {
		t.Errorf("got %q, %v; want %q", got, err, want)
	}
	got, err = run(t, ops.Registry(), src, map[string]any{"port": 1})
	if err != nil || !strings.Contains(got, "example.com:1/api") {
		t.Errorf("an expression sees the overrides above it: %q, %v", got, err)
	}
	_, err = run(t, ops.Registry(), "def:\n    a=def.b\n    b=1\nvalues: 1", nil)
	if err == nil {
		t.Error("an expression reads only the constants above it")
	}
}
