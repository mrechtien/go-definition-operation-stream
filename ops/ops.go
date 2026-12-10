// Package ops holds the builtin commands. Each one is an op.Def; together
// they cover the operation kinds of the stream model:
//
//   - sources gather or generate data (range, values, read, exec)
//   - intermediate operations filter, map and reshape items
//   - aggregate operations fold the stream into one result
//
// Operations marked short-circuit stop the upstream as soon as their outcome
// is known.
package ops

import (
	"context"
	"fmt"
	"strconv"

	"github.com/mrechtien/go-definition-operation-stream/eval"
	"github.com/mrechtien/go-definition-operation-stream/op"
	"github.com/mrechtien/go-definition-operation-stream/stream"
)

// Builtins returns the definitions of all builtin commands.
func Builtins() []op.Def {
	var defs []op.Def
	defs = append(defs, sources()...)
	defs = append(defs, intermediates()...)
	defs = append(defs, httpOps()...)
	defs = append(defs, flow()...)
	defs = append(defs, prompts()...)
	defs = append(defs, writes()...)
	defs = append(defs, parallelOps()...)
	defs = append(defs, aggregates()...)
	return defs
}

// Registry returns a new registry holding the builtins. Register your own
// operations on it to extend the language.
func Registry() *op.Registry {
	return op.NewRegistry().MustRegister(Builtins()...)
}

// --- argument helpers ---------------------------------------------------

// args returns the elements of arg, failing unless there are min to max.
func args(arg op.Arg, min, max int) ([]string, error) {
	el := arg.Elements()
	switch {
	case len(el) < min && min == max:
		return nil, fmt.Errorf("expects %d argument(s), got %d", min, len(el))
	case len(el) < min:
		return nil, fmt.Errorf("expects at least %d argument(s), got %d", min, len(el))
	case max >= 0 && len(el) > max && max == 0:
		return nil, fmt.Errorf("takes no arguments, got %q", el)
	case max >= 0 && len(el) > max:
		return nil, fmt.Errorf("expects at most %d argument(s), got %d: %q", max, len(el), el)
	}
	return el, nil
}

func noArg(arg op.Arg) error {
	_, err := args(arg, 0, 0)
	return err
}

// oneArg returns the single argument.
func oneArg(arg op.Arg) (string, error) {
	el, err := args(arg, 1, 1)
	if err != nil {
		return "", err
	}
	return el[0], nil
}

// optArg returns the argument, or "" without one.
func optArg(arg op.Arg) (string, error) {
	el, err := args(arg, 0, 1)
	if err != nil || len(el) == 0 {
		return "", err
	}
	return el[0], nil
}

func argInt(arg op.Arg) (int, error) {
	s, err := oneArg(arg)
	if err != nil {
		return 0, err
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("expects a non-negative integer, got %q", s)
	}
	return n, nil
}

// separator reads the separator of join or split: a "string".
func separator(s string) (string, error) {
	v, err := eval.ParseLiteral(s)
	if err != nil {
		return "", err
	}
	sep, ok := v.(string)
	if !ok {
		return "", fmt.Errorf(`the separator is a string, written in "quotes": %q`, eval.Text(v))
	}
	return sep, nil
}

// fixedParam returns the value of a param that shapes the operation when
// the document loads, so it must be written as a literal; ok is false if
// it is not given.
func fixedParam(arg op.Arg, name string) (v any, ok bool, err error) {
	p, given := arg.Params()[name]
	if !given {
		return nil, false, nil
	}
	if _, literal := p.Literal(); !literal {
		return nil, false, fmt.Errorf("param %s: write it as a literal, such as %s = 4: it is fixed when the document loads", name, name)
	}
	v, err = p.Eval(context.Background(), stream.Item{})
	return v, true, err
}

// argExpr compiles the single argument as an expression.
func argExpr(arg op.Arg) (*eval.Expr, error) {
	s, err := oneArg(arg)
	if err != nil {
		return nil, err
	}
	return eval.Compile(s, arg.Scope()...)
}

// argKey compiles an optional expression; without one, the item's value is
// used.
func argKey(arg op.Arg) (valueOf, error) {
	s, err := optArg(arg)
	if err != nil {
		return nil, err
	}
	return keyOf(s, arg.Scope())
}

func keyOf(src string, params []string) (valueOf, error) {
	if src == "" {
		return func(_ context.Context, it stream.Item) (any, error) { return it.Value, nil }, nil
	}
	e, err := eval.Compile(src, params...)
	if err != nil {
		return nil, err
	}
	return e.Eval, nil
}

type valueOf func(context.Context, stream.Item) (any, error)
