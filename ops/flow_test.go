package ops_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mrechtien/go-defops/engine"
	"github.com/mrechtien/go-defops/op"
	"github.com/mrechtien/go-defops/ops"
	"github.com/mrechtien/go-defops/stream"
)

// counter is an exec line that counts its runs in a file and prints the
// count: what changes between runs of a chain lives outside of it.
func counter(t *testing.T) (line, file string) {
	file = filepath.Join(t.TempDir(), "n")
	return `exec: n=$(cat '` + file + `' 2>/dev/null || echo 0); n=$((n + 1)); echo $n > '` + file + `'; echo $n`, file
}

func runs(t *testing.T, file string) string {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(b))
}

func TestRepeatIf(t *testing.T) {
	line, file := counter(t)
	got, err := run(t, ops.Registry(), line+"\nrepeatIf: predicate = int(it) < 3; max = 5\nmap: 'run ' + it", nil)
	if err != nil || got != "run 3" || runs(t, file) != "3" {
		t.Fatalf("got %q, %v after %s runs", got, err, runs(t, file))
	}

	// the limits on - lines; each run starts with a fresh ctx
	line, file = counter(t)
	got, err = run(t, ops.Registry(), "set: ctx.seen = (ctx?.seen ?? 0) + 1\n"+line+"\nrepeatIf: predicate = int(it) < 2\n    - max=5\n    - timeout = \"10s\"\nmap: ctx.seen", nil)
	if err != nil || got != "1" || runs(t, file) != "2" {
		t.Fatalf("got %q, %v after %s runs", got, err, runs(t, file))
	}

	// past max, the run fails: max repeats, so max+1 runs
	line, file = counter(t)
	_, err = run(t, ops.Registry(), line+"\nrepeatIf: predicate = true; max = 2", nil)
	if err == nil || err.Error() != "line 2: repeatIf: still true after 2 repeats" || runs(t, file) != "3" {
		t.Fatalf("got %v after %s runs", err, runs(t, file))
	}

	// past the timeout, too
	began := time.Now()
	_, err = run(t, ops.Registry(), "values: 1\npause: 20\nrepeatIf: predicate = true; timeout = \"50ms\"", nil)
	if err == nil || !strings.Contains(err.Error(), "line 3: repeatIf: still true after 50ms") || time.Since(began) > 2*time.Second {
		t.Fatalf("got %v after %v", err, time.Since(began))
	}

	// min repeats whatever the predicate says, then the predicate decides
	line, file = counter(t)
	got, err = run(t, ops.Registry(), line+"\nrepeatIf: predicate = false; min = 2; max = 5\nmap: 'run ' + it", nil)
	if err != nil || got != "run 3" || runs(t, file) != "3" {
		t.Fatalf("min: got %q, %v after %s runs", got, err, runs(t, file))
	}
	line, file = counter(t)
	got, err = run(t, ops.Registry(), "def:\n    least=1\n"+line+"\nrepeatIf: predicate = int(it) < 3; min = def.least; max = 5\nmap: 'run ' + it", nil)
	if err != nil || got != "run 3" || runs(t, file) != "3" {
		t.Fatalf("min below the predicate: got %q, %v after %s runs", got, err, runs(t, file))
	}
	for src, want := range map[string]string{
		"values: 1\nrepeatIf: predicate = true; min = 5; max = 5":                    "param min: 5 is not less than max = 5",
		"values: 1\nrepeatIf: predicate = true; min = 0; max = 5":                    "param min: expected a whole number > 0, got 0",
		"values: 1\nrepeatIf: predicate = true; min = -1; timeout = \"1s\"":          "param min: expected a whole number > 0, got -1",
		"values: 1\nrepeatIf: predicate = true; min = 2":                             "needs max = <n> or timeout",
		"def:\n    m=9\nvalues: 1\nrepeatIf: predicate = true; min = def.m; max = 3": "line 4: repeatIf: param min: 9 is not less than max = 3",
	} {
		if _, err := run(t, ops.Registry(), src, nil); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: got %v, want %q", src, err, want)
		}
	}

	// items before the one it is true for went on already, in each run:
	// what is emitted is not taken back
	got, err = run(t, ops.Registry(), "range: 1..3\nrepeatIf: predicate = it == 2; max = 1", nil)
	if err == nil || got != "1|1" {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestRepeatIfInASubChain(t *testing.T) {
	// a repeat runs the whole document again, from its start
	line, file := counter(t)
	got, err := run(t, ops.Registry(), "values: \"a\"\n    "+line+"\n    repeatIf: predicate = int(it) < 2; max = 3\nmap: it", nil)
	if err != nil || got != "2" || runs(t, file) != "2" {
		t.Fatalf("got %q, %v after %s runs", got, err, runs(t, file))
	}
}

func TestPause(t *testing.T) {
	began := time.Now()
	got, err := run(t, ops.Registry(), "range: 1..3\npause: 10", nil)
	if err != nil || got != "1|2|3" || time.Since(began) < 30*time.Millisecond {
		t.Fatalf("got %q, %v after %v", got, err, time.Since(began))
	}
	began = time.Now()
	got, err = run(t, ops.Registry(), "range: 1..5\npause: 1..4", nil)
	if err != nil || got != "1|2|3|4|5" || time.Since(began) < 5*time.Millisecond || time.Since(began) > time.Second {
		t.Fatalf("got %q, %v after %v", got, err, time.Since(began))
	}
	if got, err := run(t, ops.Registry(), "def:\n    ms=0\n    max=2\nvalues: 1\npause: def.ms..def.max", nil); err != nil || got != "1" {
		t.Fatalf("constants: got %q, %v", got, err)
	}
	if _, err := run(t, ops.Registry(), `values: 1`+"\npause: \"0\"", nil); err == nil {
		t.Fatal("a pause is a number, not a string")
	}

	// a cancelled run does not wait
	p, err := engine.New(ops.Registry(), op.Env{Stdout: &bytes.Buffer{}, Stderr: &bytes.Buffer{}}).Load("values: 1\npause: 60000")
	if err != nil {
		t.Fatal(err)
	}
	s, err := p.Stream(nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	began = time.Now()
	if _, err := stream.Collect(ctx, s); err == nil || time.Since(began) > time.Second {
		t.Fatalf("got %v after %v", err, time.Since(began))
	}
}

func TestFlowBuildErrors(t *testing.T) {
	cases := map[string]string{
		"repeat without limit":  "values: 1\nrepeatIf: predicate = true",
		"repeat without expr":   "values: 1\nrepeatIf: ; max=2",
		"repeat bad max":        "values: 1\nrepeatIf: predicate = true; max = 0",
		"repeat bad timeout":    "values: 1\nrepeatIf: true; timeout=1s",
		"repeat twice":          "values: 1\nrepeatIf: predicate = true; max = 1; max = 2",
		"repeat unknown option": "values: 1\nrepeatIf: predicate = true\n    - tries=2",
		"repeat bad expr":       "values: 1\nrepeatIf: predicate = it +; max = 2",
		"pause nothing":         "values: 1\npause",
		"pause text":            "values: 1\npause: soon",
		"pause negative":        "values: 1\npause: -5",
		"pause backwards":       "values: 1\npause: 100..50",
		"pause two":             "values: 1\npause: 1; 2",
	}
	for name, src := range cases {
		if _, err := run(t, ops.Registry(), src, nil); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

// TestPeek checks that peek runs its body per item for its effects, drops
// what the body emits and keeps what it sets inside, and passes the item on.
func TestPeek(t *testing.T) {
	file := filepath.Join(t.TempDir(), "seen")
	cases := []struct{ name, src, want string }{
		{"the item passes on", "values: 1; 2\npeek\n    map: \"dropped\"\n    values: 7; 8\nmap: it * 10", "10|20"},
		{"ctx stays inside", "set: ctx.n = 0\nvalues: 1; 2\npeek\n    set: ctx.n = 99\nmap: ctx.n", "0|0"},
		{"sees it, ctx and params", "ops:\n    f: p\n        set: ctx.c = \"c\"\n        peek\n            exec: printf '%s' \"$it$p$ctx_c\" > '" + file + "'\nvalues: \"i\"\nops.f: p = \"p\"", "i"},
		{"a filter inside drops nothing", "values: 1; 2; 3\npeek\n    filter: false\ncount", "3"},
	}
	for _, c := range cases {
		got, err := run(t, ops.Registry(), c.src, nil)
		if err != nil || got != c.want {
			t.Errorf("%s: got %q, %v; want %q", c.name, got, err, c.want)
		}
	}
	if got := runs(t, file); got != "ipc" {
		t.Errorf("the body's shell line saw %q, want ipc", got)
	}

	// the body runs for each item before it passes on
	counted, counts := counter(t)
	got, err := run(t, ops.Registry(), "values: 1; 2; 3\npeek\n    "+counted+"\nmap: it", nil)
	if err != nil || got != "1|2|3" || runs(t, counts) != "3" {
		t.Errorf("one effect per item: got %q, %v, %s runs", got, err, runs(t, counts))
	}

	errs := map[string]string{
		"no body":          "values: 1\npeek\nmap: it",
		"no values":        "values: 1\npeek: '''\n    x\n    '''\n    print",
		"error in body":    "values: 1\npeek\n    map: nope",
		"error at runtime": "values: 1\npeek\n    exec: exit 3\nmap: it",
	}
	want := map[string]string{
		"no body":          "expects steps indented below it",
		"no values":        "takes no values",
		"error in body":    `unknown name "nope"`,
		"error at runtime": "exit status 3",
	}
	for name, src := range errs {
		_, err := run(t, ops.Registry(), src, nil)
		if err == nil || !strings.Contains(err.Error(), want[name]) {
			t.Errorf("%s: got %v, want %q", name, err, want[name])
		}
	}
}

func TestPeekShortForm(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "log")
	q := "'''"
	cases := []struct{ name, src, want, wrote string }{
		{"the item passes on", "values: 1; 2\npeek: map: \"dropped\"\nmap: it * 10", "10|20", ""},
		{"a filter drops nothing", "values: 1; 2; 3\npeek: filter: false\ncount", "3", ""},
		{"exec", "values: \"a\"; \"b\"\npeek: exec: echo \"$it\" >> '" + log + "'\nmap: it", "a|b", "a\nb"},
		{"exec params on - lines", "values: \"a\"\npeek: exec: printf '%s|%s' \"$1\" \"$2\" > '" + log + "'\n    - args = [it, it + \"!\"]\nmap: it", "a", "a|a!"},
		{"a block value", "values: \"a\"\npeek: exec: " + q + "\n    printf '%s,' \"$it\" > '" + log + "'\n    printf '%s' \"$1\" >> '" + log + "'\n    " + q + "\n    - args = [\"x\"]\nmap: it", "a", "a,x"},
		{"indented steps are the line's sub-chain", "values: 1\npeek: values: 2; 3\n    exec: echo \"$it\" >> '" + log + "'\nmap: it", "1", "2\n3"},
		{"a declared operation", "ops:\n    f: p\n        exec: echo \"$p\" > '" + log + "'\nvalues: 1\npeek: ops.f: p = it + 1\nmap: it", "1", "2"},
		{"peek of peek", "values: 1\npeek: peek: map: 5\nmap: it", "1", ""},
		{"inside a sidechain", "values: 1\nsidechain: n\n    peek: exec: echo \"$n\" > '" + log + "'\n    map: n + 1\nmap: n", "2", "1"},
	}
	for _, c := range cases {
		os.Remove(log)
		got, err := run(t, ops.Registry(), c.src, nil)
		if err != nil || got != c.want {
			t.Errorf("%s: got %q, %v; want %q", c.name, got, err, c.want)
			continue
		}
		if c.wrote != "" {
			if wrote := runs(t, log); wrote != c.wrote {
				t.Errorf("%s: wrote %q, want %q", c.name, wrote, c.wrote)
			}
		}
	}

	errs := []struct{ name, src, want string }{
		{"not an operation line", "values: 1\npeek: 3", `line 2: peek: expects an operation line after its colon`},
		{"an unknown operation", "values: 1\npeek: nope: 1", "line 2: nope: unknown operation"},
		{"an error of the line", "values: 1\npeek: map: nope", `line 2: map: "nope": unknown name`},
		{"a block value of its own", "values: 1\npeek: " + q + "\n    x\n    " + q, "takes no values"},
		{"- lines of the block form", "values: 1\npeek\n    - x\n    print", "takes no values"},
		{"an operation line's block elsewhere", "values: 1\nmap: exec: " + q + "\n    echo\n    " + q, "takes no operation line after its colon (only peek does)"},
		{"a param of the line", "values: 1\npeek: exec: true\n    - nope = 1", "nope"},
		{"one value lines of the line", "values: 1\npeek: map: it\n    - 2", "map: takes one value"},
	}
	for _, c := range errs {
		_, err := run(t, ops.Registry(), c.src, nil)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: got %v, want %q", c.name, err, c.want)
		}
	}
}

func TestSwitch(t *testing.T) {
	cases := []struct{ name, src, want string }{
		{"the first case that holds", "range: 1..4\nswitch\n    case: it > 2\n        map: \"big\"\n    case: it > 1\n        map: \"mid\"\n    default\n        map: \"small\"", "small|mid|big|big"},
		{"no case: unchanged", "range: 1..3\nswitch\n    case: it == 2\n        map: it * 10", "1|20|3"},
		{"a case without steps passes it on", "range: 1..3\nswitch\n    case: it == 2\n    default\n        filter: false", "2"},
		{"a case may emit several", "values: 1; 2\nswitch\n    case: it == 2\n        values: \"a\"; \"b\"", "1|a|b"},
		{"the order of the items stays", "range: 1..5\nswitch\n    case: it % 2 == 0\n        map: -it\n    default\n        map: it * 100", "100|-2|300|-4|500"},
		{"set goes on after it", "set: ctx.n = 0\nrange: 1..4\nswitch\n    case: it % 2 == 0\n        set: ctx.n += 1\n    default\n        set: ctx.n += 10\nmap: ctx.n", "10|11|21|22"},
		{"cases read ctx", "set: ctx.limit = 2\nrange: 1..3\nswitch\n    case: it > ctx.limit\n        map: \"over\"", "1|2|over"},
		{"the constants", "def:\n    big=2\nrange: 1..3\nswitch\n    case: it >= def.big\n        map: \"big\"", "1|big|big"},
		{"a sidechain's name", "values: 3\nsidechain: n\n    map: n * 2\nswitch\n    case: n == 6\n        map: \"six\"", "six"},
		{"inside a sidechain", "values: 3\nsidechain: n\n    switch\n        case: n > 1\n            map: \"many\"\nmap: n", "many"},
		{"a declared operation's params", "ops:\n    size: limit\n        switch\n            case: it > limit\n                map: \"big\"\n            default\n                map: \"small\"\nrange: 1..3\nops.size: limit = 1", "small|big|big"},
		{"nested", "range: 1..4\nswitch\n    case: it > 2\n        switch\n            case: it == 4\n                map: \"four\"\n    default\n        map: 0", "0|0|3|four"},
		{"sub-chains of the steps", "values: 1\nswitch\n    default\n        values: 2; 3\n            map: it * 10", "20|30"},
		{"an aggregate runs per item", "range: 1..3\nswitch\n    default\n        count", "1|1|1"},
		{"a block expression", "range: 1..3\nswitch\n    case: '''\n        it == 1 ||\n        it == 3\n        '''\n        map: 0", "0|2|0"},
	}
	for _, c := range cases {
		got, err := run(t, ops.Registry(), c.src, nil)
		if err != nil || got != c.want {
			t.Errorf("%s: got %q, %v; want %q", c.name, got, err, c.want)
		}
	}

	errs := []struct{ name, src, want string }{
		{"no cases", "values: 1\nswitch", "line 2: switch: expects cases indented below it"},
		{"a value", "values: 1\nswitch: it\n    default", "switch: takes no values"},
		{"another step below it", "values: 1\nswitch\n    map: it", "line 3: map: is not a clause of switch: below it go case: and default:"},
		{"a case elsewhere", "values: 1\ncase: it > 1", "line 2: case: is written only directly below switch"},
		{"a default elsewhere", "values: 1\npeek\n    default", "line 3: default: is written only directly below switch"},
		{"a case below a case", "values: 1\nswitch\n    case: true\n        case: true", "line 4: case: is written only directly below switch"},
		{"a case without expression", "values: 1\nswitch\n    case:\n        map: 1", "line 3: case: expects an expression"},
		{"a default with a value", "values: 1\nswitch\n    default: 1", "line 3: default: takes no values"},
		{"default before a case", "values: 1\nswitch\n    default\n    case: true", "line 3: default comes last, once"},
		{"two defaults", "values: 1\nswitch\n    default\n    default", "line 3: default comes last, once"},
		{"an unknown name", "values: 1\nswitch\n    case: nope", `line 3: case: "nope": unknown name`},
		{"an error in the steps", "values: 1\nswitch\n    default\n        map: nope", `line 4: map: "nope": unknown name`},
		{"a name of a case after it", "values: 1\nswitch\n    default\n        sidechain: n\n            map: 1\nmap: n", `line 6: map: "n": unknown name`},
		{"not a boolean", "values: 1\nswitch\n    case: it", "line 3: case: \"it\": expected a boolean"},
		{"- lines of a case", "values: 1\nswitch\n    case: true\n        - x", "line 3: case: takes one value"},
	}
	for _, c := range errs {
		_, err := run(t, ops.Registry(), c.src, nil)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: got %v, want %q", c.name, err, c.want)
		}
	}
}
