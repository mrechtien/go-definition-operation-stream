package ops

import (
	"context"
	"fmt"
	"math"
	"strings"

	"github.com/mrechtien/go-definition-operation-stream/eval"
	"github.com/mrechtien/go-definition-operation-stream/op"
	"github.com/mrechtien/go-definition-operation-stream/stream"
)

// Aggregate operations consume the stream and emit at most one item. Results
// computed from many items (count, sum, ...) carry no item vars; results that
// are one of the items (first, min, max) keep that item's vars. Steps may
// follow an aggregate operation and work on its result.
func aggregates() []op.Def {
	E, V := op.Expression, op.Values
	return []op.Def{
		{Name: "count", Kind: op.Aggregate, Arity: op.NoValues, Doc: "the number of items", Build: buildCount},
		{Name: "sum", Kind: op.Aggregate, Arity: op.OneValue, Input: E, Usage: "[expr]", Doc: "the sum of the values (or of the expression)", Build: buildSum},
		{Name: "min", Kind: op.Aggregate, Arity: op.OneValue, Input: E, Usage: "[key expr]", Doc: "the item with the smallest value (or key)", Build: buildMinMax(-1)},
		{Name: "max", Kind: op.Aggregate, Arity: op.OneValue, Input: E, Usage: "[key expr]", Doc: "the item with the largest value (or key)", Build: buildMinMax(1)},
		{Name: "collect", Kind: op.Aggregate, Arity: op.NoValues, Doc: "all values as one list", Build: buildCollect},
		{Name: "join", Kind: op.Aggregate, Arity: op.OneValue, Input: V, Usage: "[separator]", Doc: `all values as text, joined by the separator (default ", ")`, Build: buildJoin},
		{Name: "groupBy", Kind: op.Aggregate, Arity: op.OneValue, Input: E, Usage: "<key expr>", Doc: "a map from key to the list of values with that key", Build: buildGroupBy},
		{Name: "reduce", Kind: op.Aggregate, Arity: op.OneValue, Input: E, Usage: "<expr>", Doc: "fold the values, starting with the first; the expression sees the result so far as ctx.acc", Build: buildReduce},
		{Name: "discard", Kind: op.Aggregate, Arity: op.NoValues, Doc: "consume all items and emit nothing", Build: buildDiscard},
		// short-circuiting
		{Name: "first", Kind: op.Aggregate, Arity: op.OneValue, Input: E, ShortCircuit: true, Usage: "[expr]", Doc: "the first item (for which the expression is true)", Build: buildFirst},
		{Name: "anyMatch", Kind: op.Aggregate, Arity: op.OneValue, Input: E, ShortCircuit: true, Usage: "<expr>", Doc: "true if the expression holds for some item", Build: buildMatch(true, true)},
		{Name: "allMatch", Kind: op.Aggregate, Arity: op.OneValue, Input: E, ShortCircuit: true, Usage: "<expr>", Doc: "true if the expression holds for every item", Build: buildMatch(false, false)},
		{Name: "noneMatch", Kind: op.Aggregate, Arity: op.OneValue, Input: E, ShortCircuit: true, Usage: "<expr>", Doc: "true if the expression holds for no item", Build: buildMatch(true, false)},
	}
}

// fold builds a terminal that never stops early and always emits a result.
func fold[S any](init func() S, step func(context.Context, S, stream.Item) (S, error), result func(S) (any, error)) stream.Stage {
	return stream.Aggregate(init,
		func(ctx context.Context, s S, it stream.Item) (S, bool, error) {
			next, err := step(ctx, s, it)
			return next, true, err
		},
		func(s S) (stream.Item, bool, error) {
			v, err := result(s)
			return stream.Of(v), true, err
		})
}

func buildCount(arg op.Arg, _ op.Env) (stream.Stage, error) {
	if err := noArg(arg); err != nil {
		return nil, err
	}
	return fold(func() int { return 0 },
		func(_ context.Context, n int, _ stream.Item) (int, error) { return n + 1, nil },
		func(n int) (any, error) { return n, nil }), nil
}

type sumState struct {
	i       int64
	f       float64
	isFloat bool
}

func buildSum(arg op.Arg, _ op.Env) (stream.Stage, error) {
	value, err := argKey(arg)
	if err != nil {
		return nil, err
	}
	return fold(func() sumState { return sumState{} },
		func(ctx context.Context, s sumState, it stream.Item) (sumState, error) {
			v, err := value(ctx, it)
			if err != nil {
				return s, err
			}
			n, err := toNumber(v)
			if err != nil {
				return s, err
			}
			if n.isInt && !s.isFloat {
				s.i += n.i
			} else {
				if !s.isFloat {
					s.f, s.isFloat = float64(s.i), true
				}
				s.f += n.f
			}
			return s, nil
		},
		func(s sumState) (any, error) {
			if s.isFloat {
				return s.f, nil
			}
			return s.i, nil
		}), nil
}

func buildMinMax(sign int) func(op.Arg, op.Env) (stream.Stage, error) {
	return func(arg op.Arg, _ op.Env) (stream.Stage, error) {
		key, err := argKey(arg)
		if err != nil {
			return nil, err
		}
		type best struct {
			item  stream.Item
			key   any
			found bool
		}
		return stream.Aggregate(func() best { return best{} },
			func(ctx context.Context, b best, it stream.Item) (best, bool, error) {
				k, err := key(ctx, it)
				if err != nil {
					return b, false, err
				}
				if !b.found {
					return best{it, k, true}, true, nil
				}
				c, err := compare(k, b.key)
				if err != nil {
					return b, false, err
				}
				if c*sign > 0 {
					return best{it, k, true}, true, nil
				}
				return b, true, nil
			},
			func(b best) (stream.Item, bool, error) { return b.item, b.found, nil }), nil
	}
}

func buildCollect(arg op.Arg, _ op.Env) (stream.Stage, error) {
	if err := noArg(arg); err != nil {
		return nil, err
	}
	return fold(func() []any { return []any{} },
		func(_ context.Context, l []any, it stream.Item) ([]any, error) { return append(l, it.Value), nil },
		func(l []any) (any, error) { return l, nil }), nil
}

func buildJoin(arg op.Arg, _ op.Env) (stream.Stage, error) {
	sep, err := optArg(arg)
	if err != nil {
		return nil, err
	}
	if len(arg.Elements()) == 0 {
		sep = ", "
	} else if sep, err = separator(sep); err != nil {
		return nil, err
	}
	return fold(func() []string { return nil },
		func(_ context.Context, l []string, it stream.Item) ([]string, error) {
			return append(l, eval.Text(it.Value)), nil
		},
		func(l []string) (any, error) { return strings.Join(l, sep), nil }), nil
}

func buildGroupBy(arg op.Arg, _ op.Env) (stream.Stage, error) {
	e, err := argExpr(arg)
	if err != nil {
		return nil, err
	}
	return fold(func() map[string]any { return map[string]any{} },
		func(ctx context.Context, groups map[string]any, it stream.Item) (map[string]any, error) {
			k, err := e.Eval(ctx, it)
			if err != nil {
				return groups, err
			}
			key := eval.Text(k)
			list, _ := groups[key].([]any)
			groups[key] = append(list, it.Value)
			return groups, nil
		},
		func(groups map[string]any) (any, error) { return groups, nil }), nil
}

func buildReduce(arg op.Arg, _ op.Env) (stream.Stage, error) {
	e, err := argExpr(arg)
	if err != nil {
		return nil, err
	}
	type state struct {
		acc     any
		started bool
	}
	return stream.Aggregate(func() state { return state{} },
		func(ctx context.Context, s state, it stream.Item) (state, bool, error) {
			if !s.started {
				return state{it.Value, true}, true, nil
			}
			acc, err := e.EvalWith(ctx, it, map[string]any{"acc": s.acc})
			return state{acc, true}, err == nil, err
		},
		func(s state) (stream.Item, bool, error) { return stream.Of(s.acc), s.started, nil }), nil
}

func buildDiscard(arg op.Arg, _ op.Env) (stream.Stage, error) {
	if err := noArg(arg); err != nil {
		return nil, err
	}
	return stream.Aggregate(func() struct{} { return struct{}{} },
		func(_ context.Context, s struct{}, _ stream.Item) (struct{}, bool, error) { return s, true, nil },
		func(struct{}) (stream.Item, bool, error) { return stream.Item{}, false, nil }), nil
}

func buildFirst(arg op.Arg, _ op.Env) (stream.Stage, error) {
	src, err := optArg(arg)
	if err != nil {
		return nil, err
	}
	match := func(context.Context, stream.Item) (bool, error) { return true, nil }
	if src != "" {
		e, err := eval.Compile(src, arg.Scope()...)
		if err != nil {
			return nil, err
		}
		match = e.Bool
	}
	type state struct {
		item  stream.Item
		found bool
	}
	return stream.Aggregate(func() state { return state{} },
		func(ctx context.Context, s state, it stream.Item) (state, bool, error) {
			ok, err := match(ctx, it)
			if err != nil || !ok {
				return s, err == nil, err
			}
			return state{it, true}, false, nil
		},
		func(s state) (stream.Item, bool, error) { return s.item, s.found, nil }), nil
}

// buildMatch covers anyMatch, allMatch and noneMatch: the first item whose
// predicate equals stopOn decides the result, which is then resultOnStop.
func buildMatch(stopOn, resultOnStop bool) func(op.Arg, op.Env) (stream.Stage, error) {
	return func(arg op.Arg, _ op.Env) (stream.Stage, error) {
		e, err := argExpr(arg)
		if err != nil {
			return nil, err
		}
		return stream.Aggregate(func() bool { return !resultOnStop },
			func(ctx context.Context, result bool, it stream.Item) (bool, bool, error) {
				ok, err := e.Bool(ctx, it)
				if err != nil {
					return result, false, err
				}
				if ok == stopOn {
					return resultOnStop, false, nil
				}
				return result, true, nil
			},
			func(result bool) (stream.Item, bool, error) { return stream.Of(result), true, nil }), nil
	}
}

// --- value helpers --------------------------------------------------------

type number struct {
	i     int64
	f     float64
	isInt bool
}

func toNumber(v any) (number, error) {
	switch x := v.(type) {
	case int:
		return number{int64(x), float64(x), true}, nil
	case int8:
		return number{int64(x), float64(x), true}, nil
	case int16:
		return number{int64(x), float64(x), true}, nil
	case int32:
		return number{int64(x), float64(x), true}, nil
	case int64:
		return number{x, float64(x), true}, nil
	case uint:
		return number{int64(x), float64(x), true}, nil
	case uint8:
		return number{int64(x), float64(x), true}, nil
	case uint16:
		return number{int64(x), float64(x), true}, nil
	case uint32:
		return number{int64(x), float64(x), true}, nil
	case uint64:
		if x > math.MaxInt64 {
			return number{f: float64(x)}, nil
		}
		return number{int64(x), float64(x), true}, nil
	case float32:
		return number{f: float64(x)}, nil
	case float64:
		return number{f: x}, nil
	}
	return number{}, fmt.Errorf("not a number: %v (%T)", v, v)
}

// compare orders numbers, strings and booleans; mixing kinds is an error.
func compare(a, b any) (int, error) {
	if na, err := toNumber(a); err == nil {
		nb, err := toNumber(b)
		if err != nil {
			return 0, fmt.Errorf("cannot compare %T with %T", a, b)
		}
		if na.isInt && nb.isInt {
			return cmp3(na.i < nb.i, na.i > nb.i), nil
		}
		return cmp3(na.f < nb.f, na.f > nb.f), nil
	}
	switch x := a.(type) {
	case string:
		if y, ok := b.(string); ok {
			return strings.Compare(x, y), nil
		}
	case bool:
		if y, ok := b.(bool); ok {
			return cmp3(!x && y, x && !y), nil
		}
	}
	return 0, fmt.Errorf("cannot compare %T with %T", a, b)
}

func cmp3(less, greater bool) int {
	switch {
	case less:
		return -1
	case greater:
		return 1
	}
	return 0
}
