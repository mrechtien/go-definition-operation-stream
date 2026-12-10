package lang

import (
	"fmt"
	"strings"

	"github.com/mrechtien/go-definition-operation-stream/engine"
	"github.com/mrechtien/go-definition-operation-stream/op"
	"github.com/mrechtien/go-definition-operation-stream/spec"
)

// GroupParams holds the params of an operation.
const GroupParams = "params"

// named completes the params of an operation that takes them by name, such
// as http or a call of a declared op: the names not given yet, the
// choices of a param that has them, and in a value, an operation line or
// an expression.
func (c completer) named(owner string, params []op.Param, text string) Completion {
	given, cur := splitTyped(text)
	hint := owner + ": <param> = <value>; ... (" + engine.ParamList(params) + ")"
	name, value, hasEq := strings.Cut(cur, "=")
	if !hasEq {
		out := Completion{Prefix: strings.TrimSpace(cur), Hint: hint}
		taken := map[string]bool{}
		for _, g := range given {
			if n, _, ok := spec.CutParam(g); ok {
				taken[n] = true
			}
		}
		for _, p := range params {
			if !taken[p.Name] && strings.HasPrefix(p.Name, out.Prefix) {
				out.Candidates = append(out.Candidates, Candidate{Value: p.Name + " = ", Description: p.Describe(), Group: GroupParams})
			}
		}
		return out
	}
	name = strings.TrimSpace(name)
	var p *op.Param
	for i := range params {
		if params[i].Name == name {
			p = &params[i]
		}
	}
	if p == nil {
		return Completion{Hint: fmt.Sprintf("%s has no param %q (%s)", owner, name, engine.ParamList(params))}
	}
	value = strings.TrimLeft(value, " ")
	phint := name + ": " + p.Describe()
	if len(p.Choices) > 0 && (value == "" || strings.HasPrefix(value, `"`)) {
		out := Completion{Prefix: value, Hint: phint}
		typed := strings.ToLower(strings.TrimPrefix(value, `"`))
		for _, ch := range p.Choices {
			if strings.HasPrefix(strings.ToLower(ch), typed) {
				out.Candidates = append(out.Candidates, Candidate{Value: `"` + ch + `"`, Description: "a choice of " + name, Group: GroupParams})
			}
		}
		return out
	}
	if _, _, isOp, _ := spec.OperationValue(value, 0); isOp {
		sub := c
		sub.indent = 1 // no keywords: a value is not a declaration
		out := sub.line(value)
		out.Hint = or(out.Hint, phint)
		return out
	}
	out := c.expression(value)
	if value != "" && operationPrefix(value) {
		// it may become an operation line: offer the operations too
		ops := c.operationsOnly(value)
		out.Prefix = value
		out.Candidates = append(out.Candidates, ops.Candidates...)
	}
	out.Hint = or(out.Hint, phint+`; a literal ("text", 1, true, {a: 1}, [1]), an expression, or an operation line such as read: file.json`)
	return out
}

// splitTyped splits the params typed so far into those given and the one
// being typed, which is "" after a ;. An unclosed quote is the one being
// typed.
func splitTyped(text string) (given []string, cur string) {
	parts, err := spec.SplitParams(text)
	unclosed := err != nil
	if unclosed {
		if parts, err = spec.SplitParams(text + `"`); err != nil {
			return nil, text
		}
	}
	if strings.HasSuffix(strings.TrimRight(text, " "), ";") || len(parts) == 0 {
		return parts, ""
	}
	cur = parts[len(parts)-1]
	if unclosed {
		cur = strings.TrimSuffix(cur, `"`)
	}
	return parts[:len(parts)-1], cur
}

// operationPrefix reports whether text could be the start of an operation
// name.
func operationPrefix(text string) bool {
	return spec.ValidWord(text) || strings.HasPrefix(spec.DefCall, text) || strings.HasPrefix(text, spec.DefCall)
}

// operationsOnly returns the operation candidates for prefix, without the
// keywords.
func (c completer) operationsOnly(prefix string) Completion {
	sub := c
	sub.indent = 1
	out := sub.operations(prefix)
	var keep []Candidate
	for _, cand := range out.Candidates {
		if cand.Group != GroupKeywords {
			keep = append(keep, cand)
		}
	}
	out.Candidates = keep
	return out
}
