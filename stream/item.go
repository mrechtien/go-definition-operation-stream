// Package stream is the dependency-free core: items, streams and the generic
// operations that compose them. It knows nothing about the document syntax,
// expressions or shell commands; everything else is built on top of it.
package stream

// Item is the unit of data flowing through a stream.
type Item struct {
	Value any
}

// Of creates an item.
func Of(value any) Item { return Item{Value: value} }
