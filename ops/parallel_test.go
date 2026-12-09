package ops_test

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/mrechtien/fluent-shell-commands/engine"
	"github.com/mrechtien/fluent-shell-commands/op"
	"github.com/mrechtien/fluent-shell-commands/ops"
	"github.com/mrechtien/fluent-shell-commands/stream"
)

func TestParallel(t *testing.T) {
	cases := []struct{ name, src, want string }{
		{"lanes", "range: 1..100\nparallel: 4\nmap: it * 2\nmerge\nsum", "10100"},
		{"a terminal runs per lane", "range: 1..100\nparallel: 4\ncount\nmerge\nsum", "100"},
		{"one result per lane", "range: 1..100\nparallel: 4\ncount\nmerge\ncount", "4"},
		{"without merge, up to the end", "range: 1..10\nparallel: 3\nmap: it * 10\nmerge\nsort", "10|20|30|40|50|60|70|80|90|100"},
		{"implicit merge", "range: 1..5\nparallel: 3\nmap: -it", ""},
		{"one lane", "range: 1..5\nparallel: 1\nmap: it * 2\nmerge", "2|4|6|8|10"},
		{"branches get every item", "range: 1..3\nparallel:\n    map: it * 10\n    map: it * 100\n        map: it + 1\nmerge\nsort", "10|20|30|101|201|301"},
		{"steps after branches run per branch", "range: 1..2\nparallel:\n    map: it * 10\n    map: -it\nmap: it + 1\nmerge\nsort", "-1|0|11|21"},
		{"branches with their number", "range: 1..2\nparallel: 2\n    map: it\n    map: it * 10\nmerge\nsum", "33"},
		{"branches one after the other", "range: 1..3\nparallel: 1\n    map: it * 10\n    map: it * 100\nmerge", "10|20|30|100|200|300"},
		{"lanes see ctx per item", "range: 1..50\nset: ctx.x = it\nparallel: 4\nmap: ctx.x == it\nmerge\nallMatch: it", "true"},
		{"lanes change only their copy", "set: ctx.n = 0\nrange: 1..5\nparallel: 2\nset: ctx.n = 99\nmerge\nmap: ctx.n\ndistinct", "0"},
		{"downstream stops the lanes", "range: 1..1000000\nparallel: 4\nmap: it\nmerge\nlimit: 3\ncount", "3"},
		{"a lane that stops", "range: 1..100\nparallel: 2\nlimit: 1\nmerge\ncount", "2"},
		{"all is the default", "range: 1..100\nparallel:\n    map: it\n    map: it\nmerge\ncount", "200"},
		{"all", "range: 1..100\nparallel: all\n    map: it\n    map: it\nmerge\ncount", "200"},
		{"single", "range: 1..100\nparallel: single\n    map: it\n    map: it * 1000\nmerge\nmap: it % 1000 == 0 ? it / 1000 : it\nsort\ndistinct\ncount", "100"},
		{"single gives each item once", "range: 1..100\nparallel: 2; single\n    map: it\n    map: it\nmerge\nsum", "5050"},
		{"single one by one", "range: 1..5\nparallel: single; 1\n    map: 'a' + str(it)\n    map: 'b' + str(it)\nmerge", "a1|a3|a5|b2|b4"},
		{"single without branches", "range: 1..10\nparallel: 3; single\nmerge\nsum", "55"},
		{"routing with filter", "values: 1; 2; 3; 4; 5; 6\nparallel: all\n    filter: it % 2 == 0\n        map: 'even ' + str(it)\n    filter: it % 2 == 1\n        map: 'odd ' + str(it)\nmerge\nsort\njoin", "even 2, even 4, even 6, odd 1, odd 3, odd 5"},
		{"routing with select", "fromjson: {\"users\": [{\"name\": \"ann\"}, {\"name\": \"bob\"}], \"orders\": [{\"id\": 7}]}\nparallel: all\n    select: .users[].name\n        map: 'user ' + it\n    select: .orders[].id\n        map: 'order ' + str(it)\nmerge\nsort\njoin", "order 7, user ann, user bob"},
		{"nested blocks", "range: 1..4\nparallel: 2\nmap: it * 2\nparallel: 3\nmap: it + 1\nmerge\nmap: it * 10\nmerge\nsum", "240"},
		{"in a sub-chain", "range: 1..2\n    parallel: 2\n    map: it * 10\nsum", "30"},
		{"merge with a sub-chain", "range: 1..3\nparallel: 2\nmap: it\nmerge\n    map: it * 2\nsum", "12"},
	}
	for _, c := range cases {
		got, err := run(t, ops.Registry(), c.src, nil)
		if c.name == "implicit merge" {
			if err != nil || len(strings.Split(got, "|")) != 5 {
				t.Errorf("%s: got %q, %v", c.name, got, err)
			}
			continue
		}
		if err != nil || got != c.want {
			t.Errorf("%s: got %q, %v, want %q", c.name, got, err, c.want)
		}
	}
}

func TestParallelRunsAtOnce(t *testing.T) {
	began := time.Now()
	got, err := run(t, ops.Registry(), "range: 1..4\nparallel: 4\nexec: sleep 0.3; echo $it\nmerge\nsum: int(it)", nil)
	if took := time.Since(began); err != nil || got != "10" || took > 900*time.Millisecond {
		t.Fatalf("got %q, %v in %v", got, err, took)
	}
	began = time.Now()
	got, err = run(t, ops.Registry(), "values: x\nparallel:\n    exec: sleep 0.3; echo a\n    exec: sleep 0.3; echo b\n    exec: sleep 0.3; echo c\nmerge\nsort\njoin", nil)
	if took := time.Since(began); err != nil || got != "a, b, c" || took > 900*time.Millisecond {
		t.Fatalf("got %q, %v in %v", got, err, took)
	}
}

func TestParallelSingleSpreads(t *testing.T) {
	// a busy branch takes no item: the next goes to a free one
	began := time.Now()
	got, err := run(t, ops.Registry(), "values: 1; 2\nparallel: single\n    exec: sleep 0.3; echo a\n    exec: sleep 0.3; echo b\nmerge\nsort\njoin", nil)
	if took := time.Since(began); err != nil || got != "a, b" || took > 550*time.Millisecond {
		t.Fatalf("got %q, %v in %v", got, err, took)
	}
}

func TestParallelErrors(t *testing.T) {
	_, err := run(t, ops.Registry(), "range: 1..20\nparallel: 3\nmap: it == 7 ? it.x : it\nmerge", nil)
	if err == nil || !strings.HasPrefix(err.Error(), "line 3: map:") {
		t.Errorf("a lane's error ends the run: %v", err)
	}
	_, err = run(t, ops.Registry(), "range: 1..5\nmap: it == 3 ? it.x : it\nparallel: 2\nmap: it\nmerge", nil)
	if err == nil || !strings.HasPrefix(err.Error(), "line 2: map:") {
		t.Errorf("an error before the lanes ends the run: %v", err)
	}
	cases := map[string]string{
		"no lanes":             "range: 1..2\nparallel",
		"zero lanes":           "range: 1..2\nparallel: 0",
		"bad lanes":            "range: 1..2\nparallel: many",
		"wrong branch count":   "range: 1..2\nparallel: 3\n    map: it\n    map: it",
		"merge alone":          "range: 1..2\nmerge",
		"merge twice":          "range: 1..2\nparallel: 2\nmerge\nmerge",
		"merge with values":    "range: 1..2\nparallel: 2\nmerge: x",
		"merge in a branch":    "range: 1..2\nparallel:\n    map: it\n    merge",
		"merge one level out":  "range: 1..2\n    parallel: 2\n    map: it\nmerge",
		"bad step in a lane":   "range: 1..2\nparallel: 2\nmap: x",
		"all without branches": "range: 1..2\nparallel: 2; all",
		"single and all":       "range: 1..2\nparallel: single; all\n    map: it\n    map: it",
		"two numbers":          "range: 1..2\nparallel: 2; 3",
		"unknown mode":         "range: 1..2\nparallel: some\n    map: it\n    map: it",
		"mode on a value line": "range: 1..2\nparallel:\n    - single\n    map: it",
	}
	for name, src := range cases {
		if _, err := run(t, ops.Registry(), src, nil); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

func TestParallelPrintAndCancel(t *testing.T) {
	var out bytes.Buffer
	p, err := engine.New(ops.Registry(), op.Env{Stdout: &out, Stderr: &bytes.Buffer{}}).Load("range: 1..200\nparallel: 8\nprint\nmerge\ncount")
	if err != nil {
		t.Fatal(err)
	}
	s, err := p.Stream(nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := stream.Collect(context.Background(), s); err != nil || strings.Count(out.String(), "\n") != 200 {
		t.Fatalf("%v, %d lines", err, strings.Count(out.String(), "\n"))
	}

	p, err = engine.New(ops.Registry(), op.Env{Stdout: &out, Stderr: &bytes.Buffer{}}).Load("range: 1..10\nparallel: 4\npause: 60000\nmerge")
	if err != nil {
		t.Fatal(err)
	}
	s, _ = p.Stream(nil)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	began := time.Now()
	if _, err := stream.Collect(ctx, s); err == nil || time.Since(began) > time.Second {
		t.Fatalf("cancelling stops the lanes: %v after %v", err, time.Since(began))
	}
}

func TestRepeatIfInALane(t *testing.T) {
	line, file := counter(t)
	got, err := run(t, ops.Registry(), line+"\nparallel: 2\nrepeatIf: int(it) < 3; max=5\nmerge", nil)
	if err != nil || got != "3" || runs(t, file) != "3" {
		t.Fatalf("got %q, %v after %s runs", got, err, runs(t, file))
	}
}
