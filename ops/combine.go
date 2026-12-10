package ops

import (
	"context"
	"fmt"
	"maps"
	"reflect"
	"strings"

	"github.com/mrechtien/go-definition-operation-stream/eval"
	"github.com/mrechtien/go-definition-operation-stream/op"
	"github.com/mrechtien/go-definition-operation-stream/stream"
)

func combiners() []op.Def {
	return []op.Def{
		{Name: "merge", Kind: op.Intermediate, Input: op.Expression, Usage: "<map expr>; ...", Doc: "merge the maps of the expressions into one, later keys win (merge: it; {a: 1} adds a key to the item); nil is skipped", Build: buildCombine("map", mergeMaps)},
		{Name: "concat", Kind: op.Intermediate, Input: op.Expression, Usage: "<list expr>; ...", Doc: "join the lists of the expressions into one (concat: it; [0] appends to the item); nil is skipped", Build: buildCombine("list", concatLists)},
	}
}

// buildCombine builds merge and concat: the values of the expressions,
// combined in order, per item. The item takes part only if written, as it.
func buildCombine(kind string, combine func(parts []any) (any, error)) func(op.Arg, op.Env) (stream.Stage, error) {
	return func(arg op.Arg, _ op.Env) (stream.Stage, error) {
		var srcs []string
		for i, el := range arg.Elements() {
			if i > 0 {
				srcs = append(srcs, el) // a `- ` line is one expression
				continue
			}
			parts, err := splitExprs(el)
			if err != nil {
				return nil, err
			}
			srcs = append(srcs, parts...)
		}
		if len(srcs) == 0 {
			hint := ""
			if kind == "map" {
				hint = " (a parallel block ends with gather)"
			}
			return nil, fmt.Errorf("expects one or more %s expressions, separated by ;%s", kind, hint)
		}
		exprs := make([]*eval.Expr, len(srcs))
		for i, s := range srcs {
			e, err := eval.Compile(s, arg.Scope()...)
			if err != nil {
				return nil, err
			}
			exprs[i] = e
		}
		return stream.Map(func(ctx context.Context, it stream.Item) (stream.Item, error) {
			var parts []any
			for _, e := range exprs {
				v, err := e.Eval(ctx, it)
				if err != nil {
					return stream.Item{}, err
				}
				if v != nil {
					parts = append(parts, v)
				}
			}
			v, err := combine(parts)
			return it.With(v), err
		}), nil
	}
}

func mergeMaps(parts []any) (any, error) {
	out := map[string]any{}
	for _, p := range parts {
		m, ok := p.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("merges maps, got %s", eval.Describe(p))
		}
		maps.Copy(out, m)
	}
	return out, nil
}

func concatLists(parts []any) (any, error) {
	out := []any{}
	for _, p := range parts {
		r := reflect.ValueOf(p)
		if r.Kind() != reflect.Slice && r.Kind() != reflect.Array {
			return nil, fmt.Errorf("joins lists, got %s", eval.Describe(p))
		}
		for i := range r.Len() {
			out = append(out, r.Index(i).Interface())
		}
	}
	return out, nil
}

// splitExprs splits expressions at the semicolons outside of strings and
// brackets.
func splitExprs(s string) ([]string, error) {
	var out []string
	depth, start := 0, 0
	push := func(end int) {
		if part := strings.TrimSpace(s[start:end]); part != "" {
			out = append(out, part)
		}
	}
	for i := 0; i < len(s); i++ {
		switch c := s[i]; c {
		case '"', '\'', '`':
			j := i + 1
			for ; j < len(s) && s[j] != c; j++ {
				if s[j] == '\\' && c != '`' {
					j++
				}
			}
			if j >= len(s) {
				return nil, fmt.Errorf("unclosed %c in %q", c, strings.TrimSpace(s))
			}
			i = j
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			depth--
		case ';':
			if depth == 0 {
				push(i)
				start = i + 1
			}
		}
	}
	push(len(s))
	return out, nil
}
