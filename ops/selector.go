package ops

import (
	"context"
	"fmt"
	"reflect"
	"sort"
	"strconv"
	"strings"

	"github.com/mrechtien/go-definition-operation-stream/eval"
	"github.com/mrechtien/go-definition-operation-stream/op"
	"github.com/mrechtien/go-definition-operation-stream/stream"
)

// A selector picks parts of a structured value, each part one item:
//
//	.               the value itself
//	.a.b            a path of map keys
//	.(a|b)          several keys, one item each
//	.*              every child: each value of a map (by key), each
//	                element of a list
//	.l[]            all elements of a list
//	.l[i]           one element; a negative i counts from the end
//	.l[i:j]         elements i (inclusive) to j (exclusive); i and j are
//	                optional, as 0 and the end, and may be negative
//	.m{}            all entries of a map, as {key, value}, sorted by key
//	.m{k} .m{(k|j)} the entries of some keys, in the order given
//
// A name with a blank, a " or one of . * [ ] { } ( ) | in it is written in
// double quotes, with Go escapes: ."a b", {("x.y"|z)}. A key or element
// that is not there selects nothing; selecting from a value of another
// kind (a key of a list) is an error, except below a *.
type selector struct {
	text  string
	steps []selStep
}

type selStep struct {
	kind  selKind
	names []string // keys, entries: the names; entries: none means all
	// elems: all, one index, or a range
	all       bool
	index     int
	from, to  *int
	isRange   bool
	pathSoFar string
}

type selKind int

const (
	selKeys selKind = iota
	selElems
	selEntries
	selChildren
)

func buildSelect(arg op.Arg, _ op.Env) (stream.Stage, error) {
	el, err := args(arg, 1, -1)
	if err != nil {
		return nil, err
	}
	var sels []selector
	for _, text := range el {
		s, err := parseSelector(text)
		if err != nil {
			return nil, err
		}
		sels = append(sels, s)
	}
	return stream.FlatMap(func(_ context.Context, it stream.Item) stream.Stream {
		return func(ctx context.Context, yield func(stream.Item) bool) error {
			for _, s := range sels {
				more, err := s.each(it.Value, 0, false, func(v any) bool {
					return ctx.Err() == nil && yield(it.With(v))
				})
				if err != nil {
					return err
				}
				if !more {
					return ctx.Err()
				}
			}
			return nil
		}
	}), nil
}

// each passes what steps i and on select from v to yield; it returns false
// once yield does. Below a *, which takes whatever is there, a value of
// another kind than a step expects selects nothing (loose); elsewhere it is
// an error.
func (s selector) each(v any, i int, loose bool, yield func(any) bool) (bool, error) {
	if i == len(s.steps) {
		return yield(v), nil
	}
	if v == nil {
		return true, nil // nothing there to select from
	}
	st := s.steps[i]
	rv := reflect.ValueOf(v)
	switch st.kind {
	case selChildren:
		var children []any
		switch rv.Kind() {
		case reflect.Map:
			keys := rv.MapKeys()
			sort.Slice(keys, func(a, b int) bool { return eval.Text(keys[a].Interface()) < eval.Text(keys[b].Interface()) })
			for _, k := range keys {
				children = append(children, rv.MapIndex(k).Interface())
			}
		case reflect.Slice, reflect.Array:
			for k := 0; k < rv.Len(); k++ {
				children = append(children, rv.Index(k).Interface())
			}
		default:
			return s.mismatch(loose, s.wrongKind(st, v, "a map or a list"))
		}
		for _, c := range children {
			more, err := s.each(c, i+1, true, yield)
			if !more || err != nil {
				return more, err
			}
		}
		return true, nil
	case selKeys, selEntries:
		if rv.Kind() != reflect.Map {
			return s.mismatch(loose, s.wrongKind(st, v, "a map"))
		}
		if st.kind == selEntries && len(st.names) == 0 {
			keys := rv.MapKeys()
			sort.Slice(keys, func(a, b int) bool { return eval.Text(keys[a].Interface()) < eval.Text(keys[b].Interface()) })
			for _, k := range keys {
				more, err := s.each(map[string]any{"key": k.Interface(), "value": rv.MapIndex(k).Interface()}, i+1, loose, yield)
				if !more || err != nil {
					return more, err
				}
			}
			return true, nil
		}
		for _, name := range st.names {
			e, ok := mapGet(rv, name)
			if !ok {
				continue
			}
			if st.kind == selEntries {
				e = map[string]any{"key": name, "value": e}
			}
			more, err := s.each(e, i+1, loose, yield)
			if !more || err != nil {
				return more, err
			}
		}
		return true, nil
	default: // selElems
		if rv.Kind() != reflect.Slice && rv.Kind() != reflect.Array {
			return s.mismatch(loose, s.wrongKind(st, v, "a list"))
		}
		n := rv.Len()
		from, to := 0, n
		switch {
		case st.isRange:
			if st.from != nil {
				from = bound(*st.from, n)
			}
			if st.to != nil {
				to = bound(*st.to, n)
			}
		case !st.all:
			k := st.index
			if k < 0 {
				k += n
			}
			if k < 0 || k >= n {
				return true, nil
			}
			from, to = k, k+1
		}
		for k := from; k < to; k++ {
			more, err := s.each(rv.Index(k).Interface(), i+1, loose, yield)
			if !more || err != nil {
				return more, err
			}
		}
		return true, nil
	}
}

// bound places a range bound in a list of n elements, as Python does.
func bound(b, n int) int {
	if b < 0 {
		b += n
	}
	return max(0, min(b, n))
}

func mapGet(m reflect.Value, name string) (any, bool) {
	if m.Type().Key().Kind() == reflect.String {
		e := m.MapIndex(reflect.ValueOf(name).Convert(m.Type().Key()))
		if !e.IsValid() {
			return nil, false
		}
		return e.Interface(), true
	}
	for _, k := range m.MapKeys() {
		if eval.Text(k.Interface()) == name {
			return m.MapIndex(k).Interface(), true
		}
	}
	return nil, false
}

// mismatch reports a value of another kind than a step expects: an error,
// or below a *, nothing selected.
func (s selector) mismatch(loose bool, err error) (bool, error) {
	if loose {
		return true, nil
	}
	return false, err
}

func (s selector) wrongKind(st selStep, v any, want string) error {
	at := st.pathSoFar
	if at == "" || at == "." {
		at = "the item"
	}
	hint := ""
	switch reflect.ValueOf(v).Kind() {
	case reflect.Slice, reflect.Array:
		hint = " (its elements: [])"
	case reflect.Map:
		hint = " (its keys: .name, its entries: {})"
	}
	return fmt.Errorf("%s: %s is %s, not %s%s", s.text, at, kindName(v), want, hint)
}

func kindName(v any) string {
	switch reflect.ValueOf(v).Kind() {
	case reflect.Slice, reflect.Array:
		return "a list"
	case reflect.Map:
		return "a map"
	case reflect.String:
		return "text"
	case reflect.Bool:
		return "a boolean"
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Float32, reflect.Float64:
		return "a number"
	}
	return fmt.Sprintf("%T", v)
}

// parseSelector reads a selector, see selector.
func parseSelector(text string) (selector, error) {
	s := selector{text: strings.TrimSpace(text)}
	p := &selParser{in: s.text}
	if p.in == "" {
		return s, fmt.Errorf("expected a selector such as . or .a.b")
	}
	p.eat('.') // the leading . is optional before a name: a.b is .a.b
	for first := true; !p.done(); first = false {
		start := p.pos
		var st selStep
		var err error
		switch c := p.peek(); {
		case c == '[':
			st, err = p.elems()
		case c == '{':
			st, err = p.entries()
		case c == '.':
			p.pos++
			if p.done() {
				return s, p.fail("a name after .")
			}
			if c := p.peek(); c == '[' || c == '{' {
				continue // .a.[] is .a[]
			}
			st, err = p.keys()
		case first:
			st, err = p.keys() // the first name, right after the leading .
		default:
			return s, p.fail(". [ or {")
		}
		if err != nil {
			return s, err
		}
		st.pathSoFar = p.in[:start]
		s.steps = append(s.steps, st)
	}
	return s, nil
}

type selParser struct {
	in  string
	pos int
}

func (p *selParser) done() bool { return p.pos >= len(p.in) }
func (p *selParser) peek() byte { return p.in[p.pos] }

func (p *selParser) eat(c byte) bool {
	if !p.done() && p.peek() == c {
		p.pos++
		return true
	}
	return false
}

func (p *selParser) space() {
	for !p.done() && (p.peek() == ' ' || p.peek() == '\t') {
		p.pos++
	}
}

func (p *selParser) fail(want string) error {
	got := "the end"
	if !p.done() {
		got = strconv.Quote(p.in[p.pos:])
	}
	return fmt.Errorf("%s: expected %s at %s", p.in, want, got)
}

// keys reads a name, a "quoted name", (name|name|...) or *.
func (p *selParser) keys() (selStep, error) {
	if p.eat('*') {
		return selStep{kind: selChildren}, nil
	}
	names, err := p.names()
	return selStep{kind: selKeys, names: names}, err
}

func (p *selParser) names() ([]string, error) {
	if !p.eat('(') {
		n, err := p.name()
		return []string{n}, err
	}
	var names []string
	for {
		p.space()
		n, err := p.name()
		if err != nil {
			return nil, err
		}
		names = append(names, n)
		p.space()
		if p.eat(')') {
			return names, nil
		}
		if !p.eat('|') {
			return nil, p.fail("| or )")
		}
	}
}

// name reads a plain or a "quoted" name.
func (p *selParser) name() (string, error) {
	if !p.done() && p.peek() == '"' {
		for end := p.pos + 1; end < len(p.in); end++ {
			switch p.in[end] {
			case '\\':
				end++
			case '"':
				n, err := strconv.Unquote(p.in[p.pos : end+1])
				if err != nil {
					return "", fmt.Errorf("%s: %s: %w", p.in, p.in[p.pos:end+1], err)
				}
				p.pos = end + 1
				return n, nil
			}
		}
		return "", fmt.Errorf("%s: a quoted name is not closed", p.in)
	}
	start := p.pos
	for !p.done() && !strings.ContainsRune(`.*[]{}()|" `+"\t", rune(p.peek())) {
		p.pos++
	}
	if p.pos == start {
		return "", p.fail(`a name (in "double quotes" if it has other characters)`)
	}
	return p.in[start:p.pos], nil
}

// elems reads [], [i] or [i:j].
func (p *selParser) elems() (selStep, error) {
	p.pos++ // [
	st := selStep{kind: selElems}
	p.space()
	if p.eat(']') {
		st.all = true
		return st, nil
	}
	from, ok, err := p.int()
	if err != nil {
		return st, err
	}
	p.space()
	if p.eat(':') {
		st.isRange = true
		if ok {
			st.from = &from
		}
		p.space()
		if to, ok, err := p.int(); err != nil {
			return st, err
		} else if ok {
			st.to = &to
		}
		p.space()
	} else if ok {
		st.index = from
	} else {
		return st, p.fail("an index, a range i:j or ]")
	}
	if !p.eat(']') {
		return st, p.fail("]")
	}
	return st, nil
}

func (p *selParser) int() (int, bool, error) {
	start := p.pos
	p.eat('-')
	for !p.done() && p.peek() >= '0' && p.peek() <= '9' {
		p.pos++
	}
	if p.pos == start {
		return 0, false, nil
	}
	n, err := strconv.Atoi(p.in[start:p.pos])
	if err != nil {
		p.pos = start
		return 0, false, p.fail("an index")
	}
	return n, true, nil
}

// entries reads {}, {name} or {(name|name|...)}.
func (p *selParser) entries() (selStep, error) {
	p.pos++ // {
	st := selStep{kind: selEntries}
	p.space()
	if p.eat('}') {
		return st, nil
	}
	names, err := p.names()
	if err != nil {
		return st, err
	}
	p.space()
	if !p.eat('}') {
		return st, p.fail("}")
	}
	st.names = names
	return st, nil
}
