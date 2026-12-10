package ops_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mrechtien/go-definition-operation-stream/engine"
	"github.com/mrechtien/go-definition-operation-stream/eval"
	"github.com/mrechtien/go-definition-operation-stream/op"
	"github.com/mrechtien/go-definition-operation-stream/ops"
	"github.com/mrechtien/go-definition-operation-stream/stream"
)

// runIn runs src with dir as the document's folder.
func runIn(t *testing.T, dir, src string) (string, error) {
	t.Helper()
	p, err := engine.New(ops.Registry(), op.Env{Dir: dir, Stdout: &bytes.Buffer{}, Stderr: &bytes.Buffer{}}).Load(src)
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

func TestToYAML(t *testing.T) {
	got, err := run(t, ops.Registry(), "values: {\"b\": [1, 2], \"a\": \"x\"}\ntoyaml", nil)
	if want := "a: x\nb:\n  - 1\n  - 2"; err != nil || got != want {
		t.Errorf("got %q, %v; want %q", got, err, want)
	}
	// and back
	got, err = run(t, ops.Registry(), "values: {\"b\": [1, 2], \"a\": \"x\"}\ntoyaml\nfromyaml\ntojson", nil)
	if want := `{"a":"x","b":[1,2]}`; err != nil || got != want {
		t.Errorf("round trip: got %q, %v", got, err)
	}
}

// TestWrite checks write's three ways, as read reads them, and that the
// items pass on.
func TestWrite(t *testing.T) {
	dir := t.TempDir()
	src := `values: {"name": "a", "n": 1}; {"name": "b", "n": 2}
write: path = "{{it.name}}.json"
peek
    map: it.name
    write: path = "names.csv"; separator = ", "
map: it.n
write: path = "n.txt"; lines = true
`
	for run := 0; run < 2; run++ { // a second run starts the files afresh
		got, err := runIn(t, dir, src)
		if err != nil || got != "1|2" {
			t.Fatalf("run %d: got %q, %v", run, got, err)
		}
	}
	for file, want := range map[string]string{
		"a.json":    `{"n":1,"name":"a"}`,
		"b.json":    `{"n":2,"name":"b"}`,
		"names.csv": "a, b",
		"n.txt":     "1\n2\n",
	} {
		if b, err := os.ReadFile(filepath.Join(dir, file)); err != nil || string(b) != want {
			t.Errorf("%s: %q, %v; want %q", file, b, err, want)
		}
	}
	// what write writes, read reads back
	got, err := runIn(t, dir, "read: path = \"n.txt\"; lines = true\nmap: int(it) * 10\ncollect")
	if err != nil || got != "[10,20]" {
		t.Errorf("read back lines: %q, %v", got, err)
	}
	got, err = runIn(t, dir, "read: path = \"names.csv\"; separator = \", \"")
	if err != nil || got != "a|b" {
		t.Errorf("read back parts: %q, %v", got, err)
	}

	errs := map[string]string{
		"no path":         "values: 1\nwrite: lines = true",
		"both":            "values: 1\nwrite: path = \"x\"; lines = true; separator = \",\"",
		"empty separator": "values: 1\nwrite: path = \"x\"; separator = \"\"",
		"no directory":    "values: 1\nwrite: path = \"missing/x.txt\"",
	}
	want := map[string]string{
		"no path":         "missing param path",
		"both":            "lines and separator exclude each other",
		"empty separator": "expected a non-empty string",
		"no directory":    "no such file or directory",
	}
	for name, src := range errs {
		if _, err := runIn(t, dir, src); err == nil || !strings.Contains(err.Error(), want[name]) {
			t.Errorf("%s: %v, want %q", name, err, want[name])
		}
	}
}
