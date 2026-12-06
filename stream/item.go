// Package stream is the dependency-free core: items, streams and the generic
// operations that compose them. It knows nothing about the document syntax,
// expressions or shell commands; everything else is built on top of it.
package stream

import "sort"

// Item is the unit of data flowing through a stream: a value plus the
// variables bound to it along the way.
type Item struct {
	Value any
	Vars  Vars
}

// Of creates an item without variables.
func Of(value any) Item { return Item{Value: value} }

// WithValue returns a copy of the item carrying a new value but the same vars.
func (it Item) WithValue(value any) Item { return Item{Value: value, Vars: it.Vars} }

// Vars is an immutable set of named values. Every change returns a new Vars,
// so a binding made downstream can never leak back upstream or sideways.
type Vars struct {
	m map[string]any
}

// NewVars copies the given map into a new Vars.
func NewVars(m map[string]any) Vars {
	if len(m) == 0 {
		return Vars{}
	}
	c := make(map[string]any, len(m))
	for k, v := range m {
		c[k] = v
	}
	return Vars{m: c}
}

// Get returns the value bound to name.
func (v Vars) Get(name string) (any, bool) {
	val, ok := v.m[name]
	return val, ok
}

// With returns a copy with name bound to value.
func (v Vars) With(name string, value any) Vars {
	c := make(map[string]any, len(v.m)+1)
	for k, val := range v.m {
		c[k] = val
	}
	c[name] = value
	return Vars{m: c}
}

// Len returns the number of bindings.
func (v Vars) Len() int { return len(v.m) }

// Names returns the bound names in sorted order.
func (v Vars) Names() []string {
	names := make([]string, 0, len(v.m))
	for k := range v.m {
		names = append(names, k)
	}
	sort.Strings(names)
	return names
}

// Map returns a copy of the bindings as a plain map.
func (v Vars) Map() map[string]any {
	c := make(map[string]any, len(v.m))
	for k, val := range v.m {
		c[k] = val
	}
	return c
}
