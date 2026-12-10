package engine

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"reflect"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/mrechtien/go-defops/eval"
	"github.com/mrechtien/go-defops/spec"
	"github.com/mrechtien/go-defops/stream"
)

// What the engine logs, by level:
//
//   - info: each phase as it starts or ends (load, parse, parsed, include,
//     compile, compiled, constants, run, repeat, finish, fail), and each
//     constant that falls back to its default or is overridden;
//   - warn: notes on steps that may not be meant;
//   - debug: the parsed steps, each step as compiled, each constant's
//     value, and every item a step emits, with the ctx names it changed.
//
// The message is the phase or event; attributes carry the details.

// discard is the logger of an env without one.
var discard = slog.New(slog.DiscardHandler)

// debugging reports whether log writes debug records.
func debugging(log *slog.Logger) bool {
	return log.Enabled(context.Background(), slog.LevelDebug)
}

// where returns the attributes that locate a step: its file, if it comes
// from an included one, and its line.
func where(file string, line int) []any {
	if file != "" {
		return []any{"file", file, "line", line}
	}
	return []any{"line", line}
}

// short is v's text form, cut to fit a log line.
func short(v any) string {
	const max = 120
	s := eval.Text(v)
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	return string([]rune(s)[:max]) + "…"
}

// countSteps counts steps with the steps below them.
func countSteps(steps []spec.Step) int {
	n := len(steps)
	for _, s := range steps {
		n += countSteps(s.Children)
	}
	return n
}

// logTree writes the parsed steps at debug level, the steps below a step
// one depth further.
func logTree(log *slog.Logger, steps []spec.Step, depth int) {
	for _, s := range steps {
		attrs := append(where(s.File, s.Line), "depth", depth, "op", s.Op)
		if s.Inline != "" {
			attrs = append(attrs, "text", s.Inline)
		}
		if len(s.Values) > 0 {
			attrs = append(attrs, "value_lines", len(s.Values))
		}
		log.Debug("step", attrs...)
		logTree(log, s.Children, depth+1)
	}
}

// traced logs every item st emits for step s at debug level: its value,
// the names bound to it, and the ctx names the step changed: those that
// differ from when it last took an item in or emitted one.
func traced(log *slog.Logger, st stream.Stage, s spec.Step) stream.Stage {
	return func(in stream.Stream) stream.Stream {
		var last map[string]any // the ctx as the step last saw it
		taken := func(ctx context.Context, yield func(stream.Item) bool) error {
			return in(ctx, func(it stream.Item) bool {
				last = eval.CtxOf(ctx).Map()
				return yield(it)
			})
		}
		out := st(taken)
		return func(ctx context.Context, yield func(stream.Item) bool) error {
			last = eval.CtxOf(ctx).Map()
			return out(ctx, func(it stream.Item) bool {
				attrs := append(where(s.File, s.Line), "op", s.Op, "value", short(it.Value))
				if names := it.Names.Map(); len(names) > 0 {
					attrs = append(attrs, "names", pairs(names, slices.Sorted(maps.Keys(names))))
				}
				now := eval.CtxOf(ctx).Map()
				if changed := changes(last, now); len(changed) > 0 {
					attrs = append(attrs, "ctx", pairs(now, changed))
				}
				last = now
				log.Debug("item", attrs...)
				return yield(it)
			})
		}
	}
}

// changes returns the names whose value differs between before and after,
// sorted; a name gone shows as nil.
func changes(before, after map[string]any) []string {
	var out []string
	for k, v := range after {
		if w, ok := before[k]; !ok || !reflect.DeepEqual(v, w) {
			out = append(out, k)
		}
	}
	for k := range before {
		if _, ok := after[k]; !ok {
			out = append(out, k)
		}
	}
	slices.Sort(out)
	return out
}

// pairs writes the names of m as name=value, separated by blanks.
func pairs(m map[string]any, names []string) string {
	parts := make([]string, len(names))
	for i, k := range names {
		parts[i] = fmt.Sprintf("%s=%s", k, short(m[k]))
	}
	return strings.Join(parts, " ")
}
