package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/mrechtien/go-defops/op"
)

func defops(t *testing.T, args ...string) (string, error) {
	t.Helper()
	return defopsIn(t, "", args...)
}

// defopsIn runs defops with stdin piped in.
func defopsIn(t *testing.T, stdin string, args ...string) (string, error) {
	t.Helper()
	var out, errOut bytes.Buffer
	err := run(args, strings.NewReader(stdin), &out, &errOut)
	return strings.TrimSpace(out.String()), err
}

// The examples double as end-to-end tests; 05 and 11 need the network, 14 rsync, and are only
// checked.
func TestExamples(t *testing.T) {
	cases := []struct {
		args []string
		want string
	}{
		// print runs only 4 times: limit stops the range early
		{[]string{"run", "../../examples/01-basics.dos"}, "found 3\nfound 6\nfound 9\nfound 12\n270"},
		{[]string{"run", "../../examples/02-shell.dos"}, "TH3,QUICK,BROWN,FOX,JUMPS,OV3R,LAZY,DOG,3ND"},
		{[]string{"run", "../../examples/02-shell.dos", "-def", "text=b a b"}, "B,A"},
		{[]string{"run", "-def", "text=x", "../../examples/02-shell.dos"}, "X"},
		{[]string{"run", "../../examples/03-subchains.dos"}, "sum of squares: 1\nsum of squares: 5\nsum of squares: 14\nsum of squares: 30"},
		{[]string{"run", "../../examples/04-defs.dos", "-def", "size=2"}, "1: 1 2\n2: 2 4"},
		{[]string{"check", "../../examples/05-curl-json.dos"}, "ok"},
		{[]string{"check", "../../examples/11-http.dos"}, "ok"},
		{[]string{"check", "../../examples/14-backup.dos"}, "ok"},
		{[]string{"check", "../../examples/sketches/curl-json.dos"}, "ok"},
		{[]string{"check", "../../examples/sketches/syntax.dos"}, "ok"},
		{[]string{"check", "../../examples/sketches/input-from-a-command.dos"}, "ok"},
		{[]string{"check", "../../examples/sketches/cleanup-previews.dos"}, "ok"},
		{[]string{"run", "../../examples/sketches/iterating-and-mapping.dos"}, "key1 = value1 (in map2: value3)\nkey2 = value2\nkey3 = value3"},
		{[]string{"run", "../../examples/06-collections.dos", "-def", "text=b a b c"}, "4 words, 3 different\nB A B C\na: 1\nb: 2\nc: 1"},
		{[]string{"run", "../../examples/07-json-yaml.dos"}, "api: 3 replicas, port 8080\nworker: 2 replicas"},
		{[]string{"run", "../../examples/10-includes.dos"}, "HELLO!, WORLD!"},
		{[]string{"run", "../../examples/10-includes.dos", "-def", "separator=\" / \""}, "HELLO! / WORLD!"},
		{[]string{"run", "../../examples/lib/text.dos"}, "<A!>\n<B!>"},
		{[]string{"run", "../../examples/08-repeat.dos"}, "rolled a 6"},
		{[]string{"run", "../../examples/04-defs.dos", "-def", "size=2"}, "1: 1 2\n2: 2 4"},
		{[]string{"check", "../../examples/05-curl-json.dos"}, "ok"},
		{[]string{"run", "../../examples/09-parallel.dos"}, "half 102\nsum 204"},
		{[]string{"run", "../../examples/12-overview.dos"}, "<hello, ada!>, <hello, linus!>"},
		{[]string{"run", "../../examples/12-overview.dos", "-def", "greeting=hi"}, "<hi, ada!>, <hi, linus!>"},
	}
	for _, c := range cases {
		got, err := defops(t, c.args...)
		if err != nil || got != c.want {
			t.Errorf("defops %s:\n got %q, %v\nwant %q", strings.Join(c.args, " "), got, err, c.want)
		}
	}
}

func TestErrors(t *testing.T) {
	for _, args := range [][]string{
		{},
		{"bogus"},
		{"r", "../../examples/01-basics.dos"}, // no short forms
		{"run"},
		{"run", "../../examples/01-basics.dos", "extra"},
		{"run", "../../examples/01-basics.dos", "-def", "undeclared=1"},
		{"run", "../../examples/01-basics.dos", "-def", "no-equals"},
		{"check", "does-not-exist.dos"},
	} {
		if _, err := defops(t, args...); err == nil {
			t.Errorf("defops %v: expected an error", args)
		}
	}
}

// TestArgs checks the overrides written after the file, name=value, and
// the arguments after --, which the constant declared as $@ takes.
func TestArgs(t *testing.T) {
	file := filepath.Join(t.TempDir(), "args.dos")
	src := "def:\n    text=\"hello\"\n    n=2\n    extra=$@\nvalues: 1\nmap: [def.text, def.n, def.extra]\n"
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		args []string
		want string
	}{
		{[]string{file}, `["hello",2,[]]`},
		{[]string{file, "text=a b", "n=5"}, `["a b",5,[]]`},
		{[]string{file, "text=x=y"}, `["x=y",2,[]]`},
		{[]string{"-def", "n=3", file, "text=z"}, `["z",3,[]]`},
		{[]string{file, "n=3", "-v=false", "text=z"}, `["z",3,[]]`},
		{[]string{file, "--", "--dry-run", "a b", "n=9"}, `["hello",2,["--dry-run","a b","n=9"]]`},
		{[]string{file, "n=4", "--"}, `["hello",4,[]]`},
		{[]string{file, `extra=["x"]`}, `["hello",2,["x"]]`},
	}
	for _, c := range cases {
		got, err := defops(t, append([]string{"run"}, c.args...)...)
		if err != nil || got != c.want {
			t.Errorf("defops run %s:\n got %q, %v\nwant %q", strings.Join(c.args, " "), got, err, c.want)
		}
	}

	plain := filepath.Join(t.TempDir(), "plain.dos")
	if err := os.WriteFile(plain, []byte("values: 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"run", file, "other.dos"}, `after the file, expected name=value to override a constant, got "other.dos"`},
		{[]string{"run", file, "1x=2"}, `1x=2: invalid name "1x"`},
		{[]string{"run", file, "nope=1"}, `unknown constant "nope"`},
		{[]string{"run", file, "n=abc"}, "n=abc: abc is not a value"},
		{[]string{"run", plain, "--", "x"}, "no constant takes the arguments after --: declare one under def: as name=$@"},
		{[]string{"check", file, "n=1"}, "expected exactly one file"},
		{[]string{"run", "--", "x"}, "expected a file"},
	} {
		_, err := defops(t, c.args...)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("defops %s: got %v, want %q", strings.Join(c.args, " "), err, c.want)
		}
	}
}

// TestOperationsDoc keeps docs/operations.md in step with the operations'
// definitions: make docs writes it.
func TestOperationsDoc(t *testing.T) {
	want, err := defops(t, "ops", "-md")
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile("../../docs/operations.md")
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(got)) != want {
		t.Error("docs/operations.md is out of date: run make docs")
	}
}

// TestStdin pipes data into defops run.
func TestStdin(t *testing.T) {
	data, err := os.ReadFile("../../examples/data/scores.csv")
	if err != nil {
		t.Fatal(err)
	}
	got, err := defopsIn(t, string(data), "run", "../../examples/13-stdin.dos")
	if want := "ada: 91 (passed)\nlinus: 47 (failed)\ngrace: 78 (passed)\nken: 50 (passed)\n3 passed, 1 failed"; err != nil || got != want {
		t.Errorf("got %q, %v; want %q", got, err, want)
	}
	_, err = defopsIn(t, "name,score\nbob;63\n", "run", "../../examples/13-stdin.dos")
	if err == nil || !strings.Contains(err.Error(), "assert: not name,score: bob;63") {
		t.Errorf("a bad line: %v", err)
	}
	if got, err := defops(t, "check", "../../examples/13-stdin.dos"); err != nil || got != "ok" {
		t.Errorf("check reads nothing: %q, %v", got, err)
	}
	tty, err := os.Open("/dev/null")
	if err != nil {
		t.Fatal(err)
	}
	defer tty.Close()
	if piped(tty) == nil {
		t.Error("/dev/null is no terminal: it is read like a pipe")
	}
}

// defopsLog runs defops and returns its stdout and stderr.
func defopsLog(t *testing.T, args ...string) (string, string, error) {
	t.Helper()
	var out, errOut bytes.Buffer
	err := run(args, strings.NewReader(""), &out, &errOut)
	return strings.TrimSpace(out.String()), errOut.String(), err
}

// TestLog checks the log levels: warnings by default, the phases with -v
// or DEFOPS_LOG=info, every item with -debug; stdout is the data only.
func TestLog(t *testing.T) {
	file := "../../examples/03-subchains.dos"
	data := "sum of squares: 1\nsum of squares: 5\nsum of squares: 14\nsum of squares: 30"
	t.Setenv(logEnv, "")

	out, log, err := defopsLog(t, "run", file)
	if err != nil || out != data || log != "" {
		t.Errorf("default: %q, %q, %v", out, log, err)
	}
	out, log, err = defopsLog(t, "run", file, "-v")
	if err != nil || out != data || !strings.HasPrefix(log, "info  load file="+file+"\n") ||
		!strings.Contains(log, "info  run n=1\n") || !strings.Contains(log, "info  finish items=4 runs=1") || strings.Contains(log, "debug") {
		t.Errorf("-v: %q, %q, %v", out, log, err)
	}
	out, log, err = defopsLog(t, "run", "-debug", file)
	if err != nil || out != data || !strings.Contains(log, " debug item line=") || !strings.Contains(log, " info  finish ") {
		t.Errorf("-debug: %q, %q, %v", out, log, err)
	}
	t.Setenv(logEnv, "info")
	if _, log, err = defopsLog(t, "check", file); err != nil || !strings.Contains(log, "info  compiled ") || strings.Contains(log, "debug") {
		t.Errorf("%s=info: %q, %v", logEnv, log, err)
	}
	t.Setenv(logEnv, "loud")
	if _, _, err = defopsLog(t, "run", file); err == nil || !strings.Contains(err.Error(), "warn, info or debug") {
		t.Errorf("%s=loud: %v", logEnv, err)
	}
	t.Setenv(logEnv, "")

	// a failing run logs where it failed, and still ends with one error
	path := filepath.Join(t.TempDir(), "fail.dos")
	if err := os.WriteFile(path, []byte("values: 1\nassert: predicate = it > 1; message = \"too small\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, log, err = defopsLog(t, "run", path, "-v")
	if err == nil || err.Error() != "line 2: assert: too small" || !strings.Contains(log, `info  fail phase=run items=0 runs=1 `) {
		t.Errorf("failing: %q, %v", log, err)
	}
	if _, log, _ = defopsLog(t, "run", path); log != "" {
		t.Errorf("a failing run logs nothing by default: %q", log)
	}
}

// TestLogNotes checks that run warns of notes on stderr, and check writes
// them to stdout, as before.
func TestLogNotes(t *testing.T) {
	t.Setenv(logEnv, "")
	path := filepath.Join(t.TempDir(), "note.dos")
	if err := os.WriteFile(path, []byte("values: \"a b\"\nsidechain: w\n    split\nmap: w\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, log, err := defopsLog(t, "run", path)
	if err != nil || out != "a\nb" || !strings.HasPrefix(log, "warn  note file="+path+" line=2 text=\"sidechain w may give") {
		t.Errorf("run: %q, %q, %v", out, log, err)
	}
	out, log, err = defopsLog(t, "check", path)
	if err != nil || !strings.HasPrefix(out, "note: "+path+": line 2: sidechain w") || log != "" {
		t.Errorf("check: %q, %q, %v", out, log, err)
	}
}

func TestLogValue(t *testing.T) {
	for in, want := range map[string]string{
		"":          `""`,
		"plain":     "plain",
		`["a","b"]`: `["a","b"]`,
		"a b":       `"a b"`,
		"a\nb":      `"a\nb"`,
	} {
		if got := logValue(in); got != want {
			t.Errorf("logValue(%q) = %s, want %s", in, got, want)
		}
	}
}

// TestRequired checks constants declared without a value: run lists the
// missing ones, cli asks for them.
func TestRequired(t *testing.T) {
	file := filepath.Join(t.TempDir(), "req.dos")
	src := "def:\n    # the folder to back up\n    src\n    dest\n    keep=3\nvalues: 1\nmap: [def.src, def.dest, def.keep]\n"
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := defops(t, "run", file)
	if err == nil || !strings.Contains(err.Error(), "these constants have no value: give each after the file, name=<value>\n  src: the folder to back up\n  dest") {
		t.Errorf("run without them: %v", err)
	}
	_, err = defops(t, "run", file, "src=a")
	if err == nil || !strings.Contains(err.Error(), "the constant dest has no value: give it after the file, dest=<value>") {
		t.Errorf("run without one: %v", err)
	}
	got, err := defops(t, "run", file, "src=/home/", `dest="a b"`, "-def", "keep=4")
	if err != nil || got != `["/home/","a b",4]` {
		t.Errorf("run with them: %q, %v", got, err)
	}
	if got, err := defops(t, "check", file); err != nil || got != "ok" {
		t.Errorf("check: %q, %v", got, err)
	}

	// cli asks, again after an empty answer
	var asked []string
	answers := []string{"", "/src", "12"}
	ask := func(_ context.Context, q string) (string, error) {
		asked = append(asked, q)
		a := answers[0]
		answers = answers[1:]
		return a, nil
	}
	p, err := newEngine(file, op.Env{}).LoadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	values := map[string]any{}
	if err := askMissing(context.Background(), p, values, ask); err != nil {
		t.Fatal(err)
	}
	want := []string{"src (the folder to back up): ", "src (the folder to back up): ", "dest: "}
	if !reflect.DeepEqual(asked, want) || values["src"] != "/src" || values["dest"] != "12" {
		t.Errorf("asked %q, got %v", asked, values)
	}
}
