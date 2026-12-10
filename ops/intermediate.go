package ops

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"sort"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/mrechtien/go-definition-operation-stream/eval"
	"github.com/mrechtien/go-definition-operation-stream/op"
	"github.com/mrechtien/go-definition-operation-stream/stream"
)

func intermediates() []op.Def {
	E, V := op.Expression, op.Values
	return []op.Def{
		// mapping
		{Name: "map", Kind: op.Intermediate, Arity: op.OneValue, Input: E, Usage: "<expr>", Doc: "replace each value with the result of the expression", Build: buildMap},
		{Name: "set", Kind: op.Intermediate, Input: E, Usage: "ctx.<name> = | += <expr>", Doc: "put a value into the chain's ctx, one per line: = binds, += appends or adds, ctx.<name>[<key>] = sets inside a list or map. it is read-only", Build: buildSet},
		{Name: "fromJSON", Kind: op.Intermediate, Input: op.Raw, Many: severalGiven, Usage: "[json]", Doc: "parse each value as JSON; given JSON, emit it parsed instead, one item per value (no source needed)", Build: buildParse("JSON", parseJSON)},
		{Name: "fromYAML", Kind: op.Intermediate, Input: op.Raw, Many: op.Always, Usage: "[yaml]", Doc: "parse each value as YAML, one item per document; given YAML, emit its documents instead (no source needed)", Build: buildParse("YAML", parseYAML)},
		{Name: "toJSON", Kind: op.Intermediate, Arity: op.NoValues, Doc: "encode each value as a JSON string", Build: buildToJSON},
		{Name: "toYAML", Kind: op.Intermediate, Arity: op.NoValues, Doc: "encode each value as a YAML document, keys in order", Build: buildToYAML},
		{Name: "select", Kind: op.Intermediate, Input: op.Raw, Many: op.Always, Usage: "<selector>", Doc: `select parts of structured values, one item each: . the item, .a.b a path, .(a|b) several keys, .* every value or element, .l[] .l[i] .l[i:j] list elements, .m{} .m{(k|j)} map entries as {key, value}; "quoted" names`, Build: buildSelect},
		{Name: "lines", Kind: op.Intermediate, Arity: op.NoValues, Many: op.Always, Doc: "split each value into one item per line", Build: buildLines},
		{Name: "split", Kind: op.Intermediate, Arity: op.OneValue, Many: op.Always, Input: V, Usage: "[separator]", Doc: "split each value at the separator (default: whitespace)", Build: buildSplit},
		{Name: "flatten", Kind: op.Intermediate, Arity: op.NoValues, Many: op.Always, Doc: "emit the elements of a list, or {key, value} entries of a map", Build: buildFlatten},
		{Name: "print", Kind: op.Intermediate, Arity: op.OneValue, Input: E, Usage: `[<expr> | "<format>", <expr>, ...]`, Doc: "print a value as text (lists and maps as JSON), or a line formatted like fmt.Sprintf; default: the item. The item passes on unchanged", Build: buildPrint},
		// filtering
		{Name: "filter", Kind: op.Intermediate, Arity: op.OneValue, Input: E, Usage: "<expr>", Doc: "keep items for which the expression is true", Build: buildFilter},
		{Name: "distinct", Kind: op.Intermediate, Arity: op.OneValue, Input: E, Stateful: true, Usage: "[key expr]", Doc: "drop items whose value (or key) was seen before", Build: buildDistinct},
		{Name: "skip", Kind: op.Intermediate, Arity: op.OneValue, Input: V, Stateful: true, Usage: "<n>", Doc: "drop the first n items", Build: buildSkip},
		{Name: "sort", Kind: op.Intermediate, Arity: op.OneValue, Input: E, Stateful: true, Usage: "[key expr]", Doc: "sort all items by value or key, ascending", Build: buildSort},
		{Name: "last", Kind: op.Intermediate, Arity: op.OneValue, Input: V, Stateful: true, Usage: "<n>", Doc: "pass only the last n items, once all items are in", Build: buildLast},
		{Name: "reverse", Kind: op.Intermediate, Arity: op.NoValues, Stateful: true, Doc: "emit all items in reverse order", Build: buildReverse},
		// short-circuiting
		{Name: "limit", Kind: op.Intermediate, Arity: op.OneValue, Input: V, ShortCircuit: true, Usage: "<n>", Doc: "pass the first n items, then stop", Build: buildLimit},
		{Name: "takeWhile", Kind: op.Intermediate, Arity: op.OneValue, Input: E, ShortCircuit: true, Usage: "<expr>", Doc: "pass items while the expression is true, then stop", Build: buildTakeWhile},
	}
}

// severalGiven is Def.Many for operations that emit the values given
// to them, one item each.
func severalGiven(arg op.Arg) bool { return len(arg.Elements()) > 1 }

func buildMap(arg op.Arg, _ op.Env) (stream.Stage, error) {
	e, err := argExpr(arg)
	if err != nil {
		return nil, err
	}
	return stream.Map(func(ctx context.Context, it stream.Item) (stream.Item, error) {
		v, err := e.Eval(ctx, it)
		return it.With(v), err
	}), nil
}

func buildSet(arg op.Arg, _ op.Env) (stream.Stage, error) {
	el, err := args(arg, 1, -1)
	if err != nil {
		return nil, err
	}
	sets := make([]*eval.Assignment, len(el))
	for i, e := range el {
		if sets[i], err = eval.ParseAssignment(e, arg.Scope()...); err != nil {
			return nil, err
		}
	}
	// In order: each line sees what the lines before it set.
	return stream.Map(func(ctx context.Context, it stream.Item) (stream.Item, error) {
		for _, a := range sets {
			if err := a.Apply(ctx, it); err != nil {
				return it, err
			}
		}
		return it, nil
	}), nil
}

func buildToJSON(arg op.Arg, _ op.Env) (stream.Stage, error) {
	if err := noArg(arg); err != nil {
		return nil, err
	}
	return stream.Map(func(_ context.Context, it stream.Item) (stream.Item, error) {
		b, err := json.Marshal(it.Value)
		return it.With(string(b)), err
	}), nil
}

func buildToYAML(arg op.Arg, _ op.Env) (stream.Stage, error) {
	if err := noArg(arg); err != nil {
		return nil, err
	}
	return stream.Map(func(_ context.Context, it stream.Item) (stream.Item, error) {
		var b strings.Builder
		enc := yaml.NewEncoder(&b)
		enc.SetIndent(2)
		if err := enc.Encode(it.Value); err != nil {
			return it, err
		}
		if err := enc.Close(); err != nil {
			return it, err
		}
		return it.With(strings.TrimSuffix(b.String(), "\n")), nil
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
	if sep == "" {
		return splitter(strings.Fields), nil
	}
	if sep, err = separator(sep); err != nil {
		return nil, err
	}
	return splitter(func(s string) []string { return strings.Split(s, sep) }), nil
}

func splitter(split func(string) []string) stream.Stage {
	return stream.FlatMap(func(_ context.Context, it stream.Item) stream.Stream {
		parts := split(eval.Text(it.Value))
		items := make([]stream.Item, len(parts))
		for i, p := range parts {
			items[i] = it.With(p)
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
					items = append(items, it.With(rv.Index(i).Interface()))
				}
			case reflect.Map:
				keys := rv.MapKeys()
				sort.Slice(keys, func(i, j int) bool { return eval.Text(keys[i].Interface()) < eval.Text(keys[j].Interface()) })
				for _, k := range keys {
					items = append(items, it.With(map[string]any{"key": k.Interface(), "value": rv.MapIndex(k).Interface()}))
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
	args, err := optArg(arg)
	if err != nil {
		return nil, err
	}
	what, _ := keyOf("", nil) // without arguments: the item
	if args != "" {
		e, err := eval.CompilePrint(args, arg.Scope()...)
		if err != nil {
			return nil, err
		}
		what = e.Eval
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

func buildLast(arg op.Arg, _ op.Env) (stream.Stage, error) {
	n, err := argInt(arg)
	if err != nil {
		return nil, err
	}
	return stream.Last(n), nil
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
