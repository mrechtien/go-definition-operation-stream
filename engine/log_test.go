package engine_test

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"testing"

	"github.com/mrechtien/go-defops/engine"
	"github.com/mrechtien/go-defops/op"
	"github.com/mrechtien/go-defops/ops"
	"github.com/mrechtien/go-defops/stream"
)

// record is a log record as a test sees it: its level, its message and its
// attributes as text.
type record struct {
	level slog.Level
	msg   string
	attrs map[string]string
}

// recorder keeps the records of the levels from level on.
type recorder struct {
	mu      sync.Mutex
	level   slog.Level
	records []record
}

func (r *recorder) Enabled(_ context.Context, l slog.Level) bool { return l >= r.level }

func (r *recorder) Handle(_ context.Context, rec slog.Record) error {
	attrs := map[string]string{}
	rec.Attrs(func(a slog.Attr) bool {
		attrs[a.Key] = a.Value.String()
		return true
	})
	r.mu.Lock()
	defer r.mu.Unlock()
	r.records = append(r.records, record{rec.Level, rec.Message, attrs})
	return nil
}

func (r *recorder) WithAttrs([]slog.Attr) slog.Handler { return r }
func (r *recorder) WithGroup(string) slog.Handler      { return r }

// messages returns the messages of the records at level.
func (r *recorder) messages(level slog.Level) []string {
	var out []string
	for _, rec := range r.records {
		if rec.level == level {
			out = append(out, rec.msg)
		}
	}
	return out
}

// find returns the records with message msg.
func (r *recorder) find(msg string) []record {
	var out []record
	for _, rec := range r.records {
		if rec.msg == msg {
			out = append(out, rec)
		}
	}
	return out
}

// logRun loads src with an engine that logs from level on, and runs it.
func logRun(t *testing.T, level slog.Level, env map[string]string, overrides map[string]any, src string) (*recorder, error) {
	t.Helper()
	rec := &recorder{level: level}
	e := engine.New(ops.Registry(), op.Env{
		Stdout:    &bytes.Buffer{},
		Stderr:    &bytes.Buffer{},
		LookupEnv: func(k string) (string, bool) { v, ok := env[k]; return v, ok },
		Log:       slog.New(rec),
	})
	p, err := e.Load(src)
	if err != nil {
		return rec, err
	}
	s, err := p.Stream(overrides)
	if err != nil {
		return rec, err
	}
	_, err = stream.Collect(context.Background(), s)
	return rec, err
}

// TestLogPhases checks that info records mark each phase, in order.
func TestLogPhases(t *testing.T) {
	rec, err := logRun(t, slog.LevelInfo, nil, nil, "def:\n    n = 2\nrange: 1..def.n\n    map: it * 2")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"parse", "parsed", "compile", "compiled", "constants", "run", "finish"}
	if got := rec.messages(slog.LevelInfo); !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	if got := rec.messages(slog.LevelDebug); len(got) > 0 {
		t.Errorf("debug records at info level: %q", got)
	}
	if f := rec.find("finish"); len(f) != 1 || f[0].attrs["items"] != "2" || f[0].attrs["runs"] != "1" {
		t.Errorf("finish: %v", f)
	}
}

// TestLogRepeat checks that every run of a repeating chain is logged.
func TestLogRepeat(t *testing.T) {
	rec, err := logRun(t, slog.LevelInfo, nil, nil, "values: 1\nrepeatIf: predicate = true; max = 2")
	if err == nil {
		t.Fatal("expected the repeats to run out")
	}
	if got := len(rec.find("run")); got != 3 {
		t.Errorf("got %d run records, want 3", got)
	}
	if got := len(rec.find("repeat")); got != 2 {
		t.Errorf("got %d repeat records, want 2", got)
	}
	if f := rec.find("fail"); len(f) != 1 || f[0].attrs["runs"] != "3" {
		t.Errorf("fail: %v", f)
	}
}

// TestLogDefaults checks that a constant falling back to its default says
// so, and why, and that an override says so too.
func TestLogDefaults(t *testing.T) {
	src := "def:\n    a = ${A:1}\n    b = ${B:2}\n    c = ${C:3}\n    d = 4\nvalues: def.a"
	rec, err := logRun(t, slog.LevelInfo, map[string]string{"B": "", "C": "30"}, map[string]any{"d": 40}, src)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range rec.find("default") {
		got = append(got, fmt.Sprintf("%s %s %s %s %s", r.attrs["line"], r.attrs["name"], r.attrs["env"], r.attrs["is"], r.attrs["value"]))
	}
	if want := []string{"2 a A not set 1", "3 b B empty 2"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	if o := rec.find("override"); len(o) != 1 || o[0].attrs["name"] != "d" || o[0].attrs["value"] != "40" {
		t.Errorf("override: %v", o)
	}
}

// TestLogFail checks that a failure is logged with its phase.
func TestLogFail(t *testing.T) {
	cases := map[string]string{
		"values: 1\n  bogus": "compile",
		"values: 1\nassert: predicate = it > 1; message = \"small\"": "run",
	}
	for src, phase := range cases {
		rec, err := logRun(t, slog.LevelInfo, nil, nil, src)
		if err == nil {
			t.Errorf("%q: expected an error", src)
			continue
		}
		f := rec.find("fail")
		if len(f) != 1 || f[0].attrs["phase"] != phase || f[0].attrs["error"] != err.Error() {
			t.Errorf("%q: got %v, want one fail record in %s for %v", src, f, phase, err)
		}
		if len(rec.find("finish")) > 0 {
			t.Errorf("%q: a failing run does not finish", src)
		}
	}
}

// TestLogTrace checks the debug records: the steps as parsed, and every
// item each step emits, with its names and the ctx names the step changed.
func TestLogTrace(t *testing.T) {
	src := "range: 1..2\n    set: ctx.n = it\n    sidechain: sq\n        map: it * it\n    map: it + ctx.n + sq"
	rec, err := logRun(t, slog.LevelDebug, nil, nil, src)
	if err != nil {
		t.Fatal(err)
	}
	var steps []string
	for _, r := range rec.find("step") {
		steps = append(steps, r.attrs["line"]+" "+r.attrs["depth"]+" "+r.attrs["op"])
	}
	if want := []string{"1 0 range", "2 1 set", "3 1 sidechain", "4 2 map", "5 1 map"}; !slices.Equal(steps, want) {
		t.Errorf("steps: got %q, want %q", steps, want)
	}
	var items []string
	for _, r := range rec.find("item") {
		line := r.attrs["line"] + " " + r.attrs["value"]
		if n := r.attrs["names"]; n != "" {
			line += " names: " + n
		}
		if c := r.attrs["ctx"]; c != "" {
			line += " ctx: " + c
		}
		items = append(items, line)
	}
	want := []string{
		"1 1", "2 1 ctx: n=1", "4 1", "3 1 names: sq=1", "5 3 names: sq=1",
		"1 2", "2 2 ctx: n=2", "4 4", "3 2 names: sq=4", "5 8 names: sq=4",
	}
	if !slices.Equal(items, want) {
		t.Errorf("items:\ngot  %q\nwant %q", items, want)
	}
}

// TestLogParallel traces steps that run in parallel lanes.
func TestLogParallel(t *testing.T) {
	rec, err := logRun(t, slog.LevelDebug, nil, nil, "range: 1..20\nparallel: lanes = 4\n    set: ctx.x = it\n    map: it * 2\nsum")
	if err != nil {
		t.Fatal(err)
	}
	if got := len(rec.find("item")); got < 60 {
		t.Errorf("got %d item records, want one per item and step", got)
	}
}

// TestLogNothing checks that an engine without a logger runs as before.
func TestLogNothing(t *testing.T) {
	p, err := engine.New(ops.Registry(), op.Env{Stdout: &bytes.Buffer{}}).Load("values: 1; 2\nmap: it + 1")
	if err != nil {
		t.Fatal(err)
	}
	s, err := p.Stream(nil)
	if err != nil {
		t.Fatal(err)
	}
	if items, err := stream.Collect(context.Background(), s); err != nil || len(items) != 2 {
		t.Errorf("got %v, %v", items, err)
	}
}
