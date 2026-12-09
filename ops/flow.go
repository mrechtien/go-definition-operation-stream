package ops

import (
	"context"
	"fmt"
	"math/rand/v2"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/mrechtien/fluent-shell-commands/eval"
	"github.com/mrechtien/fluent-shell-commands/op"
	"github.com/mrechtien/fluent-shell-commands/stream"
)

// Operations that steer the run: pause it, or repeat it.
func flow() []op.Def {
	return []op.Def{
		{
			Name: "pause", Kind: op.Intermediate, Arity: op.OneValue, Input: op.Values, Usage: "<ms> | <min>..<max>",
			Doc:   "wait before passing each item on: so many milliseconds, or a random number of them from min to max",
			Build: buildPause,
		},
		{
			Name: "repeatIf", Kind: op.Intermediate, Input: op.Named, Usage: `predicate = <expr>; max = <n> and/or timeout = "<duration>"; [min = <n>]`,
			Doc: "if the predicate is true for an item, stop the run and run the chain again from its start, with a fresh ctx; at least min times, at most max times, or until timeout after the first run started. Other items pass on",
			Params: []op.Param{
				{Name: "predicate", Type: op.Bool, Required: true, Doc: "an expression: repeat if it is true for the item"},
				{Name: "min", Type: op.Number, Doc: "how many repeats there are at least, whatever the predicate says; a whole number > 0, less than max"},
				{Name: "max", Type: op.Number, Doc: "how many repeats are allowed, a whole number > 0"},
				{Name: "timeout", Type: op.Duration, Doc: `how long after the first run started a repeat is still allowed, such as "30s"`},
			},
			Build: buildRepeatIf,
		},
	}
}

func buildPause(arg op.Arg, _ op.Env) (stream.Stage, error) {
	s, err := oneArg(arg)
	if err != nil {
		return nil, err
	}
	from, to, err := pauseRange(eval.Unquote(s))
	if err != nil {
		return nil, err
	}
	return stream.Map(func(ctx context.Context, it stream.Item) (stream.Item, error) {
		ms := from
		if to > from {
			ms += rand.IntN(to - from + 1)
		}
		if ms == 0 {
			return it, nil
		}
		t := time.NewTimer(time.Duration(ms) * time.Millisecond)
		defer t.Stop()
		select {
		case <-t.C:
			return it, nil
		case <-ctx.Done():
			return it, ctx.Err()
		}
	}), nil
}

// pauseRange reads "<ms>" or "<min>..<max>".
func pauseRange(s string) (from, to int, err error) {
	lo, hi, isRange := strings.Cut(s, "..")
	if from, err = millis(lo); err != nil {
		return 0, 0, err
	}
	if !isRange {
		return from, from, nil
	}
	if to, err = millis(hi); err != nil {
		return 0, 0, err
	}
	if to < from {
		return 0, 0, fmt.Errorf("expects <min>..<max> with min <= max, got %q", s)
	}
	return from, to, nil
}

func millis(s string) (int, error) {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil || n < 0 {
		return 0, fmt.Errorf("expects milliseconds, a whole number >= 0, or <min>..<max>, got %q", s)
	}
	return n, nil
}

func buildRepeatIf(arg op.Arg, _ op.Env) (stream.Stage, error) {
	p := arg.Params()
	predicate, min, max, timeout := p["predicate"], p["min"], p["max"], p["timeout"]
	if max == nil && timeout == nil {
		return nil, fmt.Errorf(`needs max = <n> or timeout = "<duration>" (or both), so it cannot repeat forever`)
	}
	// limits written as literals are checked now, the others when needed
	litMin, err := literalCount("min", min)
	if err != nil {
		return nil, err
	}
	litMax, err := literalCount("max", max)
	if err != nil {
		return nil, err
	}
	if litMin > 0 && litMax > 0 && litMin >= litMax {
		return nil, fmt.Errorf("param min: %d is not less than max = %d", litMin, litMax)
	}
	at := arg.Pos()
	return stream.Map(func(ctx context.Context, it stream.Item) (stream.Item, error) {
		// the repeats this step asked for in the run so far
		done := op.RunValue(ctx, repeatsKey(at), func() any { return new(atomic.Int64) }).(*atomic.Int64)
		// the limits are worked out when they are needed, so they may read
		// the constants
		r := op.RepeatError{At: at}
		n, err := count(ctx, it, "max", max)
		if err != nil {
			return it, err
		}
		r.Max = n
		least, err := count(ctx, it, "min", min)
		if err != nil {
			return it, err
		}
		if least > 0 && r.Max > 0 && least >= r.Max {
			return it, fmt.Errorf("param min: %d is not less than max = %d", least, r.Max)
		}
		again := int(done.Load()) < least
		if !again {
			v, err := predicate.Eval(ctx, it)
			if err != nil || v != true {
				return it, err
			}
		}
		if timeout != nil {
			v, err := timeout.Eval(ctx, it)
			if err != nil {
				return it, err
			}
			if r.Timeout = v.(time.Duration); r.Timeout <= 0 {
				return it, fmt.Errorf("param timeout: expected a duration > 0, got %v", r.Timeout)
			}
		}
		done.Add(1)
		return it, &r
	}), nil
}

// repeatsKey keeps, for the length of a run and its repeats, how many
// repeats the repeatIf at a position asked for.
type repeatsKey string

// literalCount returns a count param written as a literal, checked, or 0.
func literalCount(name string, p op.Value) (int, error) {
	if p == nil {
		return 0, nil
	}
	v, ok := p.Literal()
	if !ok {
		return 0, nil
	}
	return wholePositive(name, v)
}

// count works out a count param, or 0 if it is not given.
func count(ctx context.Context, it stream.Item, name string, p op.Value) (int, error) {
	if p == nil {
		return 0, nil
	}
	v, err := p.Eval(ctx, it)
	if err != nil {
		return 0, err
	}
	return wholePositive(name, v)
}

func wholePositive(name string, v any) (int, error) {
	n, whole := v.(int)
	if !whole || n <= 0 {
		return 0, fmt.Errorf("param %s: expected a whole number > 0, got %v", name, v)
	}
	return n, nil
}
