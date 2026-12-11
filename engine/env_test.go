package engine_test

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/mrechtien/go-defops/engine"
	"github.com/mrechtien/go-defops/op"
	"github.com/mrechtien/go-defops/ops"
	"github.com/mrechtien/go-defops/stream"
)

// TestEnvDefaults checks that a constant read from an environment variable
// takes its default when the variable is unset or empty, and that its text
// is a string unless the default is of another kind.
func TestEnvDefaults(t *testing.T) {
	env := map[string]string{"PORT": "9000", "EMPTY": ""}
	lookup := func(k string) (string, bool) { v, ok := env[k]; return v, ok }
	src := "def:\n    port=${PORT:8080}\n    host=${HOST:\"localhost\"}\n    big=${BIG:1000}\n    empty=${EMPTY:7}\n    plain=$PORT\nvalues: 1"
	p, err := engine.New(ops.Registry(), op.Env{LookupEnv: lookup}).Load(src)
	if err != nil {
		t.Fatal(err)
	}
	defs, err := p.Defs(context.Background(), nil)
	want := map[string]any{"port": 9000, "host": "localhost", "big": 1000, "empty": 7, "plain": "9000"}
	if err != nil || !reflect.DeepEqual(defs, want) {
		t.Errorf("got %v, %v; want %v", defs, err, want)
	}

	env["PORT"] = "http"
	p, err = engine.New(ops.Registry(), op.Env{LookupEnv: lookup}).Load("def:\n    port=${PORT:8080}\nvalues: 1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Defs(context.Background(), nil); err == nil || !strings.Contains(err.Error(), "environment variable PORT: http is not a value") {
		t.Errorf("a number default wants a number: %v", err)
	}

	p, err = engine.New(ops.Registry(), op.Env{LookupEnv: lookup}).Load("def:\n    host=$HOST\nvalues: 1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Defs(context.Background(), nil); err == nil || !strings.Contains(err.Error(), "HOST is not set; ${HOST:<default>}") {
		t.Errorf("unset without default: %v", err)
	}
}

// TestOverride checks that a -def override is read the way the constant it
// overrides is declared.
func TestOverride(t *testing.T) {
	src := "def:\n    s=\"x\"\n    n=1\n    b=false\n    l=[1]\n    e=def.n + 1\n    port=${PORT:8080}\nvalues: 1"
	p, err := engine.New(ops.Registry(), op.Env{LookupEnv: func(string) (string, bool) { return "", false }}).Load(src)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name, text string
		want       any
	}{
		{"s", "1.10", "1.10"},
		{"s", "a b", "a b"},
		{"s", `"a b"`, "a b"},
		{"n", "2.5", 2.5},
		{"b", "true", true},
		{"l", "[1, 2]", []any{1.0, 2.0}},
		{"e", "7", 7},
		{"e", `"seven"`, "seven"},
		{"port", "9000", 9000},
	}
	for _, c := range cases {
		if got, err := p.Override(c.name, c.text); err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("-def %s=%s: got %#v, %v; want %#v", c.name, c.text, got, err, c.want)
		}
	}
	for _, c := range [][2]string{{"n", "abc"}, {"n", `"1"`}, {"b", "yes"}, {"e", "seven"}, {"port", "http"}, {"nope", "1"}} {
		if got, err := p.Override(c[0], c[1]); err == nil {
			t.Errorf("-def %s=%s: got %#v, want an error", c[0], c[1], got)
		}
	}
}

// TestFileFunctionsReadTheDocumentsFolder checks that the file functions of
// expressions read relative paths against the folder of the document (Dir),
// in the chain, in constants and in a switch's cases.
func TestFileFunctionsReadTheDocumentsFolder(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "here.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	src := "def:\n    found=isFile(\"here.txt\")\nvalues: \"here.txt\"; \"gone.txt\"\nswitch\n    case: exists(it)\n        map: [it, def.found, glob(\"*.txt\")]\n    default\n        map: \"no \" + it"
	p, err := engine.New(ops.Registry(), op.Env{Dir: dir}).Load(src)
	if err != nil {
		t.Fatal(err)
	}
	s, err := p.Stream(nil)
	if err != nil {
		t.Fatal(err)
	}
	items, err := stream.Collect(context.Background(), s)
	if err != nil || len(items) != 2 {
		t.Fatalf("got %v, %v", items, err)
	}
	want := []any{[]any{"here.txt", true, []any{"here.txt"}}, "no gone.txt"}
	for i, it := range items {
		if !reflect.DeepEqual(it.Value, want[i]) {
			t.Errorf("item %d: got %#v, want %#v", i, it.Value, want[i])
		}
	}
	defs, err := p.Defs(context.Background(), nil)
	if err != nil || defs["found"] != true {
		t.Errorf("a constant: got %v, %v", defs, err)
	}
}
