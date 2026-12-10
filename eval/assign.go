package eval

import (
	"context"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/expr-lang/expr/ast"
	"github.com/expr-lang/expr/parser"

	"github.com/mrechtien/go-definition-operation-stream/stream"
)

// SetForm is how a ctx assignment is written.
const SetForm = Ctx + ".<name> = <expr>, " + Ctx + ".<name> += <expr>, " + Ctx + ".<name>[<key>] = <expr>"

// Assignment changes a value in ctx, written the way the value is read:
//
//	ctx.total = it               # bind a name (a new one or replace it)
//	ctx.seen = {}                # an empty map, ctx.list = [] an empty list
//	ctx.list += it               # append to a list; add to a number or string
//	ctx.seen[it.id] = it         # set a key of a map
//	ctx.list[0] = it             # replace an element; -1 is the last one
//	ctx.user.name = "x"          # keys go any depth: ctx.a.b[0].c
//
// A ctx name is always written ctx.<name>, the same as when it is read. it
// is read-only: map is how an item changes.
type Assignment struct {
	// Name is the ctx name the assignment changes.
	Name  string
	path  []key
	add   bool
	value *Expr
}

// key is one step of a path: a constant, or an expression evaluated per item.
type key struct {
	lit  any
	expr *Expr
}

// ParseAssignment reads `target = expr` or `target += expr`.
// params are the params of the declared operation it is in, which the
// value and positions may read.
func ParseAssignment(s string, params ...string) (*Assignment, error) {
	lhs, add, rhs, ok := splitAssignment(s)
	if !ok {
		return nil, fmt.Errorf("expected %s; got %q", SetForm, strings.TrimSpace(s))
	}
	a, err := parseTarget(strings.TrimSpace(lhs), params)
	if err != nil {
		return nil, err
	}
	if a.value, err = Compile(rhs, params...); err != nil {
		return nil, err
	}
	a.add = add
	return a, nil
}

// splitAssignment cuts s at its first = or += outside quotes and brackets
// that is not part of ==, !=, <= or >=.
func splitAssignment(s string) (lhs string, add bool, rhs string, ok bool) {
	depth := 0
	var quote byte
	for i := 0; i < len(s); i++ {
		ch := s[i]
		switch {
		case quote != 0:
			if ch == '\\' {
				i++
			} else if ch == quote {
				quote = 0
			}
		case ch == '"' || ch == '\'' || ch == '`':
			quote = ch
		case strings.IndexByte("([{", ch) >= 0:
			depth++
		case strings.IndexByte(")]}", ch) >= 0:
			depth--
		case ch == '=' && depth == 0:
			if i+1 < len(s) && s[i+1] == '=' {
				i++ // ==
				continue
			}
			if i > 0 && strings.IndexByte("!<>=", s[i-1]) >= 0 {
				continue
			}
			if i > 0 && s[i-1] == '+' {
				return s[:i-1], true, s[i+1:], true
			}
			return s[:i], false, s[i+1:], true
		}
	}
	return "", false, "", false
}

func parseTarget(lhs string, params []string) (*Assignment, error) {
	wrong := func(why string) (*Assignment, error) {
		return nil, fmt.Errorf("cannot set %q: %s", lhs, why)
	}
	if lhs == "" {
		return nil, fmt.Errorf("expected %s; the target is missing", SetForm)
	}
	tree, err := parser.Parse(lhs)
	if err != nil {
		return wrong("expected " + SetForm)
	}
	var props []ast.Node
	n := tree.Node
	for {
		switch m := n.(type) {
		case *ast.MemberNode:
			if m.Optional {
				return wrong("?. reads a value that may be missing; set writes, use ctx.<name>")
			}
			props = append([]ast.Node{m.Property}, props...)
			n = m.Node
			continue
		case *ast.ChainNode:
			return wrong("?. reads a value that may be missing; set writes, use ctx.<name>")
		case *ast.IdentifierNode:
			root := m.Value
			if root == It {
				return wrong("it is read-only; use map to change the item")
			}
			if root == Defs {
				return wrong("defs are constants, read-only: declare them under def:, or set a ctx name instead")
			}
			if slices.Contains(params, root) {
				return wrong(fmt.Sprintf("%s is a param, read-only; set a ctx name instead, %s.<name>", root, Ctx))
			}
			if root != Ctx {
				return wrong(fmt.Sprintf("write %s.%s: a ctx name is always written %s.<name>, as when it is read", Ctx, lhs, Ctx))
			}
			if len(props) == 0 {
				return wrong("ctx is the whole context; set a name in it, ctx.<name>")
			}
			name, isName := props[0].(*ast.StringNode)
			if !isName {
				return wrong("a ctx name is a word: ctx.<name>")
			}
			root, props = name.Value, props[1:]
			if err := CheckName(root); err != nil {
				if root == It || root == Ctx {
					return wrong("it is the item and read-only; ctx is the context")
				}
				return nil, err
			}
			a := &Assignment{Name: root}
			for _, p := range props {
				k, err := pathKey(p, params)
				if err != nil {
					return nil, fmt.Errorf("cannot set %q: %w", lhs, err)
				}
				a.path = append(a.path, k)
			}
			return a, nil
		case *ast.CallNode:
			return wrong("a call gives a value; set needs a place, " + SetForm)
		case *ast.SliceNode:
			return wrong("a slice cannot be set; set one position, ctx.<name>[<n>]")
		}
		return wrong("expected " + SetForm)
	}
}

func pathKey(n ast.Node, params []string) (key, error) {
	switch c := n.(type) {
	case *ast.StringNode:
		return key{lit: c.Value}, nil
	case *ast.IntegerNode:
		return key{lit: c.Value}, nil
	}
	e, err := Compile(n.String(), params...)
	if err != nil {
		return key{}, err
	}
	return key{expr: e}, nil
}

// Apply evaluates the assignment for it and changes the ctx of the chain
// running in ctx.
func (a *Assignment) Apply(ctx context.Context, it stream.Item) error {
	keys := make([]any, len(a.path))
	for i, k := range a.path {
		if k.expr == nil {
			keys[i] = k.lit
			continue
		}
		v, err := k.expr.Eval(ctx, it)
		if err != nil {
			return err
		}
		keys[i] = v
	}
	v, err := a.value.Eval(ctx, it)
	if err != nil {
		return err
	}
	c := CtxOf(ctx)
	label := Ctx + "." + a.Name
	old, exists := c.Get(a.Name)
	if len(keys) == 0 {
		if a.add {
			if !exists {
				return fmt.Errorf("%s does not exist yet: += needs a list, number or string to add to; start it with %s = ...", label, label)
			}
			if v, err = addTo(label, old, v); err != nil {
				return err
			}
		}
		c.Set(a.Name, v)
		return nil
	}
	if !exists {
		return fmt.Errorf("ctx has no %q (ctx: %s)", a.Name, keys0(c))
	}
	updated, err := change(label, old, keys, a.add, v)
	if err != nil {
		return err
	}
	c.Set(a.Name, updated)
	return nil
}

func keys0(c *Context) string {
	if c.Len() == 0 {
		return "empty"
	}
	return strings.Join(c.Names(), ", ")
}

// change returns a copy of container with the value at path replaced by v,
// or v added to it. The containers along the path are copied; nothing is
// changed in place.
func change(label string, container any, path []any, add bool, v any) (any, error) {
	k, last := path[0], len(path) == 1
	rv := reflect.ValueOf(container)
	switch {
	case container == nil:
		return nil, fmt.Errorf("%s is empty (nil): not a list or map", label)
	case rv.Kind() == reflect.Map:
		name, ok := k.(string)
		if !ok {
			return nil, fmt.Errorf("%s is a map: its keys are strings, got %s %s (use str())", label, typeName(k), Text(k))
		}
		m, err := toMap(label, rv)
		if err != nil {
			return nil, err
		}
		at := label + keyLabel(name)
		cur, exists := m[name]
		switch {
		case last && !add:
			m[name] = v
		case !exists:
			return nil, fmt.Errorf("%s has no key %q", label, name)
		case last:
			if m[name], err = addTo(at, cur, v); err != nil {
				return nil, err
			}
		default:
			if m[name], err = change(at, cur, path[1:], add, v); err != nil {
				return nil, err
			}
		}
		return m, nil
	case rv.Kind() == reflect.Slice || rv.Kind() == reflect.Array:
		pos, ok := position(k)
		if !ok {
			return nil, fmt.Errorf("%s is a list: use a position [n], got %s %s", label, typeName(k), Text(k))
		}
		list := toList(rv)
		i := pos
		if i < 0 {
			i += len(list)
		}
		if i < 0 || i >= len(list) {
			return nil, fmt.Errorf("%s: position %d is out of range (len %d); += appends", label, pos, len(list))
		}
		at := fmt.Sprintf("%s[%d]", label, pos)
		var err error
		switch {
		case last && !add:
			list[i] = v
		case last:
			list[i], err = addTo(at, list[i], v)
		default:
			list[i], err = change(at, list[i], path[1:], add, v)
		}
		if err != nil {
			return nil, err
		}
		return list, nil
	}
	return nil, fmt.Errorf("%s is a %s, not a list or map", label, typeName(container))
}

// addTo is +=: append to a list, add numbers, join strings.
func addTo(label string, old, v any) (any, error) {
	rv := reflect.ValueOf(old)
	if old != nil && (rv.Kind() == reflect.Slice || rv.Kind() == reflect.Array) {
		return append(toList(rv), v), nil
	}
	if s, ok := old.(string); ok {
		if t, ok := v.(string); ok {
			return s + t, nil
		}
		return nil, fmt.Errorf("%s is a string: += adds a string, got %s (use str())", label, typeName(v))
	}
	if a, aInt, ok := number(old); ok {
		b, bInt, ok := number(v)
		if !ok {
			return nil, fmt.Errorf("%s is a number: += adds a number, got %s", label, typeName(v))
		}
		if aInt && bInt {
			return int(a + b), nil
		}
		return a + b, nil
	}
	return nil, fmt.Errorf("%s is a %s: += adds to a list, number or string", label, typeName(old))
}

func number(v any) (f float64, isInt bool, ok bool) {
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return float64(rv.Int()), true, true
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return float64(rv.Uint()), true, true
	case reflect.Float32, reflect.Float64:
		return rv.Float(), false, true
	}
	return 0, false, false
}

// position reads a list position: an integer, or a float without fraction.
func position(k any) (int, bool) {
	f, isInt, ok := number(k)
	if !ok || (!isInt && f != math.Trunc(f)) {
		return 0, false
	}
	return int(f), true
}

// toList copies any list into a new []any.
func toList(rv reflect.Value) []any {
	out := make([]any, rv.Len(), rv.Len()+1)
	for i := range out {
		out[i] = rv.Index(i).Interface()
	}
	return out
}

// toMap copies a map with string keys into a new map[string]any.
func toMap(label string, rv reflect.Value) (map[string]any, error) {
	if rv.Type().Key().Kind() != reflect.String {
		return nil, fmt.Errorf("%s is a map with %s keys; only string keys can be set", label, rv.Type().Key())
	}
	out := make(map[string]any, rv.Len()+1)
	for it := rv.MapRange(); it.Next(); {
		out[it.Key().String()] = it.Value().Interface()
	}
	return out, nil
}

func keyLabel(k string) string {
	if identifier.MatchString(k) {
		return "." + k
	}
	return "[" + strconv.Quote(k) + "]"
}

func typeName(v any) string {
	if v == nil {
		return "nil"
	}
	switch reflect.ValueOf(v).Kind() {
	case reflect.Map:
		return "map"
	case reflect.Slice, reflect.Array:
		return "list"
	case reflect.String:
		return "string"
	case reflect.Bool:
		return "bool"
	}
	if _, _, ok := number(v); ok {
		return "number"
	}
	return fmt.Sprintf("%T", v)
}
