package eval

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/expr-lang/expr"
	"github.com/expr-lang/expr/ast"
	"github.com/expr-lang/expr/vm"

	"github.com/mrechtien/fluent-shell-commands/stream"
)

// Expr is a compiled expression, see https://expr-lang.org for the language.
type Expr struct {
	src  string
	prog *vm.Program
	reqs []string // ctx entries the expression requires
}

// functions available in every expression, on top of expr's builtins.
var functions = []expr.Option{
	expr.Function("str", func(args ...any) (any, error) {
		if len(args) != 1 {
			return nil, fmt.Errorf("str expects 1 argument, got %d", len(args))
		}
		return Text(args[0]), nil
	}, new(func(any) string)),
}

// Compile parses and compiles src. Besides functions and names declared
// with let, it may only refer to `it` and `ctx`.
func Compile(src string) (*Expr, error) {
	src = strings.TrimSpace(src)
	if src == "" {
		return nil, fmt.Errorf("empty expression")
	}
	prog, err := expr.Compile(src, functions...)
	if err != nil {
		return nil, fmt.Errorf("invalid expression %q: %w", src, err)
	}
	refs := collect(prog.Node())
	if len(refs.unknown) > 0 {
		return nil, fmt.Errorf("%q: unknown name %q: use it or ctx.<name>", src, refs.unknown[0])
	}
	return &Expr{src: src, prog: prog, reqs: refs.required}, nil
}

// MustCompile is Compile for expressions known to be valid.
func MustCompile(src string) *Expr {
	e, err := Compile(src)
	if err != nil {
		panic(err)
	}
	return e
}

// String returns the source of the expression.
func (e *Expr) String() string { return e.src }

// Eval evaluates the expression for it.
func (e *Expr) Eval(ctx context.Context, it stream.Item) (any, error) {
	env := Env(ctx, it)
	c := env[Ctx].(map[string]any)
	for _, name := range e.reqs {
		if _, ok := c[name]; !ok {
			return nil, fmt.Errorf("%q: ctx has no %q (ctx: %s)", e.src, name, keys(c))
		}
	}
	out, err := expr.Run(e.prog, env)
	if err != nil {
		return nil, fmt.Errorf("%q: %w", e.src, err)
	}
	return out, nil
}

// Bool evaluates the expression for it and requires a boolean result.
func (e *Expr) Bool(ctx context.Context, it stream.Item) (bool, error) {
	out, err := e.Eval(ctx, it)
	if err != nil {
		return false, err
	}
	b, ok := out.(bool)
	if !ok {
		return false, fmt.Errorf("%q: expected a boolean, got %T", e.src, out)
	}
	return b, nil
}

func keys(m map[string]any) string {
	if len(m) == 0 {
		return "empty"
	}
	names := make([]string, 0, len(m))
	for k := range m {
		names = append(names, k)
	}
	sort.Strings(names)
	return strings.Join(names, ", ")
}

// refCollector finds the names an expression refers to.
type refCollector struct {
	idents   []string
	callees  map[string]bool
	declared map[string]bool
	required []string // ctx.<name>, but not ctx?.<name>
}

func (c *refCollector) Visit(node *ast.Node) {
	switch n := (*node).(type) {
	case *ast.IdentifierNode:
		c.idents = append(c.idents, n.Value)
	case *ast.CallNode:
		if id, ok := n.Callee.(*ast.IdentifierNode); ok {
			c.callees[id.Value] = true
		}
	case *ast.VariableDeclaratorNode:
		c.declared[n.Name] = true
	case *ast.MemberNode:
		id, isIdent := n.Node.(*ast.IdentifierNode)
		prop, isName := n.Property.(*ast.StringNode)
		if isIdent && isName && id.Value == Ctx && !n.Optional {
			c.required = append(c.required, prop.Value)
		}
	}
}

type refs struct {
	unknown  []string
	required []string
}

func collect(root ast.Node) refs {
	c := &refCollector{callees: map[string]bool{}, declared: map[string]bool{}}
	ast.Walk(&root, c)
	var r refs
	for _, id := range c.idents {
		if id == It || id == Ctx || c.callees[id] || c.declared[id] {
			continue
		}
		r.unknown = append(r.unknown, id)
	}
	r.required = c.required
	return r
}
