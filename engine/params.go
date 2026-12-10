package engine

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/mrechtien/go-definition-operation-stream/eval"
	"github.com/mrechtien/go-definition-operation-stream/op"
	"github.com/mrechtien/go-definition-operation-stream/spec"
	"github.com/mrechtien/go-definition-operation-stream/stream"
)

// value is the value of a param: a literal or an expression, worked out
// per item, or an operation line, run for the item (with a copy of the
// ctx), whose one item is the value, or the list of all if it gives
// several.
type value struct {
	param op.Param
	text  string
	expr  *eval.Expr
	// pred is the compiled value of a Predicate param
	pred *eval.Expr
	run  stream.Stage
	// op is the operation of the line, for messages
	op string
	// fail is set for a required param not given
	fail error
}

// IncompleteError reports the steps of a draft that lines still to be
// written may fix: a required param that is not given, or an operation
// whose steps around it do not fit it yet (op.PendingError). The rest of
// the document compiled.
type IncompleteError struct {
	Steps []*StepError
}

func (e *IncompleteError) Error() string {
	msgs := make([]string, len(e.Steps))
	for i, s := range e.Steps {
		msgs[i] = s.Error()
	}
	return strings.Join(msgs, "\n")
}

func (v *value) String() string { return v.text }

func (v *value) Literal() (any, bool) {
	if v.expr == nil || v.fail != nil {
		return nil, false
	}
	return v.expr.Literal()
}

func (v *value) Eval(ctx context.Context, it stream.Item) (any, error) {
	x, err := v.eval(ctx, it)
	if err == nil {
		x, err = checkType(v.param, x)
	}
	if err != nil {
		return nil, fmt.Errorf("param %s: %w", v.param.Name, err)
	}
	return x, nil
}

func (v *value) eval(ctx context.Context, it stream.Item) (any, error) {
	if v.fail != nil {
		return nil, v.fail
	}
	if v.pred != nil {
		return v.pred, nil
	}
	if v.expr != nil {
		return v.expr.Eval(ctx, it)
	}
	in := eval.WithCtx(ctx, eval.CtxOf(ctx).Copy())
	items, err := stream.Collect(in, v.run(stream.Items(it)))
	if err != nil {
		return nil, err
	}
	switch len(items) {
	case 0:
		return nil, fmt.Errorf("%s gave no value", v.op)
	case 1:
		return items[0].Value, nil
	}
	list := make([]any, len(items))
	for i, it := range items {
		list[i] = it.Value
	}
	return list, nil
}

// value compiles the value of a param, as written on the line of s.
func (c *compiler) value(p op.Param, text string, s spec.Step) (*value, error) {
	v := &value{param: p, text: text}
	line, opensBlock, isOp, err := spec.OperationValue(text, s.Line)
	if p.Type == op.Predicate {
		if isOp {
			return nil, fmt.Errorf("param %s: expected %s, such as # > 0, not an operation line", p.Name, p.Type)
		}
		if v.pred, err = eval.CompilePredicate(text, c.scope...); err != nil {
			return nil, fmt.Errorf("param %s: %w", p.Name, err)
		}
		return v, nil
	}
	if !isOp {
		if v.expr, err = eval.Compile(text, c.scope...); err != nil {
			return nil, fmt.Errorf("param %s: %w", p.Name, err)
		}
		if lit, ok := v.expr.Literal(); ok {
			if _, err := checkType(p, lit); err != nil {
				return nil, fmt.Errorf("param %s: %w", p.Name, err)
			}
		}
		return v, nil
	}
	if err == nil && opensBlock {
		err = errors.New("an operation line in a param takes no ''' value")
	}
	if err != nil {
		return nil, fmt.Errorf("param %s: %w", p.Name, err)
	}
	if _, builtin := c.reg.Lookup(line.Op); !builtin && !c.isDef(line.Op) {
		return nil, fmt.Errorf(`param %s: %q is not an operation: a string is written in "quotes"`, p.Name, line.Op)
	}
	line.File, line.Indent = s.File, s.Indent
	st, _, err := c.step(line, nil)
	if err != nil {
		var se *StepError
		if errors.As(err, &se) {
			err = fmt.Errorf("%s: %w", se.Op, se.Err)
		}
		return nil, fmt.Errorf("param %s: %w", p.Name, err)
	}
	v.run, v.op = located(st, line), line.Op
	return v, nil
}

// bind reads the params given to an operation, name = value each, against
// those it declares, and adds the defaults of those not given. owner names
// the operation in messages.
func (c *compiler) bind(args []string, params []op.Param, owner string, s spec.Step) (map[string]op.Value, error) {
	declared := map[string]op.Param{}
	for _, p := range params {
		declared[p.Name] = p
	}
	out := map[string]op.Value{}
	for _, a := range args {
		name, text, ok := spec.CutParam(a)
		if !ok {
			return nil, fmt.Errorf("expected <param> = <value>, got %q (%s)", a, ParamList(params))
		}
		p, known := declared[name]
		if !known {
			return nil, fmt.Errorf("%s has no param %q (%s)", owner, name, ParamList(params))
		}
		if _, twice := out[name]; twice {
			return nil, fmt.Errorf("param %s is given twice", name)
		}
		if text == "" {
			return nil, fmt.Errorf("param %s: the value is missing after =", name)
		}
		v, err := c.value(p, text, s)
		if err != nil {
			return nil, err
		}
		out[name] = v
	}
	for _, p := range params {
		if _, given := out[p.Name]; given {
			continue
		}
		switch {
		case p.Default != "":
			v, err := c.value(p, p.Default, s)
			if err != nil {
				return nil, fmt.Errorf("the default of %w", err)
			}
			out[p.Name] = v
		case p.Required:
			// the rest is checked: the param may still be written on a
			// line below, in an editor
			err := &StepError{File: s.File, Line: s.Line, Op: s.Op, Err: fmt.Errorf("missing param %s = <value> (%s)", p.Name, ParamList(params))}
			c.incomplete = append(c.incomplete, err)
			out[p.Name] = &value{param: p, text: "", fail: err}
		}
	}
	return out, nil
}

// ParamList describes params for messages: params: a; b = 1.
func ParamList(params []op.Param) string {
	if len(params) == 0 {
		return "it has no params"
	}
	parts := make([]string, len(params))
	for i, p := range params {
		parts[i] = p.Name
		if p.Default != "" {
			parts[i] += " = " + p.Default
		}
	}
	return "params: " + strings.Join(parts, "; ")
}

// OpParams are the params of an operation declared with ops:, which take any
// value; those without a default are required.
func OpParams(d *spec.Operation) []op.Param {
	out := make([]op.Param, len(d.Params))
	for i, name := range d.Params {
		def := d.Defaults[name]
		out[i] = op.Param{Name: name, Default: def, Required: def == ""}
	}
	return out
}

// checkType checks x against the type of p and returns it as the
// operation takes it: a duration as a time.Duration, a choice as declared,
// a list as []any.
func checkType(p op.Param, x any) (any, error) {
	wrong := func() (any, error) {
		return nil, fmt.Errorf("expected %s, got %s", p.Type, eval.Describe(x))
	}
	switch p.Type {
	case op.Text:
		s, ok := x.(string)
		if !ok {
			return wrong()
		}
		if len(p.Choices) == 0 {
			return s, nil
		}
		if i := slices.IndexFunc(p.Choices, func(c string) bool { return strings.EqualFold(c, s) }); i >= 0 {
			return p.Choices[i], nil
		}
		return nil, fmt.Errorf("%q is not one of %s", s, strings.Join(p.Choices, ", "))
	case op.Number:
		switch x.(type) {
		case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, float32, float64:
			return x, nil
		}
		return wrong()
	case op.Bool:
		if _, ok := x.(bool); !ok {
			return wrong()
		}
	case op.Map:
		if _, ok := x.(map[string]any); !ok {
			return wrong()
		}
	case op.List:
		if x == nil {
			return wrong()
		}
		if l, ok := x.([]any); ok {
			return l, nil
		}
		r := reflect.ValueOf(x)
		if r.Kind() != reflect.Slice && r.Kind() != reflect.Array {
			return wrong()
		}
		l := make([]any, r.Len())
		for i := range l {
			l[i] = r.Index(i).Interface()
		}
		return l, nil
	case op.Duration:
		s, ok := x.(string)
		if !ok {
			return wrong()
		}
		d, err := time.ParseDuration(s)
		if err != nil {
			return nil, fmt.Errorf(`%q is not a duration such as "30s" or "1m30s"`, s)
		}
		return d, nil
	case op.Predicate:
		if _, ok := x.(*eval.Expr); !ok {
			return wrong()
		}
	}
	return x, nil
}
