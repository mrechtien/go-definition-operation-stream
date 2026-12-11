// Package spec reads the .dos document format into plain data. It checks
// structure only; what a step means is decided by the engine and the
// operations.
//
// The format is line based. Every line that is not empty and not a comment
// is an operation, optionally followed by values:
//
//	# a comment, at any indentation
//	operation: text                 the text after the colon; whether it is
//	                               split at ; is up to the operation
//	    - value                    one more value for the operation above
//	                               (never split)
//	    - '''                      a value spanning several lines
//	      line 1
//	      line 2
//	      '''
//	operation: '''                  the same, as the operation's only value
//	    ...
//	    '''
//	peek: exec: '''                 an operation line after the colon opens
//	    ...                         one the same way (only peek takes an
//	    '''                         operation line there)
//	operation                       an operation without values
//	    operation: ...              an indented operation starts a sub-chain
//
// The operations at the top level form the document's chain. Two words are
// declarations rather than operations:
//
//	def:                    constants, once per document: one
//	                        `name=value` per indented line
//	    name="value"
//	inc:                    other files whose def: and ops: to use,
//	    - path              once per document: one - path per line
//	ops:                    reusable operations, once per document:
//	    name: param; ...    each declared on an indented line,
//	        operation        with its body indented below it
//
// Text and values are kept as written (quotes included); the operations decide
// how to read them. SplitValues splits the text of value lists.
package spec

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/mrechtien/go-defops/eval"
)

// Keywords that declare instead of adding an operation to the chain. Each
// stands alone on its line, once per document, with one declaration per
// line indented below it: there are no short forms.
const (
	KeywordConsts    = "def"
	KeywordOperation = "ops"
	KeywordIncludes  = "inc"
)

// DefCall prefixes the name of an operation declared with ops: where a chain
// uses it: ops.<name>.
const DefCall = KeywordOperation + "."

// CalledDef returns the name of the def that the operation name op calls,
// if it calls one: ops.<name>.
func CalledDef(op string) (string, bool) {
	name, ok := strings.CutPrefix(op, DefCall)
	return name, ok && ValidWord(name)
}

// OpensBlock reports whether a constant's value, name=value, is an
// operation line that opens a multi-line value (three single quotes).
func OpensBlock(value string) bool {
	_, v, ok := strings.Cut(value, "=")
	v = strings.TrimSpace(v)
	if !ok || strings.HasPrefix(v, `"`) {
		return false
	}
	_, rest, ok := strings.Cut(v, ":")
	return ok && strings.TrimSpace(rest) == blockQuote
}

// ValidOperation reports whether s can be written as an operation: a word,
// or ops.<name>.
func ValidOperation(s string) bool {
	if _, ok := CalledDef(s); ok {
		return true
	}
	return ValidWord(s)
}

const blockQuote = `'''`

// Document is a parsed file.
type Document struct {
	Consts     []Const
	Operations []Operation
	Steps      []Step
	// Includes are the files inc: names. Resolve brings in their
	// constants and operations, and lists them in Included.
	Includes []Include
	Included []Included
	resolved bool
	// EndsInOps is set when the last top-level line group is ops:; a line
	// indented below it at DefIndent declares an operation. EndsInDef names
	// the last operation it declares, if any; a line indented deeper than
	// DefIndent goes into that operation's body.
	EndsInOps bool
	EndsInDef string
	// DefIndent is the indentation of the declarations under ops:, or -1
	// while there are none.
	DefIndent int
	// Blocks are the lines of each block value, from the line that opens it
	// to the one that closes it (or the last line, while it is open).
	Blocks []Span
}

// Span is a range of lines, both inclusive, counted from 1.
type Span struct{ From, To int }

// Pending describes what a draft still lacks to be a complete document.
type Pending struct {
	// Block is the line where a value starts that is not closed yet, or 0:
	// a ''' block, or a [ or { that goes on over the lines below.
	Block int
	// Open is what Block opens: ''', [ or {.
	Open string
	// Defs are operation declarations without a body yet. They are left out
	// of the document's Operations.
	Defs []Operation
	// EmptyDef, EmptyOps and EmptyInc are the line of a def:, ops: or
	// inc: that declares nothing yet, or 0.
	EmptyDef, EmptyOps, EmptyInc int
}

// BlockErr says which value is not closed.
func (p Pending) BlockErr() error {
	if p.Open == blockQuote || p.Open == "" {
		return fmt.Errorf(`line %d: ''' is not closed`, p.Block)
	}
	return fmt.Errorf("line %d: the %s is not closed: close it with %s on a line below", p.Block, p.Open, Closer(p.Open))
}

// Closer is the bracket that closes open.
func Closer(open string) string {
	return map[string]string{"[": "]", "{": "}", "(": ")"}[open]
}

// Any reports whether something is pending.
func (p Pending) Any() bool {
	return p.Block > 0 || len(p.Defs) > 0 || p.EmptyDef > 0 || p.EmptyOps > 0 || p.EmptyInc > 0
}

// Err says what is pending as an error, or is nil.
func (p Pending) Err() error {
	switch {
	case p.Block > 0:
		return p.BlockErr()
	case len(p.Defs) > 0:
		d := p.Defs[0]
		return fmt.Errorf("line %d: ops: %s has no operations indented below it", d.Line, d.Name)
	case p.EmptyDef > 0:
		return fmt.Errorf("line %d: def: declares no constants: declare each on its own line indented below it, name=value", p.EmptyDef)
	case p.EmptyOps > 0:
		return fmt.Errorf("line %d: ops: declares no operations: declare each indented below it, name: params, with its body below that", p.EmptyOps)
	case p.EmptyInc > 0:
		return fmt.Errorf("line %d: inc: names no files: name each on its own line indented below it, - path", p.EmptyInc)
	}
	return nil
}

// Const is a constant declaration; Value is its raw text.
type Const struct {
	Name string
	// Required is set for a constant declared by its name alone, without a
	// value: each run must be given one.
	Required bool
	// Doc is the text of the # lines right above it, without the #.
	Doc string
	// Value is a literal: a number, "a string", true or false, JSON, or
	// $ENV_VAR; or, if Expr is set, an expression worked out when a run
	// starts, with the constants above it. It is empty when Chain computes
	// the value.
	Value string
	Expr  bool
	// Chain is the operation line that computes the value when a run
	// starts, such as `exec: date +%Y`.
	Chain *Step
	Line  int
	// File is the included file it comes from, or "" for the document.
	File string
}

// IsNumber reports whether s is a number as a literal writes it: 123,
// -1.5, 2e3.
func IsNumber(s string) bool { return eval.IsNumber(s) }

var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// reservedWords are values, never operation names.
var reservedWords = map[string]bool{"true": true, "false": true}

// ArgsRef is the value of a constant that takes the arguments after -- on
// the command line, as a list of strings: extra=$@.
const ArgsRef = "$@"

// EnvRef is a constant read from an environment variable: $NAME, ${NAME},
// or ${NAME:<default>}.
type EnvRef struct {
	Name string
	// Default is the value, as written, for when the variable is unset or
	// empty; HasDefault says whether there is one.
	Default    string
	HasDefault bool
}

// ParseEnvRef reads $NAME, ${NAME} or ${NAME:<default>}. The default is a
// literal: a "string", a number, true or false, or JSON.
func ParseEnvRef(value string) (EnvRef, error) {
	rest, ok := strings.CutPrefix(value, "$")
	if !ok {
		return EnvRef{}, fmt.Errorf("%s is not an environment variable: write $NAME", value)
	}
	if !strings.HasPrefix(rest, "{") {
		if !envName.MatchString(rest) {
			return EnvRef{}, fmt.Errorf(`%s is not an environment variable: write $NAME, or ${NAME:"default"}`, value)
		}
		return EnvRef{Name: rest}, nil
	}
	inner, closed := strings.CutSuffix(rest[1:], "}")
	if !closed {
		return EnvRef{}, fmt.Errorf(`%s: the } is missing: write ${NAME:"default"}`, value)
	}
	name, def, hasDef := strings.Cut(inner, ":")
	if strings.HasPrefix(def, "-") {
		// the shell's ${NAME:-default}, by habit
		return EnvRef{}, fmt.Errorf(`%s: the default follows the colon as a value, without the shell's -: ${%s:%s} (a negative number goes after a blank: ${%s: -1})`, value, strings.TrimSpace(name), quoteText(strings.TrimSpace(def[1:])), strings.TrimSpace(name))
	}
	name, def = strings.TrimSpace(name), strings.TrimSpace(def)
	if !envName.MatchString(name) {
		return EnvRef{}, fmt.Errorf(`%s: %q is not the name of an environment variable: write ${NAME:"default"}`, value, name)
	}
	if !hasDef {
		return EnvRef{Name: name}, nil
	}
	if !isLiteral(def) {
		return EnvRef{}, fmt.Errorf(`%s: the default %s is not a value: a string is written in "quotes"; or write a number, true or false, or JSON: ${%s:%s}`, value, def, name, quoteText(def))
	}
	return EnvRef{Name: name, Default: def, HasDefault: true}, nil
}

// isLiteral reports whether s is a literal value of a constant: a
// "string" without {{ }}, a number, true or false, or JSON.
func isLiteral(s string) bool {
	switch {
	case strings.HasPrefix(s, `"`):
		_, err := strconv.Unquote(s)
		return err == nil && !strings.Contains(s, "{{")
	case reservedWords[s] || IsNumber(s):
		return true
	case strings.HasPrefix(s, "[") || strings.HasPrefix(s, "{"):
		_, err := eval.JSON(s)
		return err == nil
	}
	return false
}

// quoteText writes s as a "string", unless it is one or another literal.
func quoteText(s string) string {
	if isLiteral(s) {
		return s
	}
	return strconv.Quote(s)
}

// constValue reads the value of a constant: a literal, or an operation line
// that computes it.
func constValue(name, value string, line int, block *string) (Const, error) {
	k := Const{Name: name, Value: value, Line: line}
	switch {
	case value == "":
		return Const{}, fmt.Errorf("line %d: def: %s: the value is missing", line, name)
	case strings.HasPrefix(value, `"`) && !strings.Contains(value, "{{") && !strings.Contains(value, `\{`):
		if _, err := strconv.Unquote(value); err == nil {
			return k, nil
		}
	case reservedWords[value] || IsNumber(value):
		return k, nil
	case strings.HasPrefix(value, "[") || strings.HasPrefix(value, "{"):
		if _, err := eval.JSON(value); err == nil {
			return k, nil
		}
	case value == ArgsRef:
		return k, nil
	case strings.HasPrefix(value, "$"):
		if _, err := ParseEnvRef(value); err != nil {
			return Const{}, fmt.Errorf("line %d: def: %s: %w", line, name, err)
		}
		return k, nil
	}
	step, opensBlock, isOp, err := OperationValue(value, line)
	if isOp {
		if opensBlock && block != nil {
			step.Values = []string{*block}
		}
		if err == nil && opensBlock && block == nil {
			err = errors.New("the ''' is not closed")
		}
		if err != nil {
			return Const{}, fmt.Errorf("line %d: def: %s: %w", line, name, err)
		}
		step.Indent = 0
		k.Value, k.Chain = "", &step
		return k, nil
	}
	if _, err := eval.Compile(value); err != nil {
		why, _, _ := strings.Cut(err.Error(), "\n")
		switch {
		case strings.HasPrefix(value, `"`):
			return Const{}, fmt.Errorf(`line %d: def: %s: %s is not a valid "string" (%s)`, line, name, value, why)
		case strings.HasPrefix(value, "[") || strings.HasPrefix(value, "{"):
			return Const{}, fmt.Errorf("line %d: def: %s: %s is not valid JSON, nor an expression (%s)", line, name, value, why)
		}
		return Const{}, fmt.Errorf(`line %d: def: %s: %s is not a value: a string is written in "quotes"; or write a number, true or false, JSON, $ENV_VAR, an expression such as def.a + 1, or an operation line such as exec: echo 1 (%s)`, line, name, value, why)
	}
	k.Expr = true
	return k, nil
}

// Operation is a reusable operation. Inside it, ctx holds only its Params.
type Operation struct {
	Name string
	// Doc are the # lines right above its declaration, as Step.Doc.
	Doc    []string
	Params []string
	// Defaults are the values, as written, of the params declared with
	// one, name = value; the others must be given.
	Defaults map[string]string
	Steps    []Step
	Line     int
	// File is the included file it comes from, or "" for the document.
	File string
}

// Step is one operation in a chain.
type Step struct {
	Op string
	// Inline is the text after the colon, trimmed and not split.
	Inline string
	// Values are the `- ` lines and blocks, in order; a block that
	// follows the colon comes first.
	Values []string
	// Block is set when the operation's line opens a block value: the first
	// of Values. The others are written on `- ` lines. Inline is then
	// empty, unless an operation line after the colon opens the block,
	// as in `peek: exec: '''`: Inline is that line.
	Block bool
	// TextValues are the indices of the Values written as ''' blocks:
	// text as written, never a literal to read.
	TextValues []int
	// Children are the steps indented below this one.
	Children []Step
	// Doc are the # lines right above it, without the #: what it is for.
	// Some may be steps commented out rather than words about it.
	Doc  []string
	Line int
	// Indent is the width of the step's indentation (a tab counts as 4).
	Indent int
	// File is the included file it comes from, or "" for the document.
	File string
}

var word = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]*$`)

// ValidWord reports whether s can name an operation.
func ValidWord(s string) bool { return word.MatchString(s) && !reservedWords[s] }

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
	// lines are the line numbers of step.Values, for def: blocks, and
	// blocks the text of the ''' values that constants open, by index
	lines  []int
	blocks map[int]string
	// docs are the # lines right above each of step.Values, for def:
	docs map[int]string
}

// block is a block value being read.
type block struct {
	owner *node
	start int
	lines []string
	// konst is set for a constant's value: the index of the constant in
	// owner's values, or -1
	konst int
}

// end stores the text of the block where it belongs.
func (b *block) end() {
	if b.konst < 0 {
		s := &b.owner.step
		s.TextValues = append(s.TextValues, len(s.Values))
		s.Values = append(s.Values, dedent(b.lines))
		return
	}
	if b.owner.blocks == nil {
		b.owner.blocks = map[int]string{}
	}
	b.owner.blocks[b.konst] = dedent(b.lines)
}

// Parse reads a complete document.
func Parse(src string) (*Document, error) {
	doc, pending, err := ParseDraft(src)
	if err == nil {
		err = pending.Err()
	}
	switch {
	case err != nil:
		return nil, err
	case len(doc.Steps) == 0:
		return nil, fmt.Errorf("the document has no operations to run")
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
	var consts *node // the open `def:` block, if any
	var incs *node   // the open `inc:` block, if any
	var open *block  // the open ''' value, if any
	var list *spread // the [ or { value that goes on below, if any
	var blocks []Span
	var note []string // the # lines right above the line being read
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
				open.end()
				blocks = append(blocks, Span{open.start, num})
				open = nil
			} else {
				open.lines = append(open.lines, line)
			}
			continue
		}
		if text == "" || strings.HasPrefix(text, "#") {
			if text == "" {
				note = nil
			} else {
				note = append(note, strings.TrimSpace(strings.TrimPrefix(text, "#")))
			}
			continue
		}
		above := note
		note = nil
		if list != nil {
			// a line of a [ or { value: read on, up to the one that closes it
			list.lines = append(list.lines, line)
			if list.open = Brackets(list.open, text); len(list.open) > 0 {
				continue
			}
			blocks = append(blocks, Span{list.start, num})
			num, line, above = list.start, list.joined(), list.above
			text = strings.TrimLeft(line, " \t")
			list = nil
		} else if OpensBrackets(text) {
			list = &spread{start: num, first: line, open: Brackets(nil, text), above: above}
			continue
		}
		indent := indentation(line[:len(line)-len(text)])

		// Lines indented below `def:` are its constants, one per line.
		if consts != nil && indent > consts.indent {
			if strings.HasPrefix(text, "-") {
				return nil, Pending{}, fmt.Errorf("line %d: def: one name=value per line, without -", num)
			}
			value := strings.TrimSpace(text)
			if above = described(above); len(above) > 0 {
				if consts.docs == nil {
					consts.docs = map[int]string{}
				}
				consts.docs[len(consts.step.Values)] = strings.Join(above, " ")
			}
			consts.step.Values = append(consts.step.Values, value)
			consts.lines = append(consts.lines, num)
			if OpensBlock(value) {
				// name=op: ''' : the lines up to ''' are the operation's value
				open = &block{owner: consts, start: num, konst: len(consts.step.Values) - 1}
			}
			continue
		}
		consts = nil

		// Lines indented below `inc:` are paths, each on a `- ` line.
		if incs != nil && indent > incs.indent {
			path, ok := strings.CutPrefix(text, "-")
			if !ok {
				return nil, Pending{}, fmt.Errorf("line %d: inc: one - path per line", num)
			}
			if path = strings.TrimSpace(path); path == "" {
				return nil, Pending{}, fmt.Errorf("line %d: inc: the path is missing", num)
			}
			incs.step.Values = append(incs.step.Values, path)
			incs.lines = append(incs.lines, num)
			continue
		}
		incs = nil

		if strings.HasPrefix(text, "-") {
			if last == nil {
				return nil, Pending{}, fmt.Errorf("line %d: a value line needs an operation above it", num)
			}
			if last.step.Op == KeywordIncludes {
				return nil, Pending{}, fmt.Errorf("line %d: inc: one - path per line, indented below it", num)
			}
			if last.step.Op == KeywordConsts {
				return nil, Pending{}, fmt.Errorf("line %d: def: one name=value per line, indented below it, without -", num)
			}
			value := strings.TrimSpace(text[1:])
			if value == blockQuote {
				open = &block{owner: last, start: num, konst: -1}
			} else if value != "" {
				last.step.Values = append(last.step.Values, value)
			}
			continue
		}

		step, opensBlock, err := parseOperation(text, num)
		if err != nil {
			return nil, Pending{}, err
		}
		step.Doc = above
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
			open = &block{owner: n, start: num, konst: -1}
		}
		if step.Op == KeywordConsts && parent == root {
			consts = n
		}
		if step.Op == KeywordIncludes && parent == root {
			incs = n
		}
	}
	var pending Pending
	if open != nil {
		if open.konst >= 0 {
			open.end() // a draft: the value as far as it goes
		}
		pending.Block, pending.Open = open.start, blockQuote
		blocks = append(blocks, Span{open.start, max(lastLine, open.start)})
	}
	if list != nil {
		pending.Block, pending.Open = list.start, string(list.open[0])
		blocks = append(blocks, Span{list.start, max(lastLine, list.start)})
	}
	doc, rest, err := document(root.children)
	if doc != nil {
		doc.Blocks = blocks
	}
	rest.Block, rest.Open = pending.Block, pending.Open
	return doc, rest, err
}

// spread is a [ or { value that goes on over the lines below the one that
// opens it.
type spread struct {
	start int
	// above are the # lines right above its first line
	above []string
	first string
	lines []string
	// open are the brackets not closed yet
	open []byte
}

// joined is the value as one line: the lines below the first keep their
// indentation relative to each other.
func (s *spread) joined() string {
	return s.first + "\n" + dedent(s.lines)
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

// described drops the lines of a constant's comment that are a constant
// commented out, name=value, rather than words about it.
func described(lines []string) []string {
	var out []string
	for _, l := range lines {
		if name, _, ok := strings.Cut(l, "="); ok && eval.ValidName(strings.TrimSpace(name)) && !strings.Contains(name, " ") {
			continue
		}
		out = append(out, l)
	}
	return out
}

// parseOperation reads `word`, `word:`, `word: text`, or a word whose line opens a block.
func parseOperation(text string, num int) (s Step, opensBlock bool, err error) {
	name, rest, hasValues := strings.Cut(text, ":")
	name = strings.TrimSpace(name)
	if !ValidOperation(name) {
		if !hasValues {
			return Step{}, false, fmt.Errorf("line %d: expected `operation: values`, got %q", num, text)
		}
		return Step{}, false, fmt.Errorf("line %d: invalid operation name %q", num, name)
	}
	s = Step{Op: name, Line: num}
	rest = strings.TrimSpace(rest)
	if rest == blockQuote {
		s.Block = true
		return s, true, nil
	}
	s.Inline = rest
	if _, opens, isOp, err := OperationValue(rest, num); isOp && opens && err == nil {
		// an operation line that opens a block value, as peek's can
		s.Block = true
		return s, true, nil
	}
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

// document builds the document from the top-level nodes. It also returns
// what is pending: the operations declared without a body yet, and a def:,
// ops: or inc: that declares nothing.
func document(top []*node) (*Document, Pending, error) {
	doc := &Document{DefIndent: -1}
	var pending Pending
	seen := map[string]bool{}
	defLine, opsLine, incLine := 0, 0, 0
	declared := map[string]int{} // the line of each operation under ops:
	for _, n := range top {
		s := n.step
		doc.EndsInOps, doc.EndsInDef, doc.DefIndent = false, "", -1
		switch s.Op {
		case KeywordConsts:
			if defLine > 0 {
				return nil, Pending{}, fmt.Errorf("line %d: def: is written once, in line %d: declare the constants there", s.Line, defLine)
			}
			defLine = s.Line
			if s.Inline != "" || s.Block {
				return nil, Pending{}, fmt.Errorf("line %d: def: stands alone: declare each constant on its own line indented below it, name=value", s.Line)
			}
			if len(s.Values) == 0 {
				pending.EmptyDef = s.Line
			}
			for i, a := range s.Values {
				block, hasBlock := n.blocks[i]
				line := n.lines[i]
				name, value, ok := strings.Cut(a, "=")
				name = strings.TrimSpace(name)
				if !ok && !eval.ValidName(name) {
					return nil, Pending{}, fmt.Errorf("line %d: def: expected name=value, or a name alone for a constant each run must be given, got %q", line, a)
				}
				if err := eval.CheckName(name); err != nil {
					return nil, Pending{}, fmt.Errorf("line %d: def: %w", line, err)
				}
				if seen[name] {
					return nil, Pending{}, fmt.Errorf("line %d: def: %q is declared twice", line, name)
				}
				seen[name] = true
				if !ok {
					doc.Consts = append(doc.Consts, Const{Name: name, Required: true, Doc: n.docs[i], Line: line})
					continue
				}
				var text *string
				if hasBlock {
					text = &block
				}
				k, err := constValue(name, strings.TrimSpace(value), line, text)
				if err != nil {
					return nil, Pending{}, err
				}
				k.Doc = n.docs[i]
				doc.Consts = append(doc.Consts, k)
			}
		case KeywordIncludes:
			if s.Inline != "" || s.Block {
				return nil, Pending{}, fmt.Errorf("line %d: inc: stands alone: name each file on its own line indented below it, - path", s.Line)
			}
			if incLine > 0 {
				return nil, Pending{}, fmt.Errorf("line %d: inc: is written once, in line %d: name the files there", s.Line, incLine)
			}
			incLine = s.Line
			if len(s.Values) == 0 {
				pending.EmptyInc = s.Line
			}
			for i, path := range s.Values {
				doc.Includes = append(doc.Includes, Include{Path: path, Line: n.lines[i]})
			}
		case KeywordOperation:
			if s.Inline != "" || len(s.Values) > 0 {
				return nil, Pending{}, fmt.Errorf("line %d: ops: stands alone: declare each operation indented below it, name: params, with its body indented below that", s.Line)
			}
			if opsLine > 0 {
				return nil, Pending{}, fmt.Errorf("line %d: ops: is written once, in line %d: declare the operations there", s.Line, opsLine)
			}
			opsLine = s.Line
			doc.EndsInOps = true
			if len(n.children) == 0 {
				pending.EmptyOps = s.Line
			}
			for _, d := range n.children {
				o, err := parseOperationDecl(d)
				if err != nil {
					return nil, Pending{}, err
				}
				if at, dup := declared[o.Name]; dup {
					return nil, Pending{}, fmt.Errorf("line %d: ops: %s is declared twice, also in line %d", o.Line, o.Name, at)
				}
				declared[o.Name] = o.Line
				doc.EndsInDef, doc.DefIndent = o.Name, d.indent
				if len(o.Steps) == 0 {
					pending.Defs = append(pending.Defs, o)
				} else {
					doc.Operations = append(doc.Operations, o)
				}
			}
		default:
			doc.Steps = append(doc.Steps, steps([]*node{n})...)
		}
	}
	return doc, pending, nil
}

// parseOperationDecl reads a declaration under ops:, name: param; ...,
// with its body below it.
func parseOperationDecl(n *node) (Operation, error) {
	s := n.step
	if s.Op == KeywordConsts || s.Op == KeywordOperation || s.Op == KeywordIncludes {
		return Operation{}, fmt.Errorf("line %d: %q is a keyword", s.Line, s.Op)
	}
	if !ValidWord(s.Op) || s.Block {
		return Operation{}, fmt.Errorf("line %d: ops: expected name: param; ... (the body indented below it), got %q", s.Line, s.Op)
	}
	if len(s.Values) > 0 {
		return Operation{}, fmt.Errorf("line %d: ops: %s: its params go on its line, %s: param; param", s.Line, s.Op, s.Op)
	}
	params, err := SplitParams(s.Inline)
	if err != nil {
		return Operation{}, fmt.Errorf("line %d: %w", s.Line, err)
	}
	o := Operation{Name: s.Op, Line: s.Line, Steps: steps(n.children), Doc: s.Doc}
	seen := map[string]bool{}
	for _, p := range params {
		if name, value, ok := CutParam(p); ok {
			if value == "" {
				return Operation{}, fmt.Errorf("line %d: ops: %s: param %s: the default value is missing after =", s.Line, o.Name, name)
			}
			if o.Defaults == nil {
				o.Defaults = map[string]string{}
			}
			o.Defaults[name] = value
			p = name
		}
		if err := eval.CheckParam(p); err != nil {
			return Operation{}, fmt.Errorf("line %d: ops: %s: %w", s.Line, o.Name, err)
		}
		if seen[p] {
			return Operation{}, fmt.Errorf("line %d: ops: %s: param %q is listed twice", s.Line, o.Name, p)
		}
		seen[p] = true
		o.Params = append(o.Params, p)
	}
	return o, nil
}
