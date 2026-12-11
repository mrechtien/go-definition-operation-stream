// Package eval evaluates expressions against a stream item and reads
// plain-text values.
//
// An expression sees these names:
//
//   - it:   the value of the current item, read-only
//   - ctx:  the context of the chain being run, see Context
//   - def:  the constants declared under def:, read-only, the same
//     everywhere in a run
//   - in the body of a declared operation, its params by name, read-only
//
// Reading ctx.name when name is not in ctx is an error rather than a silent
// nil, so data from an outer chain cannot be used by accident. ctx?.name
// reads an optional value and yields nil when it is missing. The same
// holds for def.name.
package eval

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/expr-lang/expr/builtin"
)

const (
	// It is the name of the current item's value.
	It = "it"
	// Ctx is the name of the context.
	Ctx = "ctx"
	// Defs is the name of the constants.
	Defs = "def"
	// ShellDefs prefixes the name of a constant in a shell line's
	// environment: $def_name.
	ShellDefs = Defs + "_"
	// ShellCtx prefixes the name of a ctx value in a shell line's
	// environment: $ctx_name. A param is $name, the item $it.
	ShellCtx = Ctx + "_"
	// ShellIt prefixes the name of a field of a map item in a shell line's
	// environment: $it_name.
	ShellIt = It + "_"
)

var identifier = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// CheckName reports why name cannot be bound in ctx, if it cannot. it,
// ctx and defs are reserved: it always means the item, ctx the context,
// defs the constants.
func CheckName(name string) error {
	if !identifier.MatchString(name) {
		return fmt.Errorf("invalid name %q: use letters, digits and _", name)
	}
	if name == It || name == Ctx || name == Defs {
		return fmt.Errorf("%q is reserved: it is the item, ctx the context, defs the constants", name)
	}
	return nil
}

// CheckParam reports why name cannot be the param of a declared
// operation, if it cannot: besides what CheckName rejects, a param is read
// by its bare name, so it cannot be a function or a word of expressions
// (len, map, in, not, ...), nor start with it_, ctx_ or def_, which a shell
// line reads as fields of the item, ctx values and constants.
func CheckParam(name string) error {
	if err := CheckName(name); err != nil {
		return err
	}
	if reservedWords[name] {
		return fmt.Errorf("%q is reserved: expressions use it as a function or operator; choose another name", name)
	}
	for prefix, what := range map[string]string{ShellIt: "a field of the item", ShellCtx: "a ctx value", ShellDefs: "a constant"} {
		if strings.HasPrefix(name, prefix) {
			return fmt.Errorf("%q starts with %s, which a shell line reads as %s; choose another name", name, prefix, what)
		}
	}
	return nil
}

// reservedWords are the functions and words of expressions.
var reservedWords = func() map[string]bool {
	m := map[string]bool{}
	for _, w := range []string{"in", "and", "or", "not", "matches", "contains", "startsWith", "endsWith", "let", "if", "else", "true", "false", "nil", "str", "sprintf"} {
		m[w] = true
	}
	for _, f := range builtin.Builtins {
		m[f.Name] = true
	}
	for _, f := range append(FileFunctions(), "joinPath", "baseName", "dirName") {
		m[f] = true
	}
	return m
}()

// ValidName reports whether name can be bound in ctx.
func ValidName(name string) bool { return CheckName(name) == nil }
