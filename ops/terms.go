package ops

import (
	"context"
	"fmt"
	"math"
	"regexp"
	"strings"

	"github.com/mrechtien/go-definition-operation-stream/eval"
	"github.com/mrechtien/go-definition-operation-stream/op"
	"github.com/mrechtien/go-definition-operation-stream/stream"
)

// A term is a value as an operation with Input Values writes it: a
// literal, or def.<name>, a constant, known when a run starts.
type term struct {
	lit any
	// def is the name of the constant, or ""
	def string
}

var constRef = regexp.MustCompile(`^` + eval.Defs + `\.([A-Za-z_][A-Za-z0-9_]*)$`)

// parseTerm reads a literal or def.<name>.
func parseTerm(s string) (term, error) {
	if m := constRef.FindStringSubmatch(strings.TrimSpace(s)); m != nil {
		return term{def: m[1]}, nil
	}
	v, err := eval.ParseLiteral(s)
	if err != nil {
		return term{}, fmt.Errorf("%w; or def.<name>, a constant", err)
	}
	return term{lit: v}, nil
}

// parseTerms reads each of texts as a term.
func parseTerms(texts []string) ([]term, error) {
	out := make([]term, len(texts))
	for i, s := range texts {
		t, err := parseTerm(s)
		if err != nil {
			return nil, err
		}
		out[i] = t
	}
	return out, nil
}

// whole reads a term that is a whole number, as written in a range or a
// pause: digits, or def.<name>. Unlike a literal, a number in quotes is
// none.
func whole(s string) (term, error) {
	s = strings.TrimSpace(s)
	if constRef.MatchString(s) {
		return parseTerm(s)
	}
	if !eval.IsNumber(s) {
		return term{}, fmt.Errorf("%q is not a whole number or def.<name>", s)
	}
	return parseTerm(s)
}

// value is the term's value in the run of ctx.
func (t term) value(ctx context.Context) (any, error) {
	if t.def == "" {
		return t.lit, nil
	}
	v, ok := eval.DefsOf(ctx)[t.def]
	if !ok {
		return nil, fmt.Errorf("%s.%s is not declared", eval.Defs, t.def)
	}
	return v, nil
}

// withTerms builds a stage from the values of terms: now if they are all
// literals, so mistakes show when the document loads; otherwise when a
// run starts, once its constants are known.
func withTerms(terms []term, build func(values []any) (stream.Stage, error)) (stream.Stage, error) {
	literal := true
	for _, t := range terms {
		literal = literal && t.def == ""
	}
	if literal {
		values := make([]any, len(terms))
		for i, t := range terms {
			values[i] = t.lit
		}
		return build(values)
	}
	return func(in stream.Stream) stream.Stream {
		return func(ctx context.Context, yield func(stream.Item) bool) error {
			values := make([]any, len(terms))
			for i, t := range terms {
				v, err := t.value(ctx)
				if err != nil {
					return err
				}
				values[i] = v
			}
			st, err := build(values)
			if err != nil {
				return err
			}
			return st(in)(ctx, yield)
		}
	}, nil
}

// toInt returns v as an int, if it is a whole number.
func toInt(v any) (int, error) {
	switch n := v.(type) {
	case int:
		return n, nil
	case float64:
		if n == math.Trunc(n) && math.Abs(n) < 1<<53 {
			return int(n), nil
		}
	}
	return 0, fmt.Errorf("expects a whole number, got %s", eval.Describe(v))
}

// countTerm reads the one value of limit, skip or last: a whole number
// >= 0, or def.<name>.
func countTerm(arg op.Arg, build func(n int) stream.Stage) (stream.Stage, error) {
	s, err := oneArg(arg)
	if err != nil {
		return nil, err
	}
	t, err := whole(s)
	if err != nil {
		return nil, err
	}
	return withTerms([]term{t}, func(v []any) (stream.Stage, error) {
		n, err := toInt(v[0])
		if err != nil || n < 0 {
			return nil, fmt.Errorf("expects a non-negative integer, got %s", eval.Text(v[0]))
		}
		return build(n), nil
	})
}

// separatorTerm reads the separator of join or split: a "string", or
// def.<name>.
func separatorTerm(s string, build func(sep string) stream.Stage) (stream.Stage, error) {
	t, err := parseTerm(s)
	if err != nil {
		return nil, err
	}
	return withTerms([]term{t}, func(v []any) (stream.Stage, error) {
		sep, ok := v[0].(string)
		if !ok {
			return nil, fmt.Errorf(`the separator is a string, written in "quotes": got %s`, eval.Describe(v[0]))
		}
		return build(sep), nil
	})
}
