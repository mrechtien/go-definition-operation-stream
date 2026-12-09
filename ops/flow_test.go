package ops_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mrechtien/fluent-shell-commands/engine"
	"github.com/mrechtien/fluent-shell-commands/op"
	"github.com/mrechtien/fluent-shell-commands/ops"
	"github.com/mrechtien/fluent-shell-commands/stream"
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
	got, err := run(t, ops.Registry(), "values: a\n    "+line+"\n    repeatIf: predicate = int(it) < 2; max = 3\nmap: it", nil)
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
	if got, err := run(t, ops.Registry(), `values: 1`+"\npause: \"0\"", nil); err != nil || got != "1" {
		t.Fatalf("got %q, %v", got, err)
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
