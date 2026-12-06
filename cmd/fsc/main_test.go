package main

import (
	"bytes"
	"strings"
	"testing"
)

func fsc(t *testing.T, args ...string) (string, error) {
	t.Helper()
	var out, errOut bytes.Buffer
	err := run(args, &out, &errOut)
	return strings.TrimSpace(out.String()), err
}

// The examples double as end-to-end tests; 05 needs the network and is only
// checked.
func TestExamples(t *testing.T) {
	cases := []struct {
		args []string
		want string
	}{
		// print runs only 4 times: limit stops the range early
		{[]string{"run", "../../examples/01-basics.fsc"}, "found 3\nfound 6\nfound 9\nfound 12\n270"},
		{[]string{"run", "../../examples/02-shell.fsc"}, "TH3,QUICK,BROWN,FOX,JUMPS,OV3R,LAZY,DOG,3ND"},
		{[]string{"run", "../../examples/02-shell.fsc", "-def", "text=b a b"}, "B,A"},
		{[]string{"run", "-def", "text=x", "../../examples/02-shell.fsc"}, "X"},
		{[]string{"run", "../../examples/03-subchains.fsc"}, "sum of squares: 1\nsum of squares: 5\nsum of squares: 14\nsum of squares: 30"},
		{[]string{"run", "../../examples/04-defs.fsc", "-def", "size=2"}, "1: 1 2\n2: 2 4"},
		{[]string{"check", "../../examples/05-curl-json.fsc"}, "ok"},
	}
	for _, c := range cases {
		got, err := fsc(t, c.args...)
		if err != nil || got != c.want {
			t.Errorf("fsc %s:\n got %q, %v\nwant %q", strings.Join(c.args, " "), got, err, c.want)
		}
	}
}

func TestErrors(t *testing.T) {
	for _, args := range [][]string{
		{},
		{"bogus"},
		{"run"},
		{"run", "../../examples/01-basics.fsc", "extra"},
		{"run", "../../examples/01-basics.fsc", "-def", "undeclared=1"},
		{"run", "../../examples/01-basics.fsc", "-def", "no-equals"},
		{"check", "does-not-exist.fsc"},
	} {
		if _, err := fsc(t, args...); err == nil {
			t.Errorf("fsc %v: expected an error", args)
		}
	}
}
