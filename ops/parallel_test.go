package ops_test

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/mrechtien/go-definition-operation-stream/engine"
	"github.com/mrechtien/go-definition-operation-stream/op"
	"github.com/mrechtien/go-definition-operation-stream/ops"
	"github.com/mrechtien/go-definition-operation-stream/stream"
)

func TestParallel(t *testing.T) {
	cases := []struct{ name, src, want string }{
		{"lanes", "range: 1..100\nparallel: lanes = 4\n    map: it * 2\nsum", "10100"},
		{"an aggregate runs per lane", "range: 1..100\nparallel: lanes = 4\n    count\nsum", "100"},
		{"one result per lane", "range: 1..100\nparallel: lanes = 4\n    count\ncount", "4"},
		{"several steps in a lane", "range: 1..10\nparallel: lanes = 3\n    map: it * 10\n    map: it + 1\nsort", "11|21|31|41|51|61|71|81|91|101"},
		{"one lane", "range: 1..5\nparallel: lanes = 1\n    map: it * 2", "2|4|6|8|10"},
		{"lanes see ctx per item", "range: 1..50\nset: ctx.x = it\nparallel: lanes = 4\n    map: ctx.x == it\nallMatch: it", "true"},
		{"lanes change only their copy", "set: ctx.n = 0\nrange: 1..5\nparallel: lanes = 2\n    set: ctx.n = 99\nmap: ctx.n\ndistinct", "0"},
		{"downstream stops the lanes", "range: 1..1000000\nparallel: lanes = 4\n    map: it\nlimit: 3\ncount", "3"},
		{"a lane that stops", "range: 1..100\nparallel: lanes = 2\n    limit: 1\ncount", "2"},
		{"nested", "range: 1..4\nparallel: lanes = 2\n    map: it * 2\n    parallel: lanes = 3\n        map: it + 1\n    map: it * 10\nsum", "240"},
		{"in a sub-chain", "range: 1..2\n    parallel: lanes = 2\n        map: it * 10\nsum", "30"},
		{"a lane's step with a sub-chain", "range: 1..3\nparallel: lanes = 2\n    values: 1; 2\n        map: it * 10\nsum", "90"},
		{"branches get every item", "range: 1..3\nfanout:\n    map: it * 10\n    map: it * 100\n        map: it + 1\nsort", "10|20|30|101|201|301"},
		{"all is the default", "range: 1..100\nfanout:\n    map: it\n    map: it\ncount", "200"},
		{"all", "range: 1..100\nfanout: receivers = \"all\"\n    map: it\n    map: it\ncount", "200"},
		{"single", "range: 1..100\nfanout: receivers = \"single\"\n    map: it\n    map: it * 1000\nmap: it % 1000 == 0 ? it / 1000 : it\nsort\ndistinct\ncount", "100"},
		{"single gives each item once", "range: 1..100\nfanout: receivers = \"single\"\n    map: it\n    map: it\nsum", "5050"},
		{"branches one after the other", "range: 1..3\nfanout: sequential = true\n    map: it * 10\n    map: it * 100", "10|20|30|100|200|300"},
		{"single one by one", "range: 1..5\nfanout: receivers = \"single\"; sequential = true\n    map: 'a' + str(it)\n    map: 'b' + str(it)", "a1|a3|a5|b2|b4"},
		{"routing with filter", "values: 1; 2; 3; 4; 5; 6\nfanout:\n    filter: it % 2 == 0\n        map: 'even ' + str(it)\n    filter: it % 2 == 1\n        map: 'odd ' + str(it)\nsort\njoin", "even 2, even 4, even 6, odd 1, odd 3, odd 5"},
		{"routing with select", "fromJSON: {\"users\": [{\"name\": \"ann\"}, {\"name\": \"bob\"}], \"orders\": [{\"id\": 7}]}\nfanout:\n    select: .users[].name\n        map: 'user ' + it\n    select: .orders[].id\n        map: 'order ' + str(it)\nsort\njoin", "order 7, user ann, user bob"},
		{"parallel in a branch", "range: 1..4\nfanout:\n    parallel: lanes = 2\n        map: it\n    map: -it\nsum", "0"},
	}
	for _, c := range cases {
		got, err := run(t, ops.Registry(), c.src, nil)
		if err != nil || got != c.want {
			t.Errorf("%s: got %q, %v, want %q", c.name, got, err, c.want)
		}
	}
}

func TestParallelRunsAtOnce(t *testing.T) {
	began := time.Now()
	got, err := run(t, ops.Registry(), "range: 1..4\nparallel: lanes = 4\n    exec: sleep 0.3; echo $it\nsum: int(it)", nil)
	if took := time.Since(began); err != nil || got != "10" || took > 900*time.Millisecond {
		t.Fatalf("got %q, %v in %v", got, err, took)
	}
	began = time.Now()
	got, err = run(t, ops.Registry(), "values: \"x\"\nfanout:\n    exec: sleep 0.3; echo a\n    exec: sleep 0.3; echo b\n    exec: sleep 0.3; echo c\nsort\njoin", nil)
	if took := time.Since(began); err != nil || got != "a, b, c" || took > 900*time.Millisecond {
		t.Fatalf("got %q, %v in %v", got, err, took)
	}
}

func TestParallelSingleSpreads(t *testing.T) {
	// a busy branch takes no item: the next goes to a free one
	began := time.Now()
	got, err := run(t, ops.Registry(), "values: 1; 2\nfanout: receivers = \"single\"\n    exec: sleep 0.3; echo a\n    exec: sleep 0.3; echo b\nsort\njoin", nil)
	if took := time.Since(began); err != nil || got != "a, b" || took > 550*time.Millisecond {
		t.Fatalf("got %q, %v in %v", got, err, took)
	}
}

func TestParallelErrors(t *testing.T) {
	_, err := run(t, ops.Registry(), "range: 1..20\nparallel: lanes = 3\n    map: it == 7 ? it.x : it", nil)
	if err == nil || !strings.HasPrefix(err.Error(), "line 3: map:") {
		t.Errorf("a lane's error ends the run: %v", err)
	}
	_, err = run(t, ops.Registry(), "range: 1..5\nmap: it == 3 ? it.x : it\nparallel: lanes = 2\n    map: it", nil)
	if err == nil || !strings.HasPrefix(err.Error(), "line 2: map:") {
		t.Errorf("an error before the lanes ends the run: %v", err)
	}
	cases := map[string]string{
		"no lanes":              "range: 1..2\nparallel\n    map: it",
		"zero lanes":            "range: 1..2\nparallel: lanes = 0\n    map: it",
		"computed lanes":        "range: 1..2\nparallel: lanes = it\n    map: it",
		"bad lanes":             "range: 1..2\nparallel: many\n    map: it",
		"no steps":              "range: 1..2\nparallel: lanes = 2",
		"receivers on parallel": "range: 1..2\nparallel: lanes = 2; receivers = \"all\"\n    map: it",
		"bad step in a lane":    "range: 1..2\nparallel: lanes = 2\n    map: x",
		"no branches":           "range: 1..2\nfanout",
		"lanes on fanout":       "range: 1..2\nfanout: lanes = 2\n    map: it\n    map: it",
		"unknown receivers":     "range: 1..2\nfanout: receivers = \"some\"\n    map: it\n    map: it",
		"computed sequential":   "range: 1..2\nfanout: sequential = it > 1\n    map: it\n    map: it",
		"gather is gone":        "range: 1..2\nparallel: lanes = 2\n    map: it\ngather",
		"positional value":      "range: 1..2\nfanout: single\n    map: it\n    map: it",
	}
	for name, src := range cases {
		if _, err := run(t, ops.Registry(), src, nil); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

func TestParallelPrintAndCancel(t *testing.T) {
	var out bytes.Buffer
	p, err := engine.New(ops.Registry(), op.Env{Stdout: &out, Stderr: &bytes.Buffer{}}).Load("range: 1..200\nparallel: lanes = 8\n    print\ncount")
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

	p, err = engine.New(ops.Registry(), op.Env{Stdout: &out, Stderr: &bytes.Buffer{}}).Load("range: 1..10\nparallel: lanes = 4\n    pause: 60000")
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
	got, err := run(t, ops.Registry(), line+"\nparallel: lanes = 2\n    repeatIf: predicate = int(it) < 3; max = 5", nil)
	if err != nil || got != "3" || runs(t, file) != "3" {
		t.Fatalf("got %q, %v after %s runs", got, err, runs(t, file))
	}
}
