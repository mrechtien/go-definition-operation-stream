// Package eval evaluates expressions against a stream item and reads
// plain-text values.
//
// An expression sees exactly two names:
//
//   - it:  the value of the current item, read-only
//   - ctx: the context of the chain being run, see Ctx
//
// Reading ctx.name when name is not in ctx is an error rather than a silent
// nil, so data from an outer chain cannot be used by accident. ctx?.name
// reads an optional value and yields nil when it is missing.
package eval

import (
	"fmt"
	"regexp"
)

const (
	// It is the name of the current item's value.
	It = "it"
	// Ctx is the name of the context.
	Ctx = "ctx"
)

var identifier = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// CheckName reports why name cannot be bound in ctx, if it cannot. it and
// ctx are reserved: it always means the item, ctx the context.
func CheckName(name string) error {
	if !identifier.MatchString(name) {
		return fmt.Errorf("invalid name %q: use letters, digits and _", name)
	}
	if name == It || name == Ctx {
		return fmt.Errorf("%q is reserved: it is the item, ctx the context", name)
	}
	return nil
}

// ValidName reports whether name can be bound in ctx.
func ValidName(name string) bool { return CheckName(name) == nil }
