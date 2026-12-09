// Package spec reads the .sot document format into plain data. It checks
// structure only; what a step means is decided by the engine and the
// operators.
//
// The format is line based. Every line that is not empty and not a comment
// is an operator, optionally followed by values:
//
//	# a comment, at any indentation
//	operator: text                 the text after the colon; whether it is
//	                               split at ; is up to the operator
//	    - value                    one more value for the operator above
//	                               (never split)
//	    - '''                      a value spanning several lines
//	      line 1
//	      line 2
//	      '''
//	operator: '''                  the same, as the operator's only value
//	    ...
//	    '''
//	operator                       an operator without values
//	    operator: ...              an indented operator starts a sub-chain
//
// The operators at the top level form the document's chain. Two words are
// declarations rather than operators:
//
//	defs:                    constants, one `name=value` per indented line
//	    name="value"
//	ops: name; param; ...    a reusable operator, its body indented below
//
// Text and values are kept as written (quotes included); the operators decide
// how to read them. SplitValues splits the text of value lists.
package spec

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/mrechtien/fluent-shell-commands/eval"
)

// Keywords that declare instead of adding an operator to the chain.
const (
	KeywordConsts   = "defs"
	KeywordOperator = "ops"
)

// DefCall prefixes the name of an operator declared with ops: where a chain
// uses it: ops.<name>.
const DefCall = KeywordOperator + "."

// CalledDef returns the name of the def that the operator name op calls,
// if it calls one: ops.<name>.
func CalledDef(op string) (string, bool) {
	name, ok := strings.CutPrefix(op, DefCall)
	return name, ok && ValidWord(name)
}

// oldKeywordOperator is how ops: was written before; it is refused with a
// hint.
const oldKeywordOperator = "def"

func oldOperatorKeyword(name string, num int) error {
	if name == oldKeywordOperator {
		return fmt.Errorf("line %d: def: is written ops: now (and a call, def.<name>, ops.<name>)", num)
	}
	if called, ok := strings.CutPrefix(name, oldKeywordOperator+"."); ok && ValidWord(called) {
		return fmt.Errorf("line %d: def.%s is written %s%s now", num, called, DefCall, called)
	}
	return nil
}

// ValidOperator reports whether s can be written as an operator: a word,
// or ops.<name>.
func ValidOperator(s string) bool {
	if _, ok := CalledDef(s); ok {
		return true
	}
	return ValidWord(s)
}

const blockQuote = `'''`

// oldBlockQuote is how blocks were written before; it is refused with a
// hint, so it is not taken as a value.
const oldBlockQuote = `"""`

func oldBlock(num int) error {
	return fmt.Errorf(`line %d: a block is written between %s lines (%s is no longer used)`, num, blockQuote, oldBlockQuote)
}

// Document is a parsed file.
type Document struct {
	Consts    []Const
	Operators []Operator
	Steps     []Step
	// EndsInDef names the operator declared by the last top-level line
	// group, if it is a def; a line indented below the document's end goes
	// into that def's body.
	EndsInDef string
	// Blocks are the lines of each block value, from the line that opens it
	// to the one that closes it (or the last line, while it is open).
	Blocks []Span
}

// Span is a range of lines, both inclusive, counted from 1.
type Span struct{ From, To int }

// Pending describes what a draft still lacks to be a complete document.
type Pending struct {
	// Block is the line where a block value starts that is not closed yet,
	// or 0.
	Block int
	// Defs are operator declarations without a body yet. They are left out
	// of the document's Operators.
	Defs []Operator
}

// Any reports whether something is pending.
func (p Pending) Any() bool { return p.Block > 0 || len(p.Defs) > 0 }

// Const is a constant declaration; Value is its raw text.
type Const struct {
	Name  string
	Value string
	Line  int
}

// Operator is a reusable operator. Inside it, ctx holds only its Params.
type Operator struct {
	Name   string
	Params []string
	Steps  []Step
	Line   int
}

// Step is one operator in a chain.
type Step struct {
	Op string
	// Inline is the text after the colon, trimmed and not split.
	Inline string
	// Values are the `- ` lines and blocks, in order; a block that
	// follows the colon comes first.
	Values []string
	// Block is set when the operator's line opens a block value: the first
	// of Values. The others are written on `- ` lines.
	Block bool
	// Children are the steps indented below this one.
	Children []Step
	Line     int
	// Indent is the width of the step's indentation (a tab counts as 4).
	Indent int
}

var word = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]*$`)

// ValidWord reports whether s can name an operator.
func ValidWord(s string) bool { return word.MatchString(s) }

// ValueLines is how many values are written on `- ` lines.
func (s Step) ValueLines() int {
	if s.Block {
		return len(s.Values) - 1
	}
	return len(s.Values)
}

// node is a step while the tree is being built.
type node struct {
	step     Step
	indent   int
	children []*node
}

// block is a block value being read.
type block struct {
	owner *node
	start int
	lines []string
}

// Parse reads a complete document.
func Parse(src string) (*Document, error) {
	doc, pending, err := ParseDraft(src)
	switch {
	case err != nil:
		return nil, err
	case pending.Block > 0:
		return nil, fmt.Errorf(`line %d: ''' is not closed`, pending.Block)
	case len(pending.Defs) > 0:
		d := pending.Defs[0]
		return nil, fmt.Errorf("line %d: ops: %s has no operators indented below it", d.Line, d.Name)
	case len(doc.Steps) == 0:
		return nil, fmt.Errorf("the document has no operators to run")
	}
	return doc, nil
}

// ParseDraft reads a document that may still be being written: an open block
// value or a def without body is reported as pending instead of failing,
// and a document without steps is accepted. Anything else that is wrong is
// an error, as with Parse.
func ParseDraft(src string) (*Document, Pending, error) {
	root := &node{indent: -1}
	stack := []*node{root}
	var last *node   // the step the next `- ` line belongs to
	var consts *node // the open `defs:` block, if any
	var open *block  // the open ''' value, if any
	var blocks []Span
	lastLine := 0

	for i, raw := range strings.Split(src, "\n") {
		num := i + 1
		if raw != "" {
			lastLine = num
		}
		line := strings.TrimRight(raw, " \t\r")
		text := strings.TrimLeft(line, " \t")

		if open != nil {
			if text == blockQuote {
				open.owner.step.Values = append(open.owner.step.Values, dedent(open.lines))
				blocks = append(blocks, Span{open.start, num})
				open = nil
			} else {
				open.lines = append(open.lines, line)
			}
			continue
		}
		if text == "" || strings.HasPrefix(text, "#") {
			continue
		}
		indent := indentation(line[:len(line)-len(text)])

		// Lines indented below `defs:` are values, with or without `- `.
		if consts != nil && indent > consts.indent {
			consts.step.Values = append(consts.step.Values, strings.TrimSpace(strings.TrimPrefix(text, "-")))
			continue
		}
		consts = nil

		if strings.HasPrefix(text, "-") {
			if last == nil {
				return nil, Pending{}, fmt.Errorf("line %d: a value line needs an operator above it", num)
			}
			value := strings.TrimSpace(text[1:])
			if value == oldBlockQuote {
				return nil, Pending{}, oldBlock(num)
			}
			if value == blockQuote {
				open = &block{owner: last, start: num}
			} else if value != "" {
				last.step.Values = append(last.step.Values, value)
			}
			continue
		}

		step, opensBlock, err := parseOperator(text, num)
		if err != nil {
			return nil, Pending{}, err
		}
		for stack[len(stack)-1].indent >= indent {
			stack = stack[:len(stack)-1]
		}
		parent := stack[len(stack)-1]
		if len(parent.children) > 0 && parent.children[0].indent != indent {
			return nil, Pending{}, fmt.Errorf("line %d: indentation does not match the lines above", num)
		}
		n := &node{step: step, indent: indent}
		parent.children = append(parent.children, n)
		stack = append(stack, n)
		last = n
		if opensBlock {
			open = &block{owner: n, start: num}
		}
		if step.Op == KeywordConsts && parent == root {
			consts = n
		}
	}
	var pending Pending
	if open != nil {
		pending.Block = open.start
		blocks = append(blocks, Span{open.start, max(lastLine, open.start)})
	}
	doc, defs, err := document(root.children)
	if doc != nil {
		doc.Blocks = blocks
	}
	pending.Defs = defs
	return doc, pending, err
}

// indentation measures leading whitespace; a tab counts as four spaces.
func indentation(ws string) int {
	n := 0
	for _, r := range ws {
		if r == '\t' {
			n += 4
		} else {
			n++
		}
	}
	return n
}

// dedent removes the indentation all non-blank lines share.
func dedent(lines []string) string {
	common := -1
	for _, l := range lines {
		if strings.TrimSpace(l) == "" {
			continue
		}
		n := len(l) - len(strings.TrimLeft(l, " \t"))
		if common < 0 || n < common {
			common = n
		}
	}
	out := make([]string, len(lines))
	for i, l := range lines {
		if len(l) >= common && common > 0 {
			l = l[common:]
		}
		if strings.TrimSpace(l) == "" {
			l = ""
		}
		out[i] = l
	}
	return strings.Join(out, "\n")
}

// parseOperator reads `word`, `word:`, `word: text`, or a word whose line opens a block.
func parseOperator(text string, num int) (s Step, opensBlock bool, err error) {
	name, rest, hasValues := strings.Cut(text, ":")
	name = strings.TrimSpace(name)
	if err := oldOperatorKeyword(name, num); err != nil {
		return Step{}, false, err
	}
	if !ValidOperator(name) {
		if !hasValues {
			return Step{}, false, fmt.Errorf("line %d: expected `operator: values`, got %q", num, text)
		}
		return Step{}, false, fmt.Errorf("line %d: invalid operator name %q", num, name)
	}
	s = Step{Op: name, Line: num}
	if strings.TrimSpace(rest) == oldBlockQuote {
		return Step{}, false, oldBlock(num)
	}
	if strings.TrimSpace(rest) == blockQuote {
		s.Block = true
		return s, true, nil
	}
	s.Inline = strings.TrimSpace(rest)
	return s, false, nil
}

// SplitValues splits a list of values at semicolons outside of double
// quotes. Quotes and escapes are kept; empty values are dropped.
func SplitValues(s string) ([]string, error) {
	var out []string
	var cur strings.Builder
	push := func() {
		if v := strings.TrimSpace(cur.String()); v != "" {
			out = append(out, v)
		}
		cur.Reset()
	}
	quoted, escaped := false, false
	for _, r := range s {
		switch {
		case escaped:
			escaped = false
		case quoted && r == '\\':
			escaped = true
		case r == '"':
			quoted = !quoted
		case r == ';' && !quoted:
			push()
			continue
		}
		cur.WriteRune(r)
	}
	if quoted {
		return nil, fmt.Errorf("unclosed double quote in %q", strings.TrimSpace(s))
	}
	push()
	return out, nil
}

func steps(nodes []*node) []Step {
	out := make([]Step, len(nodes))
	for i, n := range nodes {
		out[i] = n.step
		out[i].Indent = n.indent
		out[i].Children = steps(n.children)
	}
	return out
}

// values returns all values of a declaration: its text split as a list,
// then its value lines.
func values(s Step) ([]string, error) {
	inline, err := SplitValues(s.Inline)
	if err != nil {
		return nil, fmt.Errorf("line %d: %w", s.Line, err)
	}
	return append(inline, s.Values...), nil
}

func document(top []*node) (*Document, []Operator, error) {
	doc := &Document{}
	var pending []Operator
	seen := map[string]bool{}
	for _, n := range top {
		s := n.step
		doc.EndsInDef = ""
		switch s.Op {
		case KeywordConsts:
			all, err := values(s)
			if err != nil {
				return nil, nil, err
			}
			for _, a := range all {
				name, value, ok := strings.Cut(a, "=")
				name = strings.TrimSpace(name)
				if !ok {
					return nil, nil, fmt.Errorf("line %d: defs: expected name=value, got %q", s.Line, a)
				}
				if err := eval.CheckName(name); err != nil {
					return nil, nil, fmt.Errorf("line %d: defs: %w", s.Line, err)
				}
				if seen[name] {
					return nil, nil, fmt.Errorf("line %d: defs: %q is declared twice", s.Line, name)
				}
				seen[name] = true
				doc.Consts = append(doc.Consts, Const{Name: name, Value: strings.TrimSpace(value), Line: s.Line})
			}
		case KeywordOperator:
			o, err := parseOperatorDecl(n)
			if err != nil {
				return nil, nil, err
			}
			doc.EndsInDef = o.Name
			if len(o.Steps) == 0 {
				pending = append(pending, o)
			} else {
				doc.Operators = append(doc.Operators, o)
			}
		default:
			doc.Steps = append(doc.Steps, steps([]*node{n})...)
		}
	}
	return doc, pending, nil
}

func parseOperatorDecl(n *node) (Operator, error) {
	s := n.step
	args, err := values(s)
	if err != nil {
		return Operator{}, err
	}
	if len(args) == 0 || !ValidWord(args[0]) {
		return Operator{}, fmt.Errorf("line %d: expected ops: name; param; ...", s.Line)
	}
	o := Operator{Name: args[0], Line: s.Line, Steps: steps(n.children)}
	if o.Name == KeywordConsts || o.Name == KeywordOperator {
		return Operator{}, fmt.Errorf("line %d: %q is a keyword", s.Line, o.Name)
	}
	seen := map[string]bool{}
	for _, p := range args[1:] {
		if err := eval.CheckName(p); err != nil {
			return Operator{}, fmt.Errorf("line %d: ops: %s: %w", s.Line, o.Name, err)
		}
		if seen[p] {
			return Operator{}, fmt.Errorf("line %d: ops: %s: param %q is listed twice", s.Line, o.Name, p)
		}
		seen[p] = true
		o.Params = append(o.Params, p)
	}
	return o, nil
}
