package engine

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/mrechtien/go-definition-operation-stream/eval"
	"github.com/mrechtien/go-definition-operation-stream/op"
	"github.com/mrechtien/go-definition-operation-stream/spec"
)

// UndeclaredError reports constants that steps read but no def: declares,
// and operations that steps call but no ops: declares, such as one that was
// renamed or removed while still in use.
type UndeclaredError struct {
	Refs []Ref
	// Consts and Ops are the names that are declared.
	Consts, Ops []string
}

// Ref is a constant read, or a declared operation called, by the step at
// Line.
type Ref struct {
	// File is the included file of the step, or "" for the document.
	File string
	Line int
	Name string
	Op   bool
	// Below is set when a constant reads one declared below it.
	Below bool
}

func (r Ref) String() string {
	if r.Op {
		return spec.DefCall + r.Name
	}
	return eval.Defs + "." + r.Name
}

func (e *UndeclaredError) Error() string {
	parts := make([]string, len(e.Refs))
	consts, ops := false, false
	for i, r := range e.Refs {
		parts[i] = fmt.Sprintf("%s: %s is not declared", spec.At(r.File, r.Line), r)
		if r.Below {
			parts[i] = fmt.Sprintf("%s: %s is declared below it: a constant reads only those above it", spec.At(r.File, r.Line), r)
		}
		consts, ops = consts || !r.Op, ops || r.Op
	}
	var declared []string
	list := func(what string, names []string) {
		if len(names) == 0 {
			declared = append(declared, "no "+what+" yet")
			return
		}
		declared = append(declared, what+": "+strings.Join(names, ", "))
	}
	if consts {
		list("constants", e.Consts)
	}
	if ops {
		list("ops", e.Ops)
	}
	return strings.Join(parts, "; ") + " (" + strings.Join(declared, "; ") + ")"
}

var (
	// def.name in an expression; def?.name may be missing
	exprConst = regexp.MustCompile(`\b` + eval.Defs + `(\??)\.([A-Za-z_][A-Za-z0-9_]*)`)
	// $def_name or ${def_name} in a shell line
	shellConst = regexp.MustCompile(`\$\{?` + eval.ShellDefs + `([A-Za-z_][A-Za-z0-9_]*)`)
)

// checkDefs finds the constants the document reads and the operations it
// calls, in the chain and in the declared operations, that it does not
// declare.
func checkDefs(reg *op.Registry, doc *spec.Document) error {
	e := &UndeclaredError{}
	consts, defs := map[string]bool{}, map[string]bool{}
	for _, k := range doc.Consts {
		consts[k.Name] = true
		e.Consts = append(e.Consts, k.Name)
	}
	for _, o := range doc.Operations {
		defs[o.Name] = true
		e.Ops = append(e.Ops, o.Name)
	}
	check := func(s spec.Step, line int, known map[string]bool) {
		if called, ok := spec.CalledDef(s.Op); ok && !defs[called] {
			e.Refs = append(e.Refs, Ref{File: s.File, Line: line, Name: called, Op: true})
		}
		for _, name := range constsRead(reg, s) {
			if !known[name] {
				e.Refs = append(e.Refs, Ref{File: s.File, Line: line, Name: name, Below: consts[name]})
			}
		}
	}
	// a constant's operation line reads the constants above it
	above := map[string]bool{}
	for _, k := range doc.Consts {
		if k.Chain != nil {
			s := *k.Chain
			s.File = k.File
			check(s, k.Line, above)
		}
		above[k.Name] = true
	}
	var walk func(steps []spec.Step)
	walk = func(steps []spec.Step) {
		for _, s := range steps {
			check(s, s.Line, consts)
			walk(s.Children)
		}
	}
	for _, o := range doc.Operations {
		walk(o.Steps)
	}
	walk(doc.Steps)
	if len(e.Refs) > 0 {
		// the included files first, in the order they came in, then the
		// document
		order := map[string]int{"": len(e.Refs)}
		for _, r := range e.Refs {
			if _, ok := order[r.File]; !ok {
				order[r.File] = len(order)
			}
		}
		slices.SortStableFunc(e.Refs, func(a, b Ref) int {
			if a.File != b.File {
				return order[a.File] - order[b.File]
			}
			return a.Line - b.Line
		})
		return e
	}
	return nil
}

// constsRead returns the constants step s reads: in an expression, as
// def.<name> outside string literals; in a shell line, as $def_<name>
// outside single quotes.
func constsRead(reg *op.Registry, s spec.Step) []string {
	texts := append([]string{s.Inline}, s.Values...)
	d, builtin := reg.Lookup(s.Op)
	var out []string
	switch {
	case builtin && d.Shell:
		for _, t := range texts {
			for _, m := range shellConst.FindAllStringSubmatch(blankQuoted(t, "'"), -1) {
				out = append(out, m[1])
			}
		}
	case (builtin && (d.Input == op.Expression || d.Input == op.Values)) || isCall(s.Op):
		for _, t := range texts {
			for _, m := range exprConst.FindAllStringSubmatch(blankQuoted(t, "\"'`"), -1) {
				if m[1] == "" {
					out = append(out, m[2])
				}
			}
		}
	}
	return out
}

func isCall(op string) bool {
	_, ok := spec.CalledDef(op)
	return ok
}

// blankQuoted replaces what is between quotes (any of quotes) with blanks,
// so that text in string literals is not taken for names.
func blankQuoted(text, quotes string) string {
	out := []rune(text)
	var quote rune
	escaped := false
	for i, r := range out {
		switch {
		case quote == 0:
			if strings.ContainsRune(quotes, r) {
				quote = r
			}
			continue
		case escaped:
			escaped = false
		case r == '\\' && quote != '\'':
			escaped = true
		case r == quote:
			quote = 0
			continue
		}
		out[i] = ' '
	}
	return string(out)
}
