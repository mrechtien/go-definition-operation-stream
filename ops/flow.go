package ops

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"strings"
	"sync/atomic"
	"time"

	"github.com/mrechtien/go-defops/eval"
	"github.com/mrechtien/go-defops/op"
	"github.com/mrechtien/go-defops/stream"
)

// Operations that steer the run: pause it, repeat it, or look aside.
func flow() []op.Def {
	return []op.Def{
		{
			Name: "peek", Kind: op.Intermediate, Arity: op.NoValues, Nested: true, Wraps: true, Usage: "[<operation line>]",
			Doc:   "run the steps indented below it per item, or the one operation line after its colon, for their effects (exec, http, print, ...): what they emit is dropped, and the item passes on unchanged once they are done",
			Build: buildPeek,
		},
		{
			Name: "sidechain", Kind: op.Intermediate, Arity: op.OneValue, Input: op.Raw, Nested: true, Binds: true, Usage: "<name>",
			Doc:   "run the steps indented below it per item, reading what flows there as <name> (it stays the item); the item goes on with <name> bound to what they emit: once per value they emit, once with nil if none",
			Build: buildSidechain,
		},
		{
			Name: "switch", Kind: op.Intermediate, Arity: op.NoValues, Nested: true,
			Doc:   "run, per item, the steps below the first case indented below it whose expression is true for it, or else those below default; with no case for it, the item passes on unchanged. The steps go on with the chain's ctx, so what they set stays after the switch",
			Build: buildSwitch,
		},
		{
			Name: "case", Kind: op.Intermediate, Arity: op.OneValue, Input: op.Expression, Under: "switch", Usage: "<expr>",
			Doc: "a case of the switch it is indented directly below: if the expression is true for an item, and no case above it was, the steps indented below it run for the item; without steps, it passes on unchanged",
		},
		{
			Name: "default", Kind: op.Intermediate, Arity: op.NoValues, Under: "switch",
			Doc: "the last clause of the switch it is indented directly below: the steps indented below it run for an item no case took",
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
		return nil, fmt.Errorf("takes no values: the steps it runs go on the lines indented below it, or one operation line after its colon, such as peek: exec: mkdir -p out")
	}
	body, err := arg.Compile()
	if errors.Is(err, op.ErrNoSteps) {
		// lines indented below it may still come, in an editor
		return nil, op.Pending(errors.New("expects steps indented below it, run per item for their effects, or one operation line after its colon, such as peek: exec: mkdir -p out"))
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

// buildSwitch runs, per item, the first clause that takes it: a case
// whose expression is true for it, or the default. Its steps run on the
// item with the chain's ctx; a clause without steps, or no clause, passes
// the item on.
func buildSwitch(arg op.Arg, _ op.Env) (stream.Stage, error) {
	if len(arg.Elements()) > 0 {
		return nil, errors.New("takes no values: the cases go on the lines indented below it, case: <expr>, each with the steps that run for it below it")
	}
	clauses, err := arg.Clauses()
	if err != nil {
		return nil, err
	}
	if len(clauses) == 0 {
		// lines indented below it may still come, in an editor
		return nil, op.Pending(errors.New("expects cases indented below it, case: <expr>, each with the steps that run for it below it, and maybe a default last"))
	}
	for i, c := range clauses {
		switch {
		case c.Op == "case" && c.When == nil:
			return nil, op.Pending(fmt.Errorf("%s: case: expects an expression, true for the items it takes, such as it > 0", c.Pos))
		case c.Op == "default" && i < len(clauses)-1:
			return nil, fmt.Errorf("%s: default comes last, once: the cases after it would never run", c.Pos)
		}
	}
	return stream.FlatMap(func(_ context.Context, it stream.Item) stream.Stream {
		return func(ctx context.Context, yield func(stream.Item) bool) error {
			for _, c := range clauses {
				if c.When != nil {
					ok, err := c.When(ctx, it)
					if err != nil {
						return fmt.Errorf("%s: case: %w", c.Pos, err)
					}
					if !ok {
						continue
					}
				}
				if c.Body == nil {
					break
				}
				return c.Body(stream.Items(it))(ctx, yield)
			}
			yield(it)
			return nil
		}
	}), nil
}

func buildPause(arg op.Arg, _ op.Env) (stream.Stage, error) {
	s, err := oneArg(arg)
	if err != nil {
		return nil, err
	}
	lo, hi, isRange := strings.Cut(s, "..")
	parts := []string{lo}
	if isRange {
		parts = append(parts, hi)
	}
	terms := make([]term, len(parts))
	for i, p := range parts {
		if terms[i], err = whole(p); err != nil {
			return nil, fmt.Errorf("expects milliseconds, a whole number >= 0, or <min>..<max>: %w", err)
		}
	}
	return withTerms(terms, func(v []any) (stream.Stage, error) {
		ms := make([]int, len(v))
		for i, x := range v {
			n, err := toInt(x)
			if err != nil || n < 0 {
				return nil, fmt.Errorf("expects milliseconds, a whole number >= 0, got %s", eval.Text(x))
			}
			ms[i] = n
		}
		from, to := ms[0], ms[len(ms)-1]
		if to < from {
			return nil, fmt.Errorf("expects <min>..<max> with min <= max, got %d..%d", from, to)
		}
		return pauseFor(from, to), nil
	})
}

// pauseFor waits before passing each item on: from to to milliseconds,
// chosen at random.
func pauseFor(from, to int) stream.Stage {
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
	})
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
