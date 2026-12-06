// Package eval evaluates expressions against a stream item and reads
// plain-text values.
//
// An expression sees exactly two names:
//
//   - it:  the value of the current item
//   - ctx: the context, a read-only map of named values
//
// ctx is built from two layers: the scope of the chain being run (document
// vars, or the params of a def) and the values bound to the item along the
// way with `set`. Item values shadow scope values of the same name.
//
// Reading ctx.name when name is not in ctx is an error rather than a silent
// nil, so data from an outer chain cannot be used by accident. ctx?.name
// reads an optional value and yields nil when it is missing.
package eval

import (
	"context"
	"fmt"
	"regexp"

	"github.com/mrechtien/fluent-shell-commands/stream"
)

const (
	// It is the name of the current item's value.
	It = "it"
	// Ctx is the name of the context.
	Ctx = "ctx"
)

var identifier = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// CheckName reports why name cannot be bound in ctx, if it cannot.
func CheckName(name string) error {
	if !identifier.MatchString(name) {
		return fmt.Errorf("invalid name %q: use letters, digits and _", name)
	}
	return nil
}

// ValidName reports whether name can be bound in ctx.
func ValidName(name string) bool { return CheckName(name) == nil }

type scopeKey struct{}

// WithScope returns a context whose scope is exactly vars. It replaces, never
// extends, the scope of ctx: entering a def starts from a clean slate.
func WithScope(ctx context.Context, vars stream.Vars) context.Context {
	return context.WithValue(ctx, scopeKey{}, vars)
}

// Scope returns the scope carried by ctx.
func Scope(ctx context.Context) stream.Vars {
	vars, _ := ctx.Value(scopeKey{}).(stream.Vars)
	return vars
}

// Context returns what `ctx` holds for it: the scope, overlaid with the
// item's own values.
func Context(ctx context.Context, it stream.Item) map[string]any {
	scope := Scope(ctx)
	m := make(map[string]any, scope.Len()+it.Vars.Len())
	for _, name := range scope.Names() {
		m[name], _ = scope.Get(name)
	}
	for _, name := range it.Vars.Names() {
		m[name], _ = it.Vars.Get(name)
	}
	return m
}

// Env returns every name visible to an expression evaluated for it.
func Env(ctx context.Context, it stream.Item) map[string]any {
	return map[string]any{It: it.Value, Ctx: Context(ctx, it)}
}
