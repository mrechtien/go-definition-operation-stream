package ops_test

import (
	"strings"
	"testing"

	"github.com/mrechtien/fluent-shell-commands/ops"
)

func TestOpsParams(t *testing.T) {
	const decl = "ops:\n    wrap: s; pre = \"<\"; post = def.close\n        map: ctx.pre + ctx.s + ctx.post\ndef:\n    close=\">\"\n"
	cases := []struct{ name, src, want string }{
		{"defaults", decl + "values: 1\nops.wrap: s = \"a\"", "<a>"},
		{"inline list", decl + "values: 1\nops.wrap: s = \"a\"; pre = \"[\"; post = \"]\"", "[a]"},
		{"value lines", decl + "values: 1\nops.wrap:\n    - s = \"a\"\n    - post = \"!\"", "<a!"},
		{"operation line", decl + "values: 1\nops.wrap: s = exec: echo hi", "<hi>"},
		{"operation line keeps its ;", "ops:\n    show: l; n = 0\n        map: [ctx.l, ctx.n]\nvalues: 1\nops.show: l = values: \"x\"; \"y\"; n = 2\ntojson", `[["x","y"],2]`},
		{"an operation line sees the item", decl + "values: 5\nops.wrap: s = map: str(it * 10)", "<50>"},
		{"template", decl + "values: 5\nops.wrap: s = \"n={{it}}\"", "<n=5>"},
		{"a default reads the caller", "ops:\n    get: key = it.k\n        map: ctx.key\nvalues: {\"k\": 3}\nops.get", "3"},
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
