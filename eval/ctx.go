package eval

import (
	"context"
	"maps"
	"slices"

	"github.com/mrechtien/go-definition-operation-stream/stream"
)

// Context holds the named values of one chain level. Every step of a chain
// shares its level's Context, so what one item's `set` puts there, later items
// see. A chain indented below a step runs with a Copy per item, and a def
// call with a Context of its params only: neither can change the caller's.
//
// Values are never changed in place: Set replaces a name's value, and a
// change deep inside a list or map (see Assignment) copies the containers
// along its path. A value read from a Context, or the item a value came from,
// therefore never changes under the reader.
type Context struct {
	m map[string]any
	// shared is set once m is seen by a view or a copy: the next Set
	// copies it first.
	shared bool
}

// NewContext returns a Context holding a copy of m.
func NewContext(m map[string]any) *Context {
	c := make(map[string]any, len(m))
	maps.Copy(c, m)
	return &Context{m: c}
}

// Get returns the value of name.
func (c *Context) Get(name string) (any, bool) {
	v, ok := c.m[name]
	return v, ok
}

// Set binds name to v.
func (c *Context) Set(name string, v any) {
	if c.shared || c.m == nil {
		c.m, c.shared = maps.Clone(c.m), false
		if c.m == nil {
			c.m = map[string]any{}
		}
	}
	c.m[name] = v
}

// Len returns the number of names.
func (c *Context) Len() int { return len(c.m) }

// Names returns the names in sorted order.
func (c *Context) Names() []string { return slices.Sorted(maps.Keys(c.m)) }

// Map returns the values as they are now. The map must not be changed;
// later Sets do not show in it.
func (c *Context) Map() map[string]any {
	if c.m == nil {
		return map[string]any{}
	}
	c.shared = true
	return c.m
}

// Copy returns a Context with the same values, independent of c from now on.
func (c *Context) Copy() *Context {
	c.shared = true
	return &Context{m: c.m, shared: true}
}

// Reset makes c hold what from holds, sharing it until c changes. from
// must be a Copy that nothing changes, as it is read only.
func (c *Context) Reset(from *Context) {
	c.m, c.shared = from.m, true
}

type ctxKey struct{}

type defsKey struct{}

// WithDefs returns a context whose run reads the constants def. They are
// read only: nothing may change the map.
func WithDefs(ctx context.Context, defs map[string]any) context.Context {
	return context.WithValue(ctx, defsKey{}, defs)
}

// DefsOf returns the constants of the run in ctx; none if there are none.
func DefsOf(ctx context.Context) map[string]any {
	if d, ok := ctx.Value(defsKey{}).(map[string]any); ok {
		return d
	}
	return map[string]any{}
}

type paramsKey struct{}

// WithParams returns a context in which the body of a declared operation
// reads params, its params by name. They replace those of an outer call.
func WithParams(ctx context.Context, params map[string]any) context.Context {
	return context.WithValue(ctx, paramsKey{}, params)
}

// ParamsOf returns the params of the declared operation running in ctx;
// none outside of one.
func ParamsOf(ctx context.Context) map[string]any {
	if p, ok := ctx.Value(paramsKey{}).(map[string]any); ok {
		return p
	}
	return map[string]any{}
}

// WithCtx returns a context whose chain level uses c.
func WithCtx(ctx context.Context, c *Context) context.Context {
	return context.WithValue(ctx, ctxKey{}, c)
}

// CtxOf returns the Context of the chain level running in ctx; an empty one if
// there is none.
func CtxOf(ctx context.Context) *Context {
	if c, ok := ctx.Value(ctxKey{}).(*Context); ok {
		return c
	}
	return &Context{}
}

type sideKey struct{}

// Side describes the sidechain a chain level runs in: what flows there is
// read as Name, and it stays It, the item the sidechain runs for.
type Side struct {
	Name string
	It   any
}

// WithSide returns a context for the body of a sidechain. A zero Side
// leaves the sidechains outside, as the body of a declared operation does.
func WithSide(ctx context.Context, s Side) context.Context {
	return context.WithValue(ctx, sideKey{}, s)
}

// SideOf returns the sidechain running in ctx; a zero Side outside of one.
func SideOf(ctx context.Context) Side {
	s, _ := ctx.Value(sideKey{}).(Side)
	return s
}

// ItOf returns what it is for item in ctx: the item's value, or in a
// sidechain the item it runs for.
func ItOf(ctx context.Context, item stream.Item) any {
	if s := SideOf(ctx); s.Name != "" {
		return s.It
	}
	return item.Value
}

// NamesOf returns the names an item is read with besides it, by name: its
// own names, the value flowing in a sidechain, and the params of a
// declared operation.
func NamesOf(ctx context.Context, item stream.Item) map[string]any {
	m := item.Names.Map()
	if s := SideOf(ctx); s.Name != "" {
		m[s.Name] = item.Value
	}
	for k, v := range ParamsOf(ctx) {
		m[k] = v
	}
	return m
}
