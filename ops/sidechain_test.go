package ops_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/mrechtien/go-defops/engine"
	"github.com/mrechtien/go-defops/op"
	"github.com/mrechtien/go-defops/ops"
)

// TestSidechain checks what a sidechain binds, per item, and where the
// name is seen.
func TestSidechain(t *testing.T) {
	cases := []struct{ name, src, want string }{
		{"one value per item", "values: 1; 2\nsidechain: d\n    map: d * 10\nmap: [it, d]", "[1,10]|[2,20]"},
		{"it stays the item inside", "values: 3\nsidechain: d\n    map: 5\n    map: it + d\nmap: d", "8"},
		{"several values: once each", "values: \"a b\"\nsidechain: w\n    split\nmap: it + \"-\" + w", "a b-a|a b-b"},
		{"none: nil", "values: 1; 2\nsidechain: x\n    filter: false\nmap: [it, x]", "[1,null]|[2,null]"},
		{"an aggregation inside: one value", "values: 2; 3\nsidechain: s\n    map: [1, 2, 3]\n    flatten\n    map: s * it\n    sum\nmap: [it, s]", "[2,12]|[3,18]"},
		{"seen in a sub-chain", "values: 1\nsidechain: d\n    map: 7\nmap: it\n    map: d + it", "8"},
		{"kept by sort and filter", "values: 2; 1; 3\nsidechain: d\n    map: it * 10\nfilter: it < 3\nsort\nmap: d", "10|20"},
		{"kept through a declared operation", "ops:\n    f\n        map: it * 10\nvalues: 1\nsidechain: d\n    map: 2\nops.f\nmap: [it, d]", "[10,2]"},
		{"nested: the outer flow is a name", "values: 1\nsidechain: a\n    map: 2\n    sidechain: b\n        map: [it, a, b]\n    map: b\nmap: [it, a]", "[1,[1,2,2]]"},
		{"in a shell line", "values: {\"n\": \"x\"}\nsidechain: s\n    map: {\"k\": \"v\"}\n    exec: printf '%s' \"$it_n $s_k $s\"\nmap: s", `x v {"k":"v"}`},
		{"ctx stays inside", "set: ctx.n = 0\nvalues: 1\nsidechain: d\n    set: ctx.n = 9\n    map: ctx.n\nmap: [ctx.n, d]", "[0,9]"},
		{"stops early", "values: 1\nsidechain: d\n    values: 1; 2; 3\nlimit: 2\nmap: d", "1|2"},
		{"at the end of a level", "values: 1\nsidechain: d\n    map: 2", "1"},
		{"in a param", "values: 1\nsidechain: d\n    map: 2\nassert: predicate = d == 2; message = \"d is {{d}}\"\nmap: d", "2"},
		{"in a declared operation's param", "ops:\n    f: m\n        map: m\nvalues: 1\nsidechain: d\n    map: 2\nops.f: m = d * 10", "20"},
		{"in a param's default, worked out by the caller", "ops:\n    f: m = d + 1\n        map: m\nvalues: 1\nsidechain: d\n    map: 2\nops.f", "3"},
		{"in an operation line in a param", "ops:\n    f: m\n        map: m\nvalues: 1\nsidechain: d\n    map: 2\nops.f: m = map: d + it", "3"},
		{"in a param inside the sidechain", "values: 1\nsidechain: d\n    map: 2\n    assert: predicate = d == 2; message = \"d\"\nmap: d", "2"},
	}
	for _, c := range cases {
		got, err := run(t, ops.Registry(), c.src, nil)
		if err != nil || got != c.want {
			t.Errorf("%s: got %q, %v; want %q", c.name, got, err, c.want)
		}
	}

	errs := map[string]string{
		"no name":                             "values: 1\nsidechain\n    map: 1",
		"no body":                             "values: 1\nsidechain: d\nmap: d",
		"reserved":                            "values: 1\nsidechain: len\n    map: 1",
		"it":                                  "values: 1\nsidechain: it\n    map: 1",
		"twice":                               "values: 1\nsidechain: d\n    map: 1\nsidechain: d\n    map: 2",
		"a param's":                           "ops:\n    f: d\n        sidechain: d\n            map: 1\nvalues: 1\nops.f: d = 1",
		"an environment var":                  "values: 1\nsidechain: HOME\n    map: 1",
		"not before it":                       "values: 1\nmap: d\nsidechain: d\n    map: 1",
		"not out of its level":                "values: 1\nmap: it\n    sidechain: d\n        map: 2\nmap: d",
		"ended by an aggregation":             "values: 1; 2\nsidechain: d\n    map: d\ncount\nmap: d",
		"not in a declared body":              "ops:\n    f\n        map: d\nvalues: 1\nsidechain: d\n    map: 2\nops.f",
		"not in a param after an aggregation": "values: 1\nsidechain: d\n    map: 2\ncount\nassert: predicate = d > 0; message = \"m\"",
	}
	want := map[string]string{
		"no name":                             "expects a name",
		"no body":                             "expects steps indented below it",
		"reserved":                            `"len" is reserved`,
		"it":                                  `"it" is reserved`,
		"twice":                               "d is known here already",
		"a param's":                           "d is known here already",
		"an environment var":                  "HOME is an environment variable",
		"not before it":                       `unknown name "d"`,
		"not out of its level":                `unknown name "d"`,
		"ended by an aggregation":             `unknown name "d"`,
		"not in a declared body":              `unknown name "d"`,
		"not in a param after an aggregation": `unknown name "d"`,
	}
	for name, src := range errs {
		_, err := run(t, ops.Registry(), src, nil)
		if err == nil || !strings.Contains(err.Error(), want[name]) {
			t.Errorf("%s: got %v, want %q", name, err, want[name])
		}
	}
}

// TestSidechainNotes checks that a sidechain that may give several values
// per item is noted, and only such a one.
func TestSidechainNotes(t *testing.T) {
	cases := map[string]string{
		"values: \"a b\"\nsidechain: w\n    split\nmap: w":                           "line 2: sidechain w may give several values per item, and the item goes on once for each: split (line 3)",
		"values: \"a\"\nsidechain: w\n    split\n    count\nmap: w":                  "",
		"values: \"a\"\nsidechain: w\n    map: it\n    filter: true\nmap: w":         "",
		"values: \"a\"\nsidechain: w\n    map: it\n        lines\nmap: w":            "sidechain w may give several values per item, and the item goes on once for each: lines (line 4)",
		"ops:\n    f\n        flatten\nvalues: [1]\nsidechain: w\n    ops.f\nmap: w": "sidechain w may give several values per item, and the item goes on once for each: flatten (line 3)",
		"values: 1\nsidechain: w\n    values: 1; 2\nmap: w":                          "values (line 3)",
		"values: 1\nsidechain: w\n    values: 1\nmap: w":                             "",
	}
	for src, want := range cases {
		p, err := engine.New(ops.Registry(), op.Env{Stdout: &bytes.Buffer{}, Stderr: &bytes.Buffer{}}).Load(src)
		if err != nil {
			t.Fatalf("%q: %v", src, err)
		}
		var got []string
		for _, n := range p.Notes {
			got = append(got, n.String())
		}
		switch {
		case want == "" && len(got) > 0:
			t.Errorf("%q: unexpected notes %q", src, got)
		case want != "" && (len(got) != 1 || !strings.Contains(got[0], want)):
			t.Errorf("%q: notes %q, want one with %q", src, got, want)
		}
	}
}
