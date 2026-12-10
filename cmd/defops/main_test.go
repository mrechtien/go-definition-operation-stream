package main

import (
	"bytes"
	"os"
	"strings"
	"testing"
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

// The examples double as end-to-end tests; 05 and 11 need the network and are only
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
