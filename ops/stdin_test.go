package ops_test

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/mrechtien/go-defops/engine"
	"github.com/mrechtien/go-defops/eval"
	"github.com/mrechtien/go-defops/op"
	"github.com/mrechtien/go-defops/ops"
	"github.com/mrechtien/go-defops/stream"
)

// runStdin runs src with in piped in; nil is nothing piped in.
func runStdin(t *testing.T, src string, in *string) (string, error) {
	t.Helper()
	env := op.Env{Stdout: &bytes.Buffer{}, Stderr: &bytes.Buffer{}}
	if in != nil {
		env.Stdin = strings.NewReader(*in)
	}
	p, err := engine.New(ops.Registry(), env).Load(src)
	if err != nil {
		return "", err
	}
	s, err := p.Stream(nil)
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

func TestStdin(t *testing.T) {
	in := "a\nb\r\nc\n"
	cases := []struct{ name, src, want string }{
		{"all of it", "stdin", "a\nb\r\nc\n"},
		{"lines", "stdin: lines = true", "a|b|c"},
		{"parts", "stdin: separator = \"\\n\"", "a|b\r|c"},
		{"limit stops reading", "stdin: lines = true\nlimit: 2", "a|b"},
		{"then the chain", "stdin: lines = true\nmap: upper(it)\njoin: \"\"", "ABC"},
	}
	for _, c := range cases {
		if got, err := runStdin(t, c.src, &in); err != nil || got != c.want {
			t.Errorf("%s: got %q, %v; want %q", c.name, got, err, c.want)
		}
	}
	empty := ""
	if got, err := runStdin(t, "stdin: lines = true\ncount", &empty); err != nil || got != "0" {
		t.Errorf("empty input: got %q, %v", got, err)
	}
	fails := []struct {
		name, src string
		in        *string
		msg       string
	}{
		{"nothing piped in", "stdin", nil, "line 1: stdin: nothing is piped in here"},
		{"read once", "values: 1; 2\nstdin: lines = true", &in, "read already in this run"},
		{"lines and separator", "stdin: lines = true; separator = \",\"", &in, "exclude each other"},
	}
	for _, c := range fails {
		_, err := runStdin(t, c.src, c.in)
		if err == nil || !strings.Contains(err.Error(), c.msg) {
			t.Errorf("%s: got %v, want %q", c.name, err, c.msg)
		}
	}
}
