package ops

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/mrechtien/go-definition-operation-stream/eval"
	"github.com/mrechtien/go-definition-operation-stream/op"
	"github.com/mrechtien/go-definition-operation-stream/stream"
)

// Operations that steer the run: pause it, repeat it, or look aside.
func flow() []op.Def {
	return []op.Def{
		{
			Name: "peek", Kind: op.Intermediate, Arity: op.NoValues, Nested: true,
			Doc:   "run the steps indented below it per item, for their effects (exec, http, print, ...): what they emit is dropped, and the item passes on unchanged once they are done",
			Build: buildPeek,
		},
		{
			Name: "sidechain", Kind: op.Intermediate, Arity: op.OneValue, Input: op.Raw, Nested: true, Binds: true, Usage: "<name>",
			Doc:   "run the steps indented below it per item, reading what flows there as <name> (it stays the item); the item goes on with <name> bound to what they emit: once per value they emit, once with nil if none",
			Build: buildSidechain,
		},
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

// buildPeek runs the body for each item, with a copy of ctx, and drops
// what it emits; the item then passes on. An error in the body stops the
// run.
func buildPeek(arg op.Arg, _ op.Env) (stream.Stage, error) {
	if args := arg.Elements(); len(args) > 0 {
		return nil, fmt.Errorf("takes no values: the steps it runs go on the lines indented below it")
	}
	body, err := arg.Compile()
	if errors.Is(err, op.ErrNoSteps) {
		// lines indented below it may still come, in an editor
		return nil, op.Pending(errors.New("expects steps indented below it, run per item for their effects"))
	}
	if err != nil {
		return nil, err
	}
	return stream.Peek(func(ctx context.Context, it stream.Item) error {
		return body(stream.Items(it))(ctx, func(stream.Item) bool { return true })
	}), nil
}

// buildSidechain runs the body per item, with a copy of ctx. In the body,
// the item's value flows under the sidechain's name, and it stays the
// item; an outer sidechain's flow becomes a name of the item there. Each
// item the body emits comes out as the item received, with the name bound
// to that item's value; if the body emits none, the item comes out once,
// with the name bound to nil. The engine checks the name before Build.
func buildSidechain(arg op.Arg, _ op.Env) (stream.Stage, error) {
	el := arg.Elements()
	if len(el) == 0 {
		return nil, op.Pending(errors.New("expects a name for what the steps indented below it emit: sidechain: size"))
	}
	name := strings.TrimSpace(el[0])
	body, err := arg.Compile()
	if errors.Is(err, op.ErrNoSteps) {
		// lines indented below it may still come, in an editor
		return nil, op.Pending(fmt.Errorf("expects steps indented below it, whose output it binds to %s", name))
	}
	if err != nil {
		return nil, err
	}
	return stream.FlatMap(func(_ context.Context, item stream.Item) stream.Stream {
		return func(ctx context.Context, yield func(stream.Item) bool) error {
			side, frame := eval.SideOf(ctx), item.Names
			itValue := item.Value
			if side.Name != "" {
				frame, itValue = frame.Bind(side.Name, item.Value), side.It
			}
			inner := eval.WithSide(ctx, eval.Side{Name: name, It: itValue})
			emitted, more := false, true
			err := body(stream.Items(stream.Item{Value: item.Value, Names: frame}))(inner, func(out stream.Item) bool {
				emitted = true
				more = yield(stream.Item{Value: item.Value, Names: item.Names.Bind(name, out.Value)})
				return more
			})
			if err == nil && !emitted && ctx.Err() == nil {
				yield(stream.Item{Value: item.Value, Names: item.Names.Bind(name, nil)})
			}
			return err
		}
	}), nil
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
