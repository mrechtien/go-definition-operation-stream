package ops

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"sort"
	"strings"

	"github.com/mrechtien/fluent-shell-commands/eval"
	"github.com/mrechtien/fluent-shell-commands/op"
	"github.com/mrechtien/fluent-shell-commands/stream"
)

func intermediates() []op.Def {
	E, V := op.Expression, op.Values
	return []op.Def{
		// mapping
		{Name: "map", Kind: op.Intermediate, Input: E, Usage: "<expr>", Doc: "replace each value with the result of the expression", Build: buildMap},
		{Name: "set", Kind: op.Intermediate, Input: E, Usage: "<name> = <expr>", Doc: "put a value into the item's ctx; one binding per line", Build: buildSet},
		{Name: "fromjson", Kind: op.Intermediate, Doc: "parse each value as JSON", Build: buildFromJSON},
		{Name: "tojson", Kind: op.Intermediate, Doc: "encode each value as a JSON string", Build: buildToJSON},
		{Name: "lines", Kind: op.Intermediate, Doc: "split each value into one item per line", Build: buildLines},
		{Name: "split", Kind: op.Intermediate, Input: V, Usage: "[separator]", Doc: "split each value at the separator (default: whitespace)", Build: buildSplit},
		{Name: "flatten", Kind: op.Intermediate, Doc: "emit the elements of a list, or {key, value} entries of a map", Build: buildFlatten},
		{Name: "print", Kind: op.Intermediate, Input: E, Usage: "[expr]", Doc: "print the expression's result (default: the item) and pass the item on unchanged", Build: buildPrint},
		// filtering
		{Name: "filter", Kind: op.Intermediate, Input: E, Usage: "<expr>", Doc: "keep items for which the expression is true", Build: buildFilter},
		{Name: "distinct", Kind: op.Intermediate, Input: E, Stateful: true, Usage: "[key expr]", Doc: "drop items whose value (or key) was seen before", Build: buildDistinct},
		{Name: "skip", Kind: op.Intermediate, Input: V, Stateful: true, Usage: "<n>", Doc: "drop the first n items", Build: buildSkip},
		{Name: "sort", Kind: op.Intermediate, Input: E, Stateful: true, Usage: "[key expr]", Doc: "sort all items by value or key, ascending", Build: buildSort},
		{Name: "reverse", Kind: op.Intermediate, Stateful: true, Doc: "emit all items in reverse order", Build: buildReverse},
		// short-circuiting
		{Name: "limit", Kind: op.Intermediate, Input: V, ShortCircuit: true, Usage: "<n>", Doc: "pass the first n items, then stop", Build: buildLimit},
		{Name: "takeWhile", Kind: op.Intermediate, Input: E, ShortCircuit: true, Usage: "<expr>", Doc: "pass items while the expression is true, then stop", Build: buildTakeWhile},
	}
}

func buildMap(arg op.Arg, _ op.Env) (stream.Stage, error) {
	e, err := argExpr(arg)
	if err != nil {
		return nil, err
	}
	return stream.Map(func(ctx context.Context, it stream.Item) (stream.Item, error) {
		v, err := e.Eval(ctx, it)
		return it.WithValue(v), err
	}), nil
}

func buildSet(arg op.Arg, _ op.Env) (stream.Stage, error) {
	el, err := args(arg, 1, -1)
	if err != nil {
		return nil, err
	}
	bindings := make([]eval.Binding, len(el))
	for i, e := range el {
		if bindings[i], err = eval.ParseBinding(e); err != nil {
			return nil, err
		}
	}
	// All expressions see the item as it came in, then all bindings apply.
	return stream.Map(func(ctx context.Context, it stream.Item) (stream.Item, error) {
		vars := it.Vars
		for _, b := range bindings {
			v, err := b.Expr.Eval(ctx, it)
			if err != nil {
				return it, err
			}
			vars = vars.With(b.Name, v)
		}
		return stream.Item{Value: it.Value, Vars: vars}, nil
	}), nil
}

func buildFromJSON(arg op.Arg, _ op.Env) (stream.Stage, error) {
	if err := noArg(arg); err != nil {
		return nil, err
	}
	return stream.Map(func(_ context.Context, it stream.Item) (stream.Item, error) {
		var v any
		if err := json.Unmarshal([]byte(eval.Text(it.Value)), &v); err != nil {
			return it, fmt.Errorf("invalid JSON: %w", err)
		}
		return it.WithValue(v), nil
	}), nil
}

func buildToJSON(arg op.Arg, _ op.Env) (stream.Stage, error) {
	if err := noArg(arg); err != nil {
		return nil, err
	}
	return stream.Map(func(_ context.Context, it stream.Item) (stream.Item, error) {
		b, err := json.Marshal(it.Value)
		return it.WithValue(string(b)), err
	}), nil
}

func buildLines(arg op.Arg, _ op.Env) (stream.Stage, error) {
	if err := noArg(arg); err != nil {
		return nil, err
	}
	return splitter(func(s string) []string {
		s = strings.TrimSuffix(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
		if s == "" {
			return nil
		}
		return strings.Split(s, "\n")
	}), nil
}

func buildSplit(arg op.Arg, _ op.Env) (stream.Stage, error) {
	sep, err := optArg(arg)
	if err != nil {
		return nil, err
	}
	if sep = eval.Unquote(sep); sep == "" {
		return splitter(strings.Fields), nil
	}
	return splitter(func(s string) []string { return strings.Split(s, sep) }), nil
}

func splitter(split func(string) []string) stream.Stage {
	return stream.FlatMap(func(_ context.Context, it stream.Item) stream.Stream {
		parts := split(eval.Text(it.Value))
		items := make([]stream.Item, len(parts))
		for i, p := range parts {
			items[i] = it.WithValue(p)
		}
		return stream.Items(items...)
	})
}

func buildFlatten(arg op.Arg, _ op.Env) (stream.Stage, error) {
	if err := noArg(arg); err != nil {
		return nil, err
	}
	return stream.FlatMap(func(_ context.Context, it stream.Item) stream.Stream {
		return func(ctx context.Context, yield func(stream.Item) bool) error {
			rv := reflect.ValueOf(it.Value)
			var items []stream.Item
			switch rv.Kind() {
			case reflect.Slice, reflect.Array:
				for i := 0; i < rv.Len(); i++ {
					items = append(items, it.WithValue(rv.Index(i).Interface()))
				}
			case reflect.Map:
				keys := rv.MapKeys()
				sort.Slice(keys, func(i, j int) bool { return eval.Text(keys[i].Interface()) < eval.Text(keys[j].Interface()) })
				for _, k := range keys {
					items = append(items, it.WithValue(map[string]any{"key": k.Interface(), "value": rv.MapIndex(k).Interface()}))
				}
			default:
				return fmt.Errorf("cannot flatten %T, expected a list or map", it.Value)
			}
			return stream.Items(items...)(ctx, yield)
		}
	}), nil
}

// buildPrint writes information about each item without changing the
// stream: the item that comes in is the item that goes on.
func buildPrint(arg op.Arg, env op.Env) (stream.Stage, error) {
	what, err := argKey(arg)
	if err != nil {
		return nil, err
	}
	return stream.Peek(func(ctx context.Context, it stream.Item) error {
		v, err := what(ctx, it)
		if err != nil {
			return err
		}
		_, err = io.WriteString(env.Stdout, eval.Text(v)+"\n")
		return err
	}), nil
}

func buildFilter(arg op.Arg, _ op.Env) (stream.Stage, error) {
	e, err := argExpr(arg)
	if err != nil {
		return nil, err
	}
	return stream.Filter(e.Bool), nil
}

func buildDistinct(arg op.Arg, _ op.Env) (stream.Stage, error) {
	key, err := argKey(arg)
	if err != nil {
		return nil, err
	}
	return stream.Distinct(func(ctx context.Context, it stream.Item) (string, error) {
		k, err := key(ctx, it)
		if err != nil {
			return "", err
		}
		// type-tagged, so 1 and "1" stay distinct
		return fmt.Sprintf("%T:%s", k, eval.Text(k)), nil
	}), nil
}

func buildSkip(arg op.Arg, _ op.Env) (stream.Stage, error) {
	n, err := argInt(arg)
	if err != nil {
		return nil, err
	}
	return stream.Skip(n), nil
}

func buildLimit(arg op.Arg, _ op.Env) (stream.Stage, error) {
	n, err := argInt(arg)
	if err != nil {
		return nil, err
	}
	return stream.Limit(n), nil
}

func buildTakeWhile(arg op.Arg, _ op.Env) (stream.Stage, error) {
	e, err := argExpr(arg)
	if err != nil {
		return nil, err
	}
	return stream.TakeWhile(e.Bool), nil
}

func buildSort(arg op.Arg, _ op.Env) (stream.Stage, error) {
	key, err := argKey(arg)
	if err != nil {
		return nil, err
	}
	return stream.Buffer(func(ctx context.Context, items []stream.Item) ([]stream.Item, error) {
		keys := make([]any, len(items))
		for i, it := range items {
			k, err := key(ctx, it)
			if err != nil {
				return nil, err
			}
			keys[i] = k
		}
		idx := make([]int, len(items))
		for i := range idx {
			idx[i] = i
		}
		var cmpErr error
		sort.SliceStable(idx, func(a, b int) bool {
			c, err := compare(keys[idx[a]], keys[idx[b]])
			if err != nil && cmpErr == nil {
				cmpErr = err
			}
			return c < 0
		})
		if cmpErr != nil {
			return nil, cmpErr
		}
		out := make([]stream.Item, len(items))
		for i, j := range idx {
			out[i] = items[j]
		}
		return out, nil
	}), nil
}

func buildReverse(arg op.Arg, _ op.Env) (stream.Stage, error) {
	if err := noArg(arg); err != nil {
		return nil, err
	}
	return stream.Buffer(func(_ context.Context, items []stream.Item) ([]stream.Item, error) {
		out := make([]stream.Item, len(items))
		for i, it := range items {
			out[len(items)-1-i] = it
		}
		return out, nil
	}), nil
}
