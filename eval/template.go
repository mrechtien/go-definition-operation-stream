package eval

import (
	"fmt"
	"strings"

	"github.com/expr-lang/expr"
	"github.com/expr-lang/expr/ast"
)

// expandTemplates rewrites the double-quoted strings of src that hold
// {{ expression }} parts into the concatenation of their parts, each
// expression in its text form (see Text):
//
//	"Bearer {{def.token}}"  →  ("Bearer " + str(def.token))
//
// Inside such a string, \{ is a literal {, so \{{ is written as {{. A
// string in a {{ }} part may be written "as is" or \"escaped\", as the
// string around it asks for. Single-quoted and `raw` strings are left as
// written.
func expandTemplates(src string) (string, error) {
	var out strings.Builder
	for i := 0; i < len(src); {
		switch c := src[i]; c {
		case '\'', '`':
			j := skipQuoted(src, i)
			out.WriteString(src[i:j])
			i = j
		case '"':
			s, j, err := template(src, i)
			if err != nil {
				return "", err
			}
			out.WriteString(s)
			i = j
		default:
			out.WriteByte(c)
			i++
		}
	}
	return out.String(), nil
}

// skipQuoted returns the index after the string that starts at src[i].
// An unclosed string runs to the end: the compiler reports it.
func skipQuoted(src string, i int) int {
	q := src[i]
	for j := i + 1; j < len(src); j++ {
		switch {
		case src[j] == '\\' && q != '`':
			j++
		case src[j] == q:
			return j + 1
		}
	}
	return len(src)
}

// template reads the double-quoted string at src[i] and returns it as it
// is compiled, with the index after it.
func template(src string, i int) (string, int, error) {
	var parts []string
	var lit strings.Builder
	changed := false
	flush := func() {
		if lit.Len() > 0 {
			parts = append(parts, `"`+lit.String()+`"`)
			lit.Reset()
		}
	}
	j := i + 1
	for ; j < len(src); j++ {
		switch c := src[j]; {
		case c == '\\' && j+1 < len(src) && src[j+1] == '{':
			lit.WriteByte('{')
			changed = true
			j++
		case c == '\\' && j+1 < len(src):
			lit.WriteString(src[j : j+2])
			j++
		case c == '"':
			if !changed {
				return src[i : j+1], j + 1, nil
			}
			flush()
			if len(parts) == 0 {
				return `""`, j + 1, nil
			}
			return "(" + strings.Join(parts, " + ") + ")", j + 1, nil
		case strings.HasPrefix(src[j:], "{{"):
			end := templateEnd(src, j+2)
			if end < 0 {
				return "", 0, fmt.Errorf("{{ without }} in %s", src[i:])
			}
			// a \" in the part is a " of its own expression
			inner := strings.TrimSpace(strings.ReplaceAll(src[j+2:end], `\"`, `"`))
			if inner == "" {
				return "", 0, fmt.Errorf("empty {{ }} in %s", src[i:])
			}
			inner, err := expandTemplates(inner)
			if err != nil {
				return "", 0, err
			}
			flush()
			parts = append(parts, "str("+inner+")")
			changed = true
			j = end + 1
		default:
			lit.WriteByte(c)
		}
	}
	return src[i:], len(src), nil // unclosed: the compiler reports it
}

// templateEnd returns the index of the }} that closes the expression
// starting at src[i], or -1: braces of maps nest, strings are skipped,
// also \"escaped\" ones.
func templateEnd(src string, i int) int {
	depth := 0
	for j := i; j < len(src); j++ {
		switch src[j] {
		case '\\':
			if strings.HasPrefix(src[j:], `\"`) {
				k := strings.Index(src[j+2:], `\"`)
				if k < 0 {
					return -1
				}
				j += 2 + k + 1
			}
		case '"', '\'', '`':
			j = skipQuoted(src, j) - 1
		case '{':
			depth++
		case '}':
			if depth == 0 {
				if j+1 < len(src) && src[j+1] == '}' {
					return j
				}
				return -1
			}
			depth--
		}
	}
	return -1
}

// Literal returns the value of the expression if it is written as a
// literal: a number, a string without {{ }}, true, false, nil, or a list
// or map of those. Such a value is known before anything runs.
func (e *Expr) Literal() (any, bool) {
	if !literal(e.prog.Node()) {
		return nil, false
	}
	v, err := expr.Run(e.prog, map[string]any{})
	if err != nil {
		return nil, false
	}
	return v, true
}

func literal(n ast.Node) bool {
	switch x := n.(type) {
	case *ast.NilNode, *ast.IntegerNode, *ast.FloatNode, *ast.BoolNode, *ast.StringNode, *ast.ConstantNode:
		return true
	case *ast.UnaryNode:
		return (x.Operator == "-" || x.Operator == "+") && literal(x.Node)
	case *ast.ArrayNode:
		for _, el := range x.Nodes {
			if !literal(el) {
				return false
			}
		}
		return true
	case *ast.MapNode:
		for _, p := range x.Pairs {
			if !literal(p) {
				return false
			}
		}
		return true
	case *ast.PairNode:
		return literal(x.Key) && literal(x.Value)
	}
	return false
}
