// Package stream is the dependency-free core: items, streams and the generic
// operations that compose them. It knows nothing about the document syntax,
// expressions or shell commands; everything else is built on top of it.
package stream

import "context"

// Item is the unit of data flowing through a stream: an event. Value is
// what flows (in expressions, it); Names are the values bound to it on its
// way, such as a sidechain's output.
type Item struct {
	Value any
	Names *Names
}

// Of creates an item without names.
func Of(value any) Item { return Item{Value: value} }

// With returns an item with value v that keeps its names: for what an
// operation makes of one item it receives.
func (it Item) With(v any) Item { return Item{Value: v, Names: it.Names} }

// Names are the values bound to an item, newest first. They are never
// changed: binding a name makes new Names that share the older ones, so
// the items one item turns into share what it had.
type Names struct {
	name  string
	value any
	up    *Names
}

// Bind returns n with name bound to v.
func (n *Names) Bind(name string, v any) *Names { return &Names{name: name, value: v, up: n} }

// Get returns the value bound to name, the newest binding if there are
// several.
func (n *Names) Get(name string) (any, bool) {
	for ; n != nil; n = n.up {
		if n.name == name {
			return n.value, true
		}
	}
	return nil, false
}

// Map returns the names and their values; a newer binding hides an older
// one of the same name.
func (n *Names) Map() map[string]any {
	m := map[string]any{}
	for ; n != nil; n = n.up {
		if _, newer := m[n.name]; !newer {
			m[n.name] = n.value
		}
	}
	return m
}

type frameKey struct{}

// WithFrame records the names of the item a chain level runs for: those
// every item of the level shares. What an aggregation emits has them, and
// only them: the names bound on the level itself belong to single items.
func WithFrame(ctx context.Context, names *Names) context.Context {
	return context.WithValue(ctx, frameKey{}, names)
}

// FrameOf returns the names WithFrame recorded, or nil.
func FrameOf(ctx context.Context) *Names {
	n, _ := ctx.Value(frameKey{}).(*Names)
	return n
}
