package ops_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/mrechtien/go-definition-operation-stream/engine"
	"github.com/mrechtien/go-definition-operation-stream/eval"
	"github.com/mrechtien/go-definition-operation-stream/op"
	"github.com/mrechtien/go-definition-operation-stream/ops"
	"github.com/mrechtien/go-definition-operation-stream/stream"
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
		{"range of constants", "def:\n    n=3\n    step=2\nrange: 1..def.n..def.step", "1|3"},
		{"constants in values", "def:\n    l=[1, 2]\n    s=\"x\"\nvalues: def.l; def.s; 3", "[1,2]|x|3"},
		{"limit by a constant", "def:\n    n=2\nrange: 1..10\nlimit: def.n", "1|2"},
		{"skip and last by constants", "def:\n    n=2\nrange: 1..6\nskip: def.n\nlast: def.n", "5|6"},
		{"separator constant", "def:\n    sep=\" + \"\nrange: 1..3\njoin: def.sep", "1 + 2 + 3"},
		{"split by a constant", "def:\n    sep=\",\"\nvalues: \"a,b\"\nsplit: def.sep", "a|b"},
		{"constants in a sub-chain", "def:\n    n=2\nrange: 1..2\n    range: 1..def.n\n    sum", "3|3"},
		{"computed range", "def:\n    n=2\nmap: 1..def.n + 1\nflatten", "1|2|3"},
		{"values", `values: "a"; 1; {"k":"v"}`, `a|1|{"k":"v"}`},
		{"values long form", "values:\n    - \"x; y\"\n    - 2.5", "x; y|2.5"},
		{"a block value is text", "values:\n    - '''\n        a \"b\"\n        '''", "a \"b\""},
		{"values quoted", `values: "a; b"; "line\n2"; "7"`, "a; b|line\n2|7"},
		{"one value as a block", "range: 1..4\nfilter: '''\n    it % 2 == 0\n    '''", "2|4"},
		{"exec block", "range: 1..2\nexec: '''\n    n=$it\n    echo $((n * 3))\n    '''", "3|6"},
		{"map filter", "range: 1..6\nfilter: it % 2 == 0\nmap: it * 10", "20|40|60"},
		{"map with colon", "values: \"a\"\nmap: {k: it}\ntoJSON", `{"k":"a"}`},
		{"set", "range: 1..2\nset: ctx.n = it\n    - ctx.tag = 'x'\nmap: ctx.tag + str(ctx.n)", "x1|x2"},
		{"set ctx.name", "range: 1..2\nset: ctx.n = it * 10\n    - ctx.tag = 'x'\nmap: ctx.tag + str(ctx.n)", "x10|x20"},
		{"set replaces a value", "values: 1\nset: ctx.n = 1\nset: ctx.n = ctx.n + 1\nmap: ctx.n", "2"},
		{"set lines run in order", "values: 1\nset: ctx.a = 5\n    - ctx.b = ctx.a + it\nmap: ctx.b", "6"},
		{"ctx is shared by the items", "range: 1..3\nset: ctx.sum = (ctx?.sum ?? 0) + it\nmap: ctx.sum", "1|3|6"},
		{"append to a list", "set: ctx.seen = []\nrange: 1..3\nset: ctx.seen += it\nmap: ctx.seen\ntoJSON", "[1]|[1,2]|[1,2,3]"},
		{"count per key", "set: ctx.n = {}\nvalues: \"a\"; \"b\"; \"a\"\nset: ctx.n[it] = (ctx.n[it] ?? 0) + 1\ncount\nmap: ctx.n\ntoJSON", `{"a":2,"b":1}`},
		{"set by position", "set: ctx.l = [1, 2, 3]\n    - ctx.l[-1] = 9\n    - ctx.l[0] += 10\nmap: ctx.l\ntoJSON", "[11,2,9]"},
		{"set a path", "set: ctx.u = {\"a\": {\"b\": [1]}}\n    - ctx.u.a.b += 2\n    - ctx.u.a.c = 'x'\nmap: ctx.u\ntoJSON", `{"a":{"b":[1,2],"c":"x"}}`},
		{"set does not change the item", "values: {\"a\": 1}\nfromJSON\nset: ctx.m = it\n    - ctx.m.a = 2\nmap: [it.a, ctx.m.a]\ntoJSON", "[1,2]"},
		{"ctx after an aggregate", "range: 1..3\nset: ctx.last = it\ncount\nmap: [it, ctx.last]\ntoJSON", "[3,3]"},
		{"lines", "values: \"a\"\nmap: it + '\\nb\\n'\nlines", "a|b"},
		{"split", "values: \"a,b,,c\"\nsplit: \",\"", "a|b||c"},
		{"split fields", "exec: printf ' a  b '\nsplit", "a|b"},
		{"flatten list", "values: [1, 2]; [3]\nflatten", "1|2|3"},
		{"flatten map", `values: {"b": 2, "a": 1}` + "\nflatten\nmap: it.key + '=' + str(it.value)", "a=1|b=2"},
		{"json", `values: {"a":[1,2]}` + "\ntoJSON\nfromJSON\nmap: it.a\ntoJSON", "[1,2]"},
		{"fromJSON given", `fromJSON: {"a": [1, 2], "b": "x; y"}` + "\nmap: it.b + str(it.a)", "x; y[1,2]"},
		{"fromJSON given lines", "fromJSON:\n    - [1, 2]\n    - {\"k\": true}\ntoJSON", `[1,2]|{"k":true}`},
		{"fromJSON given per item", "range: 1..2\nfromJSON: [0]\nmap: [it[0], ctx?.x ?? 0]\ntoJSON", "[0,0]|[0,0]"},
		{"fromYAML", "values: \"a\"\nmap: 'n: 1\\nl: [x, 2]'\nfromYAML\ntoJSON", `{"l":["x",2],"n":1}`},
		{"fromYAML given", "fromYAML: '''\n    name: defops\n    tags:\n      - a\n      - b\n    '''\nmap: it.name + ':' + join(it.tags, ',')", "defops:a,b"},
		{"fromYAML documents", "fromYAML: '''\n    a: 1\n    ---\n    a: 2\n    '''\nmap: it.a", "1|2"},
		{"fromYAML inline", "fromYAML: {a: 1, b: [x]}\ntoJSON", `{"a":1,"b":["x"]}`},
		{"fromYAML keeps dates and keys", "fromYAML: '''\n    when: 2024-01-02\n    1: one\n    '''\ntoJSON", `{"1":"one","when":"2024-01-02"}`},
		{"fromYAML aliases", "fromYAML: '''\n    base: &b {x: 1}\n    copy: *b\n    '''\nmap: it.copy.x", "1"},
		{"select root", "fromJSON: {\"users\": [{\"name\": \"ann\", \"age\": 31, \"tags\": [\"a\", \"b\"]}, {\"name\": \"bob\", \"age\": 27, \"tags\": []}, {\"name\": \"cy\", \"age\": 40, \"tags\": [\"c\"]}], \"meta\": {\"total\": 3, \"page size\": 10, \"a\\\"q\": 1}}\nselect: .\nmap: it.meta.total", "3"},
		{"select path", "fromJSON: {\"users\": [{\"name\": \"ann\", \"age\": 31, \"tags\": [\"a\", \"b\"]}, {\"name\": \"bob\", \"age\": 27, \"tags\": []}, {\"name\": \"cy\", \"age\": 40, \"tags\": [\"c\"]}], \"meta\": {\"total\": 3, \"page size\": 10, \"a\\\"q\": 1}}\nselect: .meta.total", "3"},
		{"select without leading dot", "fromJSON: {\"users\": [{\"name\": \"ann\", \"age\": 31, \"tags\": [\"a\", \"b\"]}, {\"name\": \"bob\", \"age\": 27, \"tags\": []}, {\"name\": \"cy\", \"age\": 40, \"tags\": [\"c\"]}], \"meta\": {\"total\": 3, \"page size\": 10, \"a\\\"q\": 1}}\nselect: meta.total", "3"},
		{"select keys", "fromJSON: {\"users\": [{\"name\": \"ann\", \"age\": 31, \"tags\": [\"a\", \"b\"]}, {\"name\": \"bob\", \"age\": 27, \"tags\": []}, {\"name\": \"cy\", \"age\": 40, \"tags\": [\"c\"]}], \"meta\": {\"total\": 3, \"page size\": 10, \"a\\\"q\": 1}}\nselect: .meta.(total|\"page size\")", "3|10"},
		{"select missing keys", "fromJSON: {\"users\": [{\"name\": \"ann\", \"age\": 31, \"tags\": [\"a\", \"b\"]}, {\"name\": \"bob\", \"age\": 27, \"tags\": []}, {\"name\": \"cy\", \"age\": 40, \"tags\": [\"c\"]}], \"meta\": {\"total\": 3, \"page size\": 10, \"a\\\"q\": 1}}\nselect: .meta.(total|nope)\ncount", "1"},
		{"select all elements", "fromJSON: {\"users\": [{\"name\": \"ann\", \"age\": 31, \"tags\": [\"a\", \"b\"]}, {\"name\": \"bob\", \"age\": 27, \"tags\": []}, {\"name\": \"cy\", \"age\": 40, \"tags\": [\"c\"]}], \"meta\": {\"total\": 3, \"page size\": 10, \"a\\\"q\": 1}}\nselect: .users[].name", "ann|bob|cy"},
		{"select index", "fromJSON: {\"users\": [{\"name\": \"ann\", \"age\": 31, \"tags\": [\"a\", \"b\"]}, {\"name\": \"bob\", \"age\": 27, \"tags\": []}, {\"name\": \"cy\", \"age\": 40, \"tags\": [\"c\"]}], \"meta\": {\"total\": 3, \"page size\": 10, \"a\\\"q\": 1}}\nselect: .users[1].name", "bob"},
		{"select last", "fromJSON: {\"users\": [{\"name\": \"ann\", \"age\": 31, \"tags\": [\"a\", \"b\"]}, {\"name\": \"bob\", \"age\": 27, \"tags\": []}, {\"name\": \"cy\", \"age\": 40, \"tags\": [\"c\"]}], \"meta\": {\"total\": 3, \"page size\": 10, \"a\\\"q\": 1}}\nselect: .users[-1].name", "cy"},
		{"select index out of range", "fromJSON: {\"users\": [{\"name\": \"ann\", \"age\": 31, \"tags\": [\"a\", \"b\"]}, {\"name\": \"bob\", \"age\": 27, \"tags\": []}, {\"name\": \"cy\", \"age\": 40, \"tags\": [\"c\"]}], \"meta\": {\"total\": 3, \"page size\": 10, \"a\\\"q\": 1}}\nselect: .users[7].name\ncount", "0"},
		{"select range", "fromJSON: {\"users\": [{\"name\": \"ann\", \"age\": 31, \"tags\": [\"a\", \"b\"]}, {\"name\": \"bob\", \"age\": 27, \"tags\": []}, {\"name\": \"cy\", \"age\": 40, \"tags\": [\"c\"]}], \"meta\": {\"total\": 3, \"page size\": 10, \"a\\\"q\": 1}}\nselect: .users[0:2].name", "ann|bob"},
		{"select range open start", "fromJSON: {\"users\": [{\"name\": \"ann\", \"age\": 31, \"tags\": [\"a\", \"b\"]}, {\"name\": \"bob\", \"age\": 27, \"tags\": []}, {\"name\": \"cy\", \"age\": 40, \"tags\": [\"c\"]}], \"meta\": {\"total\": 3, \"page size\": 10, \"a\\\"q\": 1}}\nselect: .users[:1].name", "ann"},
		{"select range open end", "fromJSON: {\"users\": [{\"name\": \"ann\", \"age\": 31, \"tags\": [\"a\", \"b\"]}, {\"name\": \"bob\", \"age\": 27, \"tags\": []}, {\"name\": \"cy\", \"age\": 40, \"tags\": [\"c\"]}], \"meta\": {\"total\": 3, \"page size\": 10, \"a\\\"q\": 1}}\nselect: .users[1:].name", "bob|cy"},
		{"select range negative", "fromJSON: {\"users\": [{\"name\": \"ann\", \"age\": 31, \"tags\": [\"a\", \"b\"]}, {\"name\": \"bob\", \"age\": 27, \"tags\": []}, {\"name\": \"cy\", \"age\": 40, \"tags\": [\"c\"]}], \"meta\": {\"total\": 3, \"page size\": 10, \"a\\\"q\": 1}}\nselect: .users[-2:].name", "bob|cy"},
		{"select range all", "fromJSON: {\"users\": [{\"name\": \"ann\", \"age\": 31, \"tags\": [\"a\", \"b\"]}, {\"name\": \"bob\", \"age\": 27, \"tags\": []}, {\"name\": \"cy\", \"age\": 40, \"tags\": [\"c\"]}], \"meta\": {\"total\": 3, \"page size\": 10, \"a\\\"q\": 1}}\nselect: .users[:].age", "31|27|40"},
		{"select nested lists", "fromJSON: {\"users\": [{\"name\": \"ann\", \"age\": 31, \"tags\": [\"a\", \"b\"]}, {\"name\": \"bob\", \"age\": 27, \"tags\": []}, {\"name\": \"cy\", \"age\": 40, \"tags\": [\"c\"]}], \"meta\": {\"total\": 3, \"page size\": 10, \"a\\\"q\": 1}}\nselect: .users[].tags[]", "a|b|c"},
		{"select entries", "fromJSON: {\"users\": [{\"name\": \"ann\", \"age\": 31, \"tags\": [\"a\", \"b\"]}, {\"name\": \"bob\", \"age\": 27, \"tags\": []}, {\"name\": \"cy\", \"age\": 40, \"tags\": [\"c\"]}], \"meta\": {\"total\": 3, \"page size\": 10, \"a\\\"q\": 1}}\nselect: .meta{}\nmap: it.key + '=' + str(it.value)", "a\"q=1|page size=10|total=3"},
		{"select entries by key", "fromJSON: {\"users\": [{\"name\": \"ann\", \"age\": 31, \"tags\": [\"a\", \"b\"]}, {\"name\": \"bob\", \"age\": 27, \"tags\": []}, {\"name\": \"cy\", \"age\": 40, \"tags\": [\"c\"]}], \"meta\": {\"total\": 3, \"page size\": 10, \"a\\\"q\": 1}}\nselect: .meta{(total|\"page size\")}\nmap: it.key + '=' + str(it.value)", "total=3|page size=10"},
		{"select one entry", "fromJSON: {\"users\": [{\"name\": \"ann\", \"age\": 31, \"tags\": [\"a\", \"b\"]}, {\"name\": \"bob\", \"age\": 27, \"tags\": []}, {\"name\": \"cy\", \"age\": 40, \"tags\": [\"c\"]}], \"meta\": {\"total\": 3, \"page size\": 10, \"a\\\"q\": 1}}\nselect: .meta{total}\nmap: it.value", "3"},
		{"select quoted escapes", "fromJSON: {\"users\": [{\"name\": \"ann\", \"age\": 31, \"tags\": [\"a\", \"b\"]}, {\"name\": \"bob\", \"age\": 27, \"tags\": []}, {\"name\": \"cy\", \"age\": 40, \"tags\": [\"c\"]}], \"meta\": {\"total\": 3, \"page size\": 10, \"a\\\"q\": 1}}\nselect: .meta.\"a\\\"q\"", "1"},
		{"select after entries", "fromJSON: {\"users\": [{\"name\": \"ann\", \"age\": 31, \"tags\": [\"a\", \"b\"]}, {\"name\": \"bob\", \"age\": 27, \"tags\": []}, {\"name\": \"cy\", \"age\": 40, \"tags\": [\"c\"]}], \"meta\": {\"total\": 3, \"page size\": 10, \"a\\\"q\": 1}}\nselect: .users[0]{(name|age)}.value", "ann|31"},
		{"select several", "fromJSON: {\"users\": [{\"name\": \"ann\", \"age\": 31, \"tags\": [\"a\", \"b\"]}, {\"name\": \"bob\", \"age\": 27, \"tags\": []}, {\"name\": \"cy\", \"age\": 40, \"tags\": [\"c\"]}], \"meta\": {\"total\": 3, \"page size\": 10, \"a\\\"q\": 1}}\nselect: .meta.total\n    - .users[0].name", "3|ann"},
		{"select nil", "fromJSON: {\"users\": [{\"name\": \"ann\", \"age\": 31, \"tags\": [\"a\", \"b\"]}, {\"name\": \"bob\", \"age\": 27, \"tags\": []}, {\"name\": \"cy\", \"age\": 40, \"tags\": [\"c\"]}], \"meta\": {\"total\": 3, \"page size\": 10, \"a\\\"q\": 1}}\nselect: .meta.nope.deeper\ncount", "0"},
		{"select every child", "fromJSON: {\"array1\": [{\"a\": 123}, {\"b\": 999}], \"array2\": [{\"a\": 123}, {\"b\": 998}], \"n\": 5}\nselect: .*[1]{}\nmap: it.key + '=' + str(it.value)", "b=999|b=998"},
		{"select children of lists and maps", "fromJSON: {\"array1\": [{\"a\": 123}, {\"b\": 999}], \"array2\": [{\"a\": 123}, {\"b\": 998}], \"n\": 5}\nselect: .(array1|array2).*.*", "123|999|123|998"},
		{"select root children", "values: [3, 4]\nselect: .*", "3|4"},
		{"select below * skips other kinds", "fromJSON: {\"l\": [1, 2], \"m\": {\"x\": 3}, \"n\": 5}\nselect: .*.*", "1|2|3"},
		{"select a key named *", "fromJSON: {\"*\": 1}\nselect: .\"*\"", "1"},
		{"distinct", "values: 1; 1; \"b\"; \"b\"\ndistinct", "1|b"},
		{"distinct typed", "values: 1\nmap: [it, str(it)]\nflatten\ndistinct", "1|1"},
		{"distinct key", "values: \"apple\"; \"avocado\"; \"banana\"\ndistinct: it[0:1]", "apple|banana"},
		{"skip limit", "range: 1..10\nskip: 2\nlimit: 3", "3|4|5"},
		{"limit 0", "range: 1..10\nlimit: 0", ""},
		{"last", "range: 1..10\nlast: 3", "8|9|10"},
		{"last more than there are", "range: 1..2\nlast: 5", "1|2"},
		{"last 0", "range: 1..3\nlast: 0", ""},
		{"last then limit", "range: 1..10\nlast: 4\nlimit: 2", "7|8"},
		{"last per sub-chain", "range: 1..2\n    map: 1..it * 3\n    flatten\n    last: 1", "3|6"},
		{"takeWhile", "range: 1..10\ntakeWhile: it < 4", "1|2|3"},
		{"sort", "values: \"b\"; \"c\"; \"a\"\nsort", "a|b|c"},
		{"sort key", `values: {"n":1}; {"n":3}; {"n":2}` + "\nsort: it.n\nmap: it.n", "1|2|3"},
		{"reverse", "values: \"b\"; \"c\"; \"a\"\nsort\nreverse", "c|b|a"},
		{"count", "range: 1..5\ncount", "5"},
		{"count empty", "range: 1..5\nfilter: false\ncount", "0"},
		{"sum int", "range: 1..4\nsum", "10"},
		{"sum float", "values: 1; 0.5\nsum", "1.5"},
		{"sum expr", `values: {"n":2}; {"n":3}` + "\nsum: it.n", "5"},
		{"max", "values: 3; 1; 2\nmax", "3"},
		{"min key", `values: {"n":2}; {"n":1}` + "\nmin: it.n\nmap: it.n", "1"},
		{"min empty", "values: 1\nfilter: false\nmin", ""},
		{"collect", "range: 1..3\ncollect", "[1,2,3]"},
		{"join", "range: 1..3\njoin: \"-\"", "1-2-3"},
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
		{"after an aggregate", "range: 1..4\ncount\nmap: it * 2", "8"},
		{"merge the item", "values: {\"a\": 1}\nmap: merge(it, {seen: true})\ntoJSON", `{"a":1,"seen":true}`},
		{"merge in a param", "ops:\n    show: m\n        map: m\nvalues: 1\nops.show: m = merge({a: 1}, {b: it})\ntoJSON", `{"a":1,"b":1}`},
		{"concat in a constant", "def:\n    l=concat([1], [2])\nvalues: 1\nmap: def.l\ntoJSON", `[1,2]`},
		{"exec source", "exec: printf 'x\\ny'\nlines", "x|y"},
		{"exec line is not split", "values: \"abc\"\nset: ctx.k = 'v'\nexec: tr a-z A-Z; printf '%s' \"-$it-$ctx_k\"", "ABC-abc-v"},
		{"exec env", "range: 1..2\nexec: echo $((it * 2))", "2|4"},
		{"exec reads the fields of a map item", "values: {\"name\": \"web\", \"n\": {\"a\": 1}, \"a-b\": 2}\nexec: printf '%s' \"$it_name $it_n ${it_a_b:-none}\"", `web {"a":1} none`},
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
	src := "range: 1..3\nset: ctx.n = it * 10\nprint: \"item %d n=%d\", it, ctx.n\nprint\nfilter: it > 1"
	p, err := engine.New(ops.Registry(), op.Env{Stdout: &printed}).Load(src)
	if err != nil {
		t.Fatal(err)
	}
	s, _ := p.Stream(nil)
	items, err := stream.Collect(context.Background(), s)
	if err != nil {
		t.Fatal(err)
	}
	// print does not change the stream
	var got []string
	for _, it := range items {
		got = append(got, eval.Text(it.Value))
	}
	if strings.Join(got, "|") != "2|3" {
		t.Fatalf("stream changed: %v", got)
	}
	want := "item 1 n=10\n1\nitem 2 n=20\n2\nitem 3 n=30\n3\n"
	if printed.String() != want {
		t.Fatalf("printed %q, want %q", printed.String(), want)
	}
}

func TestBuildErrors(t *testing.T) {
	cases := map[string]string{
		"unknown command":        "nope",
		"merge is a function":    "values: 1\nmerge: it",
		"expression in a range":  "def:\n    n=2\nrange: 1..def.n + 1",
		"undeclared in values":   "values: def.nope",
		"bare word in values":    "values: abc",
		"bad expression":         "range: 1..2\nmap: it +",
		"unknown name":           "range: 1..2\nmap: x",
		"missing expr":           "range: 1..2\nfilter",
		"too many args":          "range: 1..2\nmap: it\n    - it",
		"computed bound":         "def:\n    n=2\nrange: 1..ctx.n",
		"two exec lines":         "exec: echo a\n    - echo b",
		"arg not allowed":        "range: 1..2\ncount: 3",
		"bad range":              "range: 1-3",
		"bad limit":              "range: 1..2\nlimit: -1",
		"bad last":               "range: 1..2\nlast: x",
		"exec value line":        "values: \"abc\"\nexec:\n    - tr a-z A-Z",
		"map value line":         "values: 1\nmap:\n    - it",
		"count value line":       "values: 1\ncount:\n    - 3",
		"one value block line":   "values: 1\nfilter:\n    - '''\n    true\n    '''",
		"select nothing":         "values: 1\nselect",
		"select bad bracket":     "values: 1\nselect: .a[x]",
		"select open paren":      "values: 1\nselect: .(a|b",
		"select open quote":      "values: 1\nselect: .\"a",
		"select double dot":      "values: 1\nselect: .a..b",
		"select key of a list":   "values: [1, 2]\nselect: .a",
		"select [] of a map":     "values: {\"a\": 1}\nselect: .[]",
		"select {} of a list":    "values: [1]\nselect: .{}",
		"select * of a number":   "values: {\"a\": 1}\nselect: .a.*",
		"select {}.value strict": "fromJSON: {\"l\": [1, 2], \"n\": 5}\nselect: .{}.value[1]",
		"select *name":           "values: {\"a\": 1}\nselect: .*a",
		"last without n":         "range: 1..2\nlast",
		"unclosed quote":         "values: \"a",
		"bad print":              "values: 1\nprint: it +",
		"bad set":                "range: 1..2\nset: it",
		"set it":                 "range: 1..2\nset: it = 1",
		"set it path":            "range: 1..2\nset: it.a = 1",
		"set ctx.it":             "range: 1..2\nset: ctx.it = 1",
		"set optional":           "range: 1..2\nset: ctx?.a = 1",
		"bad sort":               "values: 1\nsort: it.n; up",
		"bad reduce":             "values: 1\nreduce",
		"bad given json":         "fromJSON: {a: 1}",
		"bad given yaml":         "fromYAML: '''\n    a: [1\n    '''",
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
		{"sees outer ctx", "def:\n    k=10\nrange: 1..2\nset: ctx.base = it\n    map: it * ctx.base * def.k", "10|40"},
		{"continues outer chain", "range: 1..2\n    map: it * 10\nmap: it + 1", "11|21"},
		{"nested levels", "range: 1..2\n    range: 1..2\n        map: it * 10\n    sum", "30|30"},
		{"under a def call", "ops:\n    d\n        map: it\nvalues: 1\nops.d\n    map: it + 1", "2"},
		{"starts from the outer ctx as it is", "set: ctx.n = 0\nrange: 1..3\nset: ctx.n += it\n    set: ctx.n = ctx.n * 100\n    map: ctx.n\nmap: [it, ctx.n]\ntoJSON", "[100,1]|[300,3]|[600,6]"},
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
		"sub-chain ctx stays inside":    "values: 1\n    set: ctx.inner = 1\nmap: ctx.inner",
		"def cannot see caller ctx":     "ops:\n    sneaky\n        map: ctx.secret\nset: ctx.secret = 1\nvalues: 1\nops.sneaky",
		"def ctx stays inside":          "ops:\n    d: p\n        set: ctx.local = 1\nvalues: 1\nops.d: p = 1\nmap: ctx.local",
		"sub-chain change stays inside": "set: ctx.l = []\nvalues: 1\n    set: ctx.l += it\n        - ctx.inner = 1\nmap: ctx.inner",
	}
	for name, src := range cases {
		if _, err := run(t, ops.Registry(), src, nil); err == nil || !strings.Contains(err.Error(), "ctx has no") {
			t.Errorf("%s: expected a missing ctx error, got %v", name, err)
		}
	}
}

func TestDefs(t *testing.T) {
	src := `
def:
    secret="s"
    n=2
ops:
    inner: p
        set: ctx.local = 1
        map: p + str(it) + str(ctx.local)
map: 1..def.n
flatten
set: ctx.mine = it
ops.inner: p = def.secret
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
	src := "def:\n    home=$DEFOPS_TEST_HOME\n    greeting=\"hi\\tthere\"\n    n=2\nvalues: 1\nmap: [def.home, def.greeting, def.n + 1]\ntoJSON"
	t.Setenv("DEFOPS_TEST_HOME", "/home/x")
	got, err := run(t, ops.Registry(), src, nil)
	if want := `["/home/x","hi\tthere",3]`; err != nil || got != want {
		t.Fatalf("got %q, %v; want %q", got, err, want)
	}
	if got, err := run(t, ops.Registry(), src, map[string]any{"home": "/override"}); err != nil || !strings.Contains(got, "/override") {
		t.Fatalf("override: got %q, %v", got, err)
	}
	_, err = run(t, ops.Registry(), "def:\n    x=$DEFOPS_TEST_UNSET_VARIABLE\nvalues: 1", nil)
	if err == nil || !strings.Contains(err.Error(), "DEFOPS_TEST_UNSET_VARIABLE is not set") {
		t.Fatalf("unset env: got %v", err)
	}
}

func TestDefErrors(t *testing.T) {
	cases := map[string]string{
		"missing param": "ops:\n    c: a\n        count\nc",
		"unknown param": "ops:\n    c: a\n        count\nc: a = 1\n    - b = 2",
		"not a binding": "ops:\n    c: a\n        count\nc: 1",
		"cycle":         "ops:\n    a\n        b\n    b\n        a\na",
		"builtin name":  "ops:\n    map\n        count\ncount",
		"defined twice": "ops:\n    c\n        count\n    c\n        count\nc",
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
		Name: "repeat", Kind: op.Intermediate, Usage: "<word>", Many: op.Always, Doc: "emit each item once per letter of the word",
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
	got, err := run(t, reg, "values: \"a\"; \"b\"\nrepeat: xx\njoin: \"/\"", nil)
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

func TestRead(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		return strconv.Quote(p)
	}
	text := write("text.txt", "a\nb\r\nc\n")
	parts := write("parts.txt", "x;y;;z;")
	paras := write("paras.txt", "p1 l1\np1 l2\n\np2\n")
	eq := write("a=b.txt", "a ; or = in a path")

	cases := []struct{ name, src, want string }{
		{"whole file", "read: path = " + text, "a\nb\r\nc\n"},
		{"lines", "read: path = " + text + "; lines = true", "a|b|c"},
		{"lines = false is the whole file", "read: path = " + text + "; lines = false", "a\nb\r\nc\n"},
		{"separator", "read: path = " + parts + `; separator = ";"`, "x|y||z"},
		{"multi-byte separator", "read: path = " + paras + `; separator = "\n\n"`, "p1 l1\np1 l2|p2\n"},
		{"params on value lines", "read:\n    - path = " + parts + "\n    - separator = \";\"", "x|y||z"},
		{"path from the item", "values: " + text + "; " + parts + "\nread: lines = true", "a|b|c|x;y;;z;"},
		{"computed path", "def:\n    dir=" + strconv.Quote(dir) + "\nread: path = \"{{def.dir}}/text.txt\"; lines = true", "a|b|c"},
		{"short-circuit", "read: path = " + text + "; lines = true\nlimit: 2", "a|b"},
		{"quoted path with = and ;", "read: path = " + eq, "a ; or = in a path"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := run(t, ops.Registry(), c.src, nil)
			if err != nil {
				t.Fatal(err)
			}
			if got != c.want {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}

	for src, want := range map[string]string{
		"read: path = " + text + "; line = true":                   `read has no param "line"`,
		"read: path = " + text + `; lines = true; separator = ","`: "lines and separator exclude each other",
		"read: path = " + text + `; lines = "yes"`:                 `param lines: expected true or false, got the string "yes"`,
		"read: path = " + text + `; separator = ""`:                "param separator: expected a non-empty string",
		"read: path = " + text + "; lines = true; lines = false":   "param lines is given twice",
		"read: " + text: "expected <param> = <value>",
		"read: path = " + strconv.Quote(filepath.Join(dir, "nope")): "no such file",
		"read: lines = true": `expects path = "<file>", or an item that is the path`,
	} {
		if _, err := run(t, ops.Registry(), src, nil); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v, want %q", src, err, want)
		}
	}
}

func TestDefsAreConstants(t *testing.T) {
	cases := []struct{ name, src, want string }{
		{"in a def body", "def:\n    k=3\nops:\n    scale\n        map: it * def.k\nvalues: 2\nops.scale", "6"},
		{"in a shell line", "def:\n    k=3\nexec: printf '%s' \"$def_k\"", "3"},
		{"optional", "values: 1\nmap: def?.missing ?? 0", "0"},
		{"not in ctx", "def:\n    k=3\nvalues: 1\nmap: ctx?.k ?? \"none\"", "none"},
		{"not in strings", "values: 1\nmap: \"def.x\"", "def.x"},
	}
	for _, c := range cases {
		got, err := run(t, ops.Registry(), c.src, nil)
		if err != nil || got != c.want {
			t.Errorf("%s: got %q, %v; want %q", c.name, got, err, c.want)
		}
	}
	errs := map[string]string{
		"read-only":                 "def:\n    k=3\nset: def.k = 1",
		"reserved":                  "def:\n    def=3\nvalues: 1",
		"a def is called with ops.": "ops:\n    d\n        map: it\nvalues: 1\nd",
	}
	for name, src := range errs {
		if _, err := run(t, ops.Registry(), src, nil); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

func TestUndeclared(t *testing.T) {
	src := "def:\n    k=3\nops:\n    d\n        map: it + def.gone\nvalues: 1\nmap: def.k + def.kk\nexec: echo \"$def_x\" '$def_quoted'\nops.e\nlimit: def.n"
	_, err := run(t, ops.Registry(), src, nil)
	u, ok := errors.AsType[*engine.UndeclaredError](err)
	if !ok {
		t.Fatalf("got %v", err)
	}
	want := "line 5: def.gone is not declared; line 7: def.kk is not declared; line 8: def.x is not declared; line 9: ops.e is not declared; line 10: def.n is not declared (constants: k; ops: d)"
	if u.Error() != want {
		t.Errorf("got  %s\nwant %s", u, want)
	}
}

func TestComputedConstants(t *testing.T) {
	cases := []struct{ name, src, want string }{
		{"literals", "def:\n    n=1234.5\n    b=true\n    s=\"x\"\nvalues: 1\nmap: [def.n, def.b, def.s]\ntoJSON", `[1234.5,true,"x"]`},
		{"one item", "def:\n    n=map: 2 * 3\nvalues: 1\nmap: def.n", "6"},
		{"several items are a list", "def:\n    l=values: 1; 2; 3\nvalues: 1\nmap: def.l\ntoJSON", "[1,2,3]"},
		{"a command", "def:\n    s=exec: printf hi\nvalues: 1\nmap: def.s", "hi"},
		{"reads the ones above", "def:\n    n=2\n    m=map: def.n + 1\nvalues: 1\nmap: def.m", "3"},
	}
	for _, c := range cases {
		got, err := run(t, ops.Registry(), c.src, nil)
		if err != nil || got != c.want {
			t.Errorf("%s: got %q, %v; want %q", c.name, got, err, c.want)
		}
	}
	if got, err := run(t, ops.Registry(), "def:\n    n=exec: exit 1\nvalues: 1\nmap: def.n", map[string]any{"n": 5}); err != nil || got != "5" {
		t.Errorf("an override does not run the line: %q, %v", got, err)
	}
	errs := map[string]string{
		"unquoted string": "def:\n    s=hello\nvalues: 1",
		"no value":        "def:\n    n=filter: false\nvalues: 1",
		"fails":           "def:\n    n=exec: exit 3\nvalues: 1",
	}
	for name, src := range errs {
		if _, err := run(t, ops.Registry(), src, nil); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
	_, err := run(t, ops.Registry(), "def:\n    m=map: def.n\n    n=1\nvalues: 1", nil)
	if err == nil || !strings.Contains(err.Error(), "line 2: def.n is declared below it") {
		t.Errorf("a constant reads only those above it: %v", err)
	}
	_, err = run(t, ops.Registry(), "def:\n    s=hello\nvalues: 1", nil)
	if err == nil || !strings.Contains(err.Error(), `a string is written in "quotes"`) {
		t.Errorf("unquoted string: %v", err)
	}
}

func TestConstBlocks(t *testing.T) {
	cases := []struct{ name, src, want string }{
		{"yaml", "def:\n    cfg=fromYAML: '''\n        name: api\n        ports: [80, 443]\n        '''\nvalues: 1\nmap: def.cfg\ntoJSON", `{"name":"api","ports":[80,443]}`},
		{"json", "def:\n    cfg=fromJSON: '''\n        {\n          \"a\": [1, 2]\n        }\n        '''\n    n=map: len(def.cfg.a)\nvalues: 1\nmap: def.n", "2"},
		{"shell", "def:\n    s=exec: '''\n        printf a\n        printf b\n        '''\nvalues: 1\nmap: def.s", "ab"},
	}
	for _, c := range cases {
		got, err := run(t, ops.Registry(), c.src, nil)
		if err != nil || got != c.want {
			t.Errorf("%s: got %q, %v; want %q", c.name, got, err, c.want)
		}
	}
}

func TestIncludes(t *testing.T) {
	dir := t.TempDir()
	write := func(name, src string) {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("lib/math.dos", "def:\n    factor=map: 2 + 1\nops:\n    scale: by\n        map: it * by\n# runs on its own, not when included\nvalues: 100\n")
	write("lib/broken.dos", "ops:\n    bad\n        map: def.gone\n")
	write("main.dos", "inc:\n    - lib/math.dos\nrange: 1..2\nops.scale: by = def.factor\n")
	run := func(file string, vars map[string]any) (string, error) {
		p, err := engine.New(ops.Registry(), op.Env{Stdout: &bytes.Buffer{}, Stderr: &bytes.Buffer{}, Dir: dir}).LoadFile(filepath.Join(dir, file))
		if err != nil {
			return "", err
		}
		s, err := p.Stream(vars)
		if err != nil {
			return "", err
		}
		items, err := stream.Collect(context.Background(), s)
		var out []string
		for _, it := range items {
			out = append(out, eval.Text(it.Value))
		}
		return strings.Join(out, "|"), err
	}
	if got, err := run("main.dos", nil); err != nil || got != "3|6" {
		t.Errorf("got %q, %v", got, err)
	}
	if got, err := run("main.dos", map[string]any{"factor": 10}); err != nil || got != "10|20" {
		t.Errorf("an included constant can be overridden: %q, %v", got, err)
	}
	write("main.dos", "inc:\n    - lib/broken.dos\nvalues: 1\n")
	if _, err := run("main.dos", nil); err == nil || !strings.Contains(err.Error(), "lib/broken.dos: line 3: def.gone is not declared") {
		t.Errorf("errors name the included file: %v", err)
	}
}
