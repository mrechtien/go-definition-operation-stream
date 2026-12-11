package ops_test

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/mrechtien/go-defops/engine"
	"github.com/mrechtien/go-defops/eval"
	"github.com/mrechtien/go-defops/op"
	"github.com/mrechtien/go-defops/ops"
	"github.com/mrechtien/go-defops/stream"
)

// TestExecParams checks the params exec takes on the - lines below it.
func TestExecParams(t *testing.T) {
	cases := []struct{ name, src, want string }{
		{"args: one argument each, never split", "values: 1\nexec: printf '[%s]' \"$@\"\n    - args = [\"a b\", 2, it, {k: 1}]", `[a b][2][1][{"k":1}]`},
		{"args: $0 is not one of them", "exec: printf '%s' \"$#\"\n    - args = [\"x\"]", "1"},
		{"args: none given leaves $@ empty", "exec: printf '%s' \"$#\"", "0"},
		{"args: an empty list", "exec: printf '%s' \"$#\"\n    - args = []", "0"},
		{"args: from constants", "def:\n    flags=[\"-a\", \"-b c\"]\nexec: printf '[%s]' \"$@\"\n    - args = concat(def.flags, [\"x\"])", "[-a][-b c][x]"},
		{"args: a sidechain's name", "values: 1\nsidechain: d\n    map: \"--dir=x y\"\nexec: printf '[%s]' \"$@\"\n    - args = [d]", "[--dir=x y]"},
		{"args: a list over several lines", "exec: printf '[%s]' \"$@\"\n    - args = [\n          \"a\",\n          \"b\",\n      ]", "[a][b]"},
		{"args: in a ''' script", "exec: '''\n    printf '%s' \"$1\"\n    printf '%s' \"$2\"\n    '''\n    - args = [\"x\", \"y\"]", "xy"},
		{"ok: another code counts", "exec: printf a; exit 24\n    - ok = [0, 24]", "a"},
		{"ok: per item", "range: 1..3\nexec: exit $it\n    - ok = [it]\nmap: it == \"\"", "true|true|true"},
		{"output full", "exec: echo out; echo err >&2; exit 1\n    - ok = [0, 1]\n    - output = \"full\"\nmap: [it.status, it.stdout, it.stderr]", `[1,"out","err"]`},
		{"output full: a test", "range: 1..2\nexec: test $it -eq 2\n    - ok = [0, 1]\n    - output = \"full\"\nmap: it.status == 0", "false|true"},
		{"output pass: the item stays", "values: \"keep\"\nexec: echo gone\n    - output = \"pass\"", "keep"},
		{"stdin: given", "values: \"x\"\nexec: cat\n    - stdin = \"y\"", "y"},
		{"stdin: empty", "values: \"x\"\nexec: cat\n    - stdin = \"\"", ""},
		{"stdin: the item by default", "values: \"x\"\nexec: cat", "x"},
		{"stdin: what flows in a sidechain", "values: \"x\"\nsidechain: s\n    map: \"y\"\n    exec: cat\nmap: s", "y"},
		{"timeout: in time", "exec: printf a\n    - timeout = \"10s\"", "a"},
	}
	for _, c := range cases {
		got, err := run(t, ops.Registry(), c.src, nil)
		if err != nil || got != c.want {
			t.Errorf("%s: got %q, %v; want %q", c.name, got, err, c.want)
		}
	}

	errs := map[string]struct{ src, want string }{
		"ok: not in it":        {"exec: exit 3\n    - ok = [0, 24]", "exit status 3, not one of ok = [0 24]"},
		"ok: not a code":       {"exec: true\n    - ok = [\"x\"]", "param ok: expected exit codes"},
		"ok: not a list":       {"exec: true\n    - ok = 1", "param ok: expected a list"},
		"full: says stderr":    {"exec: echo boom >&2; exit 2\n    - output = \"full\"", "exit status 2: boom"},
		"output: no such":      {"exec: true\n    - output = \"all\"", `"all" is not one of stdout, full, pass`},
		"no such param":        {"exec: true\n    - outputs = \"full\"", `exec has no param "outputs"`},
		"a shell line":         {"exec: echo a\n    - echo b", "expected <param> = <value>"},
		"params, no line":      {"exec:\n    - ok = [0]", "expects one shell line"},
		"args: not a list":     {"exec: true\n    - args = \"a\"", "param args: expected a list"},
		"timeout: not a time":  {"exec: true\n    - timeout = \"soon\"", "not a duration"},
		"given twice":          {"exec: true\n    - ok = [0]\n    - ok = [1]", "param ok is given twice"},
		"a name not known yet": {"exec: true\n    - args = [d]", `unknown name "d"`},
	}
	for name, c := range errs {
		_, err := run(t, ops.Registry(), c.src, nil)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: got %v, want %q", name, err, c.want)
		}
	}
}

// TestExecTimeout checks that a command past its timeout is stopped and
// the run fails, without waiting for it.
func TestExecTimeout(t *testing.T) {
	start := time.Now()
	_, err := run(t, ops.Registry(), "exec: sleep 5\n    - timeout = \"100ms\"", nil)
	if err == nil || !strings.Contains(err.Error(), "stopped after the timeout of 100ms") {
		t.Fatalf("got %v", err)
	}
	if d := time.Since(start); d > 3*time.Second {
		t.Errorf("took %s", d)
	}
}

// TestExecPass checks that output = "pass" writes what the command writes
// as it comes, to the run's stdout and stderr.
func TestExecPass(t *testing.T) {
	var stdout, stderr bytes.Buffer
	p, err := engine.New(ops.Registry(), op.Env{Stdout: &stdout, Stderr: &stderr}).Load("values: 1; 2\nexec: echo \"out $it\"; echo \"err $it\" >&2\n    - output = \"pass\"")
	if err != nil {
		t.Fatal(err)
	}
	s, err := p.Stream(nil)
	if err != nil {
		t.Fatal(err)
	}
	items, err := stream.Collect(context.Background(), s)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, it := range items {
		got = append(got, eval.Text(it.Value))
	}
	if strings.Join(got, "|") != "1|2" {
		t.Errorf("items %q, want the items unchanged", got)
	}
	if stdout.String() != "out 1\nout 2\n" || stderr.String() != "err 1\nerr 2\n" {
		t.Errorf("stdout %q, stderr %q", stdout.String(), stderr.String())
	}
}
