package ops_test

import (
	"strings"
	"testing"

	"github.com/mrechtien/go-definition-operation-stream/ops"
)

func TestMergeAndConcat(t *testing.T) {
	cases := []struct{ name, src, want string }{
		{"merge at the start", "merge: {a: 1, b: 1}; {b: 2}\ntoJSON", `{"a":1,"b":2}`},
		{"merge the item", "values: {\"a\": 1}\nmerge: it; {seen: true}\ntoJSON", `{"a":1,"seen":true}`},
		{"merge value lines", "merge:\n    - {a: 1}\n    - {a: \"x; y\"}\ntoJSON", `{"a":"x; y"}`},
		{"merge skips nil", "merge: {a: 1}; nil\ntoJSON", `{"a":1}`},
		{"merge constants", "def:\n    base={\"x\": 1}\nmerge: def.base; {y: 2}\ntoJSON", `{"x":1,"y":2}`},
		{"concat at the start", "concat: [1]; [2, 3]; 4..5\ntoJSON", `[1,2,3,4,5]`},
		{"concat the item first", "values: [1]\nconcat: it; [0]\ntoJSON", `[1,0]`},
		{"the item only if written", "values: {\"a\": 1}\nmerge: {b: 2}\ntoJSON", `{"b":2}`},
		{"in a param", "ops:\n    show: m\n        map: m\nvalues: 1\nops.show: m = merge: {a: 1}; {b: it}\ntoJSON", `{"a":1,"b":1}`},
		{"in a constant", "def:\n    l=concat: [1]; [2]\nvalues: 1\nmap: def.l\ntoJSON", `[1,2]`},
	}
	for _, c := range cases {
		got, err := run(t, ops.Registry(), c.src, nil)
		if err != nil || got != c.want {
			t.Errorf("%s: got %q, %v; want %q", c.name, got, err, c.want)
		}
	}
	for src, msg := range map[string]string{
		"values: 1\nmerge: it; {a: 1}":            "merges maps, got the number 1",
		"concat: [1]; {a: 1}":                     "joins lists, got a map",
		"range: 1..2\nparallel: lanes = 2\nmerge": "a parallel block ends with gather",
		"concat:":         "expects one or more list expressions",
		"merge: {a: \"x}": "unclosed",
	} {
		_, err := run(t, ops.Registry(), src, nil)
		if err == nil || !strings.Contains(err.Error(), msg) {
			t.Errorf("%q: got %v, want %q", src, err, msg)
		}
	}
}
