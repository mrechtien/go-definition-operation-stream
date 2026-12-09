// Package ops holds the builtin commands. Each one is an op.Def; together
// they cover the operation kinds of the stream model:
//
//   - sources gather or generate data (range, values, read, exec)
//   - intermediate operations filter, map and reshape items
//   - terminal operations aggregate the stream into one result
//
// Operations marked short-circuit stop the upstream as soon as their outcome
// is known.
package ops

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/mrechtien/fluent-shell-commands/eval"
	"github.com/mrechtien/fluent-shell-commands/op"
	"github.com/mrechtien/fluent-shell-commands/stream"
)

// Builtins returns the definitions of all builtin commands.
func Builtins() []op.Def {
	var defs []op.Def
	defs = append(defs, sources()...)
	defs = append(defs, intermediates()...)
	defs = append(defs, flow()...)
	defs = append(defs, parallelOps()...)
	defs = append(defs, terminals()...)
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

// options separates an operator's values into positional ones and options
// written as name=value, with the value read as a literal. Only the allowed
// names are accepted, each at most once. A quoted value is never an option,
// so "a=b.txt" is positional.
func options(arg op.Arg, allowed ...string) ([]string, map[string]any, error) {
	var positional []string
	opts := map[string]any{}
	for _, el := range arg.Elements() {
		name, value, ok := strings.Cut(el, "=")
		name = strings.TrimSpace(name)
		if !ok || strings.HasPrefix(name, `"`) || !eval.ValidName(name) {
			positional = append(positional, el)
			continue
		}
		if !slices.Contains(allowed, name) {
			if len(allowed) == 0 {
				return nil, nil, fmt.Errorf("takes no options, got %q", name)
			}
			return nil, nil, fmt.Errorf("unknown option %q (options: %s)", name, strings.Join(allowed, ", "))
		}
		if _, dup := opts[name]; dup {
			return nil, nil, fmt.Errorf("option %q is given twice", name)
		}
		opts[name] = eval.Literal(value)
	}
	return positional, opts, nil
}

// argExpr compiles the single argument as an expression.
func argExpr(arg op.Arg) (*eval.Expr, error) {
	s, err := oneArg(arg)
	if err != nil {
		return nil, err
	}
	return eval.Compile(s)
}

// argKey compiles an optional expression; without one, the item's value is
// used.
func argKey(arg op.Arg) (valueOf, error) {
	s, err := optArg(arg)
	if err != nil {
		return nil, err
	}
	return keyOf(s)
}

func keyOf(src string) (valueOf, error) {
	if src == "" {
		return func(_ context.Context, it stream.Item) (any, error) { return it.Value, nil }, nil
	}
	e, err := eval.Compile(src)
	if err != nil {
		return nil, err
	}
	return e.Eval, nil
}

type valueOf func(context.Context, stream.Item) (any, error)
