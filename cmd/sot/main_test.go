package main

import (
	"bytes"
	"strings"
	"testing"
)

func sot(t *testing.T, args ...string) (string, error) {
	t.Helper()
	var out, errOut bytes.Buffer
	err := run(args, &out, &errOut)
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
		{[]string{"run", "../../examples/01-basics.sot"}, "found 3\nfound 6\nfound 9\nfound 12\n270"},
		{[]string{"run", "../../examples/02-shell.sot"}, "TH3,QUICK,BROWN,FOX,JUMPS,OV3R,LAZY,DOG,3ND"},
		{[]string{"run", "../../examples/02-shell.sot", "-def", "text=b a b"}, "B,A"},
		{[]string{"run", "-def", "text=x", "../../examples/02-shell.sot"}, "X"},
		{[]string{"run", "../../examples/03-subchains.sot"}, "sum of squares: 1\nsum of squares: 5\nsum of squares: 14\nsum of squares: 30"},
		{[]string{"run", "../../examples/04-defs.sot", "-def", "size=2"}, "1: 1 2\n2: 2 4"},
		{[]string{"check", "../../examples/05-curl-json.sot"}, "ok"},
		{[]string{"check", "../../examples/11-http.sot"}, "ok"},
		{[]string{"check", "../../examples/sketches/curl-json.sot"}, "ok"},
		{[]string{"check", "../../examples/sketches/syntax.sot"}, "ok"},
		{[]string{"check", "../../examples/sketches/input-from-a-command.sot"}, "ok"},
		{[]string{"check", "../../examples/sketches/cleanup-previews.sot"}, "ok"},
		{[]string{"run", "../../examples/sketches/iterating-and-mapping.sot"}, "key1 = value1 (in map2: value3)\nkey2 = value2\nkey3 = value3"},
		{[]string{"run", "../../examples/06-collections.sot", "-def", "text=b a b c"}, "4 words, 3 different\nB A B C\na: 1\nb: 2\nc: 1"},
		{[]string{"run", "../../examples/07-json-yaml.sot"}, "api: 3 replicas, port 8080\nworker: 2 replicas"},
		{[]string{"run", "../../examples/10-includes.sot"}, "HELLO!, WORLD!"},
		{[]string{"run", "../../examples/10-includes.sot", "-def", "separator=\" / \""}, "HELLO! / WORLD!"},
		{[]string{"run", "../../examples/lib/text.sot"}, "<A!>\n<B!>"},
		{[]string{"run", "../../examples/08-repeat.sot"}, "rolled a 6"},
		{[]string{"r", "../../examples/04-defs.sot", "-def", "size=2"}, "1: 1 2\n2: 2 4"},
		{[]string{"c", "../../examples/05-curl-json.sot"}, "ok"},
		{[]string{"run", "../../examples/09-parallel.sot"}, "half 102\nsum 204"},
		{[]string{"run", "../../examples/12-overview.sot"}, "<hello, ada!>, <hello, linus!>"},
		{[]string{"run", "../../examples/12-overview.sot", "-def", "greeting=hi"}, "<hi, ada!>, <hi, linus!>"},
	}
	for _, c := range cases {
		got, err := sot(t, c.args...)
		if err != nil || got != c.want {
			t.Errorf("sot %s:\n got %q, %v\nwant %q", strings.Join(c.args, " "), got, err, c.want)
		}
	}
}

func TestShortCommands(t *testing.T) {
	for _, short := range [][2]string{{"o", "ops"}, {"h", "help"}} {
		got, err := sot(t, short[0])
		want, _ := sot(t, short[1])
		if err != nil || got != want || got == "" {
			t.Errorf("sot %s: got %q, %v", short[0], got, err)
		}
	}
}

func TestErrors(t *testing.T) {
	for _, args := range [][]string{
		{},
		{"bogus"},
		{"run"},
		{"run", "../../examples/01-basics.sot", "extra"},
		{"run", "../../examples/01-basics.sot", "-def", "undeclared=1"},
		{"run", "../../examples/01-basics.sot", "-def", "no-equals"},
		{"check", "does-not-exist.sot"},
	} {
		if _, err := sot(t, args...); err == nil {
			t.Errorf("sot %v: expected an error", args)
		}
	}
}
