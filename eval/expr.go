package eval

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"sort"
	"strings"

	"github.com/expr-lang/expr"
	"github.com/expr-lang/expr/ast"
	"github.com/expr-lang/expr/vm"

	"github.com/mrechtien/go-defops/stream"
)

// Expr is a compiled expression, see https://expr-lang.org for the language.
type Expr struct {
	src   string
	prog  *vm.Program
	reqs  []string // ctx entries the expression requires
	defs  []string // the constants it requires
	names []string // the names it reads by themselves: params, sidechain names
	files []string // the file functions it calls, made per run
}

// functions available in every expression, on top of expr's builtins.
var functions = []expr.Option{
	expr.Function("str", func(args ...any) (any, error) {
		if len(args) != 1 {
			return nil, fmt.Errorf("str expects 1 argument, got %d", len(args))
		}
		return Text(args[0]), nil
	}, new(func(any) string)),
	expr.Function("sprintf", func(args ...any) (any, error) {
		format, ok := args[0].(string)
		if !ok {
			return nil, fmt.Errorf("sprintf expects a format string first, got %T", args[0])
		}
		return Sprintf(format, args[1:]...), nil
	}, new(func(string, ...any) string)),
	// merge and concat replace expr's own: they give the maps and lists
	// every other value is, and skip nil, so an optional part needs no ??.
	expr.Function("merge", func(args ...any) (any, error) {
		out := map[string]any{}
		for _, a := range args {
			if a == nil {
				continue
			}
			m, ok := a.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("merge merges maps, got %s", Describe(a))
			}
			maps.Copy(out, m)
		}
		return out, nil
	}, new(func(...any) map[string]any)),
	expr.Function("concat", func(args ...any) (any, error) {
		out := []any{}
		for _, a := range args {
			if a == nil {
				continue
			}
			r := reflect.ValueOf(a)
			if r.Kind() != reflect.Slice && r.Kind() != reflect.Array {
				return nil, fmt.Errorf("concat joins lists, got %s", Describe(a))
			}
			for i := range r.Len() {
				out = append(out, r.Index(i).Interface())
			}
		}
		return out, nil
	}, new(func(...any) []any)),
}

// Sprintf formats like fmt.Sprintf, except that %s, %v and %q take any
// value in its text form, the way values are printed everywhere else:
// numbers as written, lists and maps as JSON. The other verbs (%d, %f, %x,
// ...) work as in Go, width, precision and flags included.
func Sprintf(format string, args ...any) string {
	wrapped := make([]any, len(args))
	for i, a := range args {
		wrapped[i] = formatArg{a}
	}
	return fmt.Sprintf(format, wrapped...)
}

// formatArg formats a value for Sprintf.
type formatArg struct{ v any }

func (a formatArg) Format(f fmt.State, verb rune) {
	switch verb {
	case 's', 'v', 'q':
		if verb == 'v' {
			verb = 's'
		}
		fmt.Fprintf(f, fmt.FormatString(f, verb), Text(a.v))
	default:
		fmt.Fprintf(f, fmt.FormatString(f, verb), a.v)
	}
}

// CompilePrint compiles what print takes: one expression, whose value is
// printed in its text form (lists and maps as JSON), or a format and its
// arguments, as with CompileFormat:
//
//	ctx.user
//	"found %d in %s", it, ctx.file
func CompilePrint(args string, params ...string) (*Expr, error) {
	single, err := Compile(args, params...)
	if err == nil {
		if _, literal := single.prog.Node().(*ast.StringNode); !literal {
			return single, nil
		}
	}
	format, ferr := CompileFormat(args, params...)
	if ferr != nil && err != nil && !strings.HasPrefix(strings.TrimSpace(args), `"`) {
		if _, list := Compile("["+args+"]", params...); list != nil {
			return nil, err // not a list of values either: the expression is wrong
		}
	}
	return format, ferr
}

// CompileFormat compiles the arguments of a Sprintf call: a format, which
// must be a "string literal", then expressions, separated by commas:
//
//	"found %d in %s", it, ctx.file
//
// A literal format means data can never be taken for formatting verbs.
func CompileFormat(args string, params ...string) (*Expr, error) {
	args = strings.TrimSpace(args)
	if !strings.HasPrefix(args, `"`) {
		return nil, fmt.Errorf(`expected a "format" string first, then expressions: "found %%d", it; got %q`, args)
	}
	e, err := Compile("sprintf("+args+")", params...)
	if err != nil {
		if inner := errors.Unwrap(err); inner != nil {
			err = inner // the expr error, without the sprintf( ) wrapper's source
		}
		return nil, fmt.Errorf(`expected "format", <expr>, ...; got %q: %w`, args, err)
	}
	if call, ok := e.prog.Node().(*ast.CallNode); !ok || len(call.Arguments) == 0 {
		return nil, fmt.Errorf(`expected "format", <expr>, ...; got %q`, args)
	} else if _, literal := call.Arguments[0].(*ast.StringNode); !literal {
		return nil, fmt.Errorf(`the format must be a "string literal", got %q`, args)
	}
	e.src = args
	return e, nil
}

// Compile parses and compiles src. Besides functions and names declared
// with let, it may only refer to `it`, `ctx`, `def` and the names given,
// read by themselves: the params of the declared operation whose body it is
// in, and the names sidechains bind.
// A "double-quoted" string may hold {{ expression }} parts, replaced by
// their values in text form.
func Compile(src string, params ...string) (*Expr, error) {
	src = strings.TrimSpace(src)
	if src == "" {
		return nil, fmt.Errorf("empty expression")
	}
	expanded, err := expandTemplates(src)
	if err != nil {
		return nil, fmt.Errorf("invalid expression %q: %w", src, err)
	}
	prog, err := expr.Compile(expanded, append(slices.Clone(functions), pathFunctions...)...)
	if err != nil {
		return nil, fmt.Errorf("invalid expression %q: %w", src, err)
	}
	refs := collect(prog.Node())
	var read []string
	for _, name := range refs.unknown {
		if slices.Contains(params, name) {
			if !slices.Contains(read, name) {
				read = append(read, name)
			}
			continue
		}
		if name == Defs+"s" {
			return nil, fmt.Errorf("%q: unknown name %q: constants are read as %s.<name> now", src, name, Defs)
		}
		if len(params) > 0 {
			return nil, fmt.Errorf("%q: unknown name %q: use it, ctx.<name>, def.<name> or a name known here (%s)", src, name, strings.Join(params, ", "))
		}
		return nil, fmt.Errorf("%q: unknown name %q: use it, ctx.<name> or def.<name>", src, name)
	}
	return &Expr{src: src, prog: prog, reqs: refs.required, defs: refs.defs, names: read, files: refs.files}, nil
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

// Env returns every name visible to an expression evaluated for it.
func Env(ctx context.Context, it stream.Item) map[string]any {
	env := NamesOf(ctx, it)
	env[It], env[Ctx], env[Defs] = ItOf(ctx, it), CtxOf(ctx).Map(), DefsOf(ctx)
	return env
}

// Eval evaluates the expression for it.
func (e *Expr) Eval(ctx context.Context, it stream.Item) (any, error) {
	return e.run(ctx, it, CtxOf(ctx).Map(), nil)
}

// EvalWith evaluates the expression for it with extra values in ctx, which
// shadow those of the same name. ctx itself is not changed.
func (e *Expr) EvalWith(ctx context.Context, it stream.Item, extra map[string]any) (any, error) {
	c := maps.Clone(CtxOf(ctx).Map())
	if c == nil {
		c = map[string]any{}
	}
	maps.Copy(c, extra)
	return e.run(ctx, it, c, nil)
}

// subject is the name a predicate's # stands for, see CompilePredicate.
const subject = "__defops_subject"

// CompilePredicate compiles src, an expression in which # is a value given
// when it is evaluated, with EvalOn: `# > 0 && # <= 30`. It sees it, ctx,
// def and params like any expression.
func CompilePredicate(src string, params ...string) (*Expr, error) {
	src = strings.TrimSpace(src)
	if src == "" {
		return nil, fmt.Errorf("empty expression")
	}
	wrapped := "map([" + subject + "], " + src + ")[0]"
	e, err := Compile(wrapped, append(slices.Clone(params), subject)...)
	if err != nil {
		return nil, errors.New(strings.ReplaceAll(err.Error(), wrapped, src))
	}
	e.src = src
	return e, nil
}

// EvalOn evaluates a predicate (see CompilePredicate) for it, with # being
// x.
func (e *Expr) EvalOn(ctx context.Context, it stream.Item, x any) (any, error) {
	return e.run(ctx, it, CtxOf(ctx).Map(), map[string]any{subject: x})
}

// run evaluates the expression; given holds values of names that the item
// and ctx do not have, such as a predicate's subject.
func (e *Expr) run(ctx context.Context, it stream.Item, c, given map[string]any) (any, error) {
	defs := DefsOf(ctx)
	env := map[string]any{It: ItOf(ctx, it), Ctx: c, Defs: defs}
	for _, name := range e.files {
		env[name] = fileFunctions[name](DirOf(ctx))
	}
	if len(e.names) > 0 {
		names := NamesOf(ctx, it)
		for _, name := range e.names {
			v, ok := given[name]
			if !ok {
				v, ok = names[name]
			}
			if !ok {
				return nil, fmt.Errorf("%q: %s has no value here", e.src, name)
			}
			env[name] = v
		}
	}
	for _, name := range e.reqs {
		if _, ok := c[name]; !ok {
			hint := ""
			if _, isConst := defs[name]; isConst {
				hint = fmt.Sprintf("; %s is a constant: %s.%s", name, Defs, name)
			}
			if _, isParam := ParamsOf(ctx)[name]; isParam {
				hint = fmt.Sprintf("; %s is a param: read it by name, %s", name, name)
			}
			return nil, fmt.Errorf("%q: ctx has no %q (ctx: %s)%s", e.src, name, keys(c), hint)
		}
	}
	for _, name := range e.defs {
		if _, ok := defs[name]; !ok {
			return nil, fmt.Errorf("%q: defs has no %q (def: %s); constants are declared under def:", e.src, name, keys(defs))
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
	defs     []string // def.<name>, but not def?.<name>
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
		if isIdent && isName && !n.Optional {
			switch id.Value {
			case Ctx:
				c.required = append(c.required, prop.Value)
			case Defs:
				c.defs = append(c.defs, prop.Value)
			}
		}
	}
}

type refs struct {
	unknown  []string
	files    []string // the file functions called
	required []string
	defs     []string
}

func collect(root ast.Node) refs {
	c := &refCollector{callees: map[string]bool{}, declared: map[string]bool{}}
	ast.Walk(&root, c)
	var r refs
	for _, id := range c.idents {
		if id == It || id == Ctx || id == Defs || c.callees[id] || c.declared[id] {
			continue
		}
		r.unknown = append(r.unknown, id)
	}
	r.required, r.defs = c.required, c.defs
	for _, name := range FileFunctions() {
		if c.callees[name] && !c.declared[name] {
			r.files = append(r.files, name)
		}
	}
	return r
}
