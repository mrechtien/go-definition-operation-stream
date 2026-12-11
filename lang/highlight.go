package lang

import (
	"strings"
	"unicode"

	"github.com/mrechtien/go-defops/eval"
	"github.com/mrechtien/go-defops/op"
	"github.com/mrechtien/go-defops/spec"
)

// Token is the kind of a part of a line, for highlighting: what it means
// in the language, not how it looks. An editor maps each to a style.
type Token int

const (
	Plain Token = iota
	// Comment is a # line.
	Comment
	// Keyword is a section: def:, ops:, inc:.
	Keyword
	// Operation is the name of an operation, where it is used or declared.
	Operation
	// OpsRef is the ops. of a call of a declared operation.
	OpsRef
	// Param is the name of a param, where it is given or declared.
	Param
	// Const is the name of a constant where it is declared.
	Const
	// Punct is punctuation: : ; = - , brackets and operators.
	Punct
	// String is a string, a value of data, a path or the text of a block.
	String
	// Template is the {{ and }} around an expression in a string.
	Template
	// Literal is a number, true, false or nil.
	Literal
	// It is the item.
	It
	// Ctx is ctx, and CtxName the name read from it.
	Ctx
	CtxName
	// Def is def, and DefName the constant read from it.
	Def
	DefName
	// Function is a function called in an expression.
	Function
	// ShellVar is a $variable in a shell line other than $it, $ctx_<name>,
	// $def_<name> and a param: one of the environment.
	ShellVar
	// Key is a name inside a value: a key of a map ({name: ...}) or a
	// name in a selector (.a.b).
	Key
	// WordOp is an operator written as a word: in, and, or, not, ...
	WordOp
)

// Span is a part of a line, From and To in bytes.
type Span struct {
	From, To int
	Token    Token
}

// Highlight returns the parts of each line worth a style of their own,
// in order; what they leave out is Plain.
func (s *Session) Highlight(lines []string) [][]Span { return Highlight(s.reg, lines) }

// Highlight returns the parts of each line worth a style of their own,
// knowing the operations of reg.
func Highlight(reg *op.Registry, lines []string) [][]Span {
	h := highlighter{reg: reg, declIndent: -1}
	out := make([][]Span, len(lines))
	for i, l := range lines {
		h.spans = nil
		opens := !h.inBlock && len(h.brackets) == 0 && spec.OpensBrackets(l)
		h.line(l)
		if opens {
			h.brackets, h.prev = spec.Brackets(nil, strings.TrimSpace(l)), lastByte(l)
		}
		out[i] = h.spans
	}
	return out
}

type highlighter struct {
	reg   *op.Registry
	spans []Span
	// inBlock is set inside a ''' value
	inBlock bool
	// brackets are those open in a list or map that goes on over several
	// lines, prev the last byte before the line that is not blank
	brackets []byte
	prev     byte
	// section is the keyword whose block the lines are in, or ""
	section string
	// declIndent is the indentation of the declarations under ops:
	declIndent int
	// lastOp is the operation of the last operation line, which - lines
	// belong to
	lastOp string
	// params are those of the operation declared last under ops:, which
	// its body reads by name
	params map[string]bool
	// bound are the names sidechains bind, read like it, since the start of
	// the chain or body
	bound map[string]bool
}

func (h *highlighter) add(from, to int, t Token) {
	if to > from {
		h.spans = append(h.spans, Span{from, to, t})
	}
}

func (h *highlighter) line(l string) {
	text := strings.TrimLeft(l, " \t")
	at := len(l) - len(text)
	trimmed := strings.TrimRight(text, " \t\r")
	if h.inBlock {
		if trimmed == `'''` {
			h.inBlock = false
			h.add(at, at+3, Punct)
		} else {
			h.add(at, at+len(trimmed), String)
		}
		return
	}
	if len(h.brackets) > 0 && trimmed != "" && !strings.HasPrefix(trimmed, "#") {
		// a line of a list or map: what it holds are expressions
		h.expressionIn(trimmed, at, h.brackets, h.prev)
		h.brackets, h.prev = spec.Brackets(h.brackets, trimmed), lastByte(trimmed)
		return
	}
	switch {
	case trimmed == "":
		return
	case strings.HasPrefix(trimmed, "#"):
		h.add(at, at+len(trimmed), Comment)
		return
	}
	if at == 0 {
		h.section, h.params = "", nil
		name, rest, ok := strings.Cut(trimmed, ":")
		if ok && strings.TrimSpace(rest) == "" && (name == spec.KeywordConsts || name == spec.KeywordOperation || name == spec.KeywordIncludes) {
			h.section, h.declIndent, h.bound = name, -1, nil
			h.add(0, len(name)+1, Keyword)
			return
		}
	}
	switch h.section {
	case spec.KeywordConsts:
		h.constant(trimmed, at)
		return
	case spec.KeywordIncludes:
		if strings.HasPrefix(trimmed, "-") {
			h.add(at, at+1, Punct)
			h.add(at+1, at+len(trimmed), String)
		}
		return
	case spec.KeywordOperation:
		if h.declIndent < 0 {
			h.declIndent = at
		}
		if at <= h.declIndent {
			h.declaration(trimmed, at)
			return
		}
	}
	h.chainLine(trimmed, at)
}

// constant is name=value under def:.
func (h *highlighter) constant(text string, at int) {
	name, value, ok := strings.Cut(text, "=")
	if !ok {
		h.add(at, at+len(text), Const)
		return
	}
	h.add(at, at+len(strings.TrimRight(name, " ")), Const)
	eq := at + len(name)
	h.add(eq, eq+1, Punct)
	if t := strings.TrimSpace(value); strings.HasPrefix(t, "$") {
		h.envRef(t, eq+1+strings.Index(value, t))
		return
	}
	h.value(value, eq+1)
}

// envRef is a constant's $NAME, ${NAME} or ${NAME:<default>}: the variable
// like one in a shell line, the default like a value.
func (h *highlighter) envRef(text string, at int) {
	inner, braced := strings.CutPrefix(text, "${")
	if !braced {
		h.add(at, at+len(text), ShellVar)
		return
	}
	inner = strings.TrimSuffix(inner, "}")
	name, def, hasDef := strings.Cut(inner, ":")
	h.add(at, at+2+len(name), ShellVar)
	if hasDef {
		colon := at + 2 + len(name)
		h.add(colon, colon+1, Punct)
		h.expression(def, colon+1)
	}
	if strings.HasSuffix(text, "}") {
		h.add(at+len(text)-1, at+len(text), ShellVar)
	}
}

// declaration is name: param; param = default under ops:.
func (h *highlighter) declaration(text string, at int) {
	name, rest, hasColon := strings.Cut(text, ":")
	h.add(at, at+len(strings.TrimRight(name, " ")), Operation)
	h.params, h.bound = nil, nil
	if !hasColon {
		return
	}
	colon := at + len(name)
	h.add(colon, colon+1, Punct)
	h.paramList(rest, colon+1, true)
	h.params = map[string]bool{}
	for _, p := range paramParts(rest) {
		name, _, _ := strings.Cut(rest[p.from:p.to], "=")
		h.params[strings.TrimSpace(name)] = true
	}
}

// chainLine is an operation line, or a - line of the one above.
func (h *highlighter) chainLine(text string, at int) {
	if rest, ok := strings.CutPrefix(text, "-"); ok {
		h.add(at, at+1, Punct)
		if strings.TrimSpace(rest) == `'''` {
			h.blockOpener(rest, at+1)
			return
		}
		h.arg(h.lastOp, rest, at+1, false)
		return
	}
	h.lastOp, _, _ = strings.Cut(text, ":")
	h.lastOp = strings.TrimSpace(h.lastOp)
	h.operationLine(text, at)
}

// operationLine is name: rest, or name.
func (h *highlighter) operationLine(text string, at int) {
	name, rest, hasColon := strings.Cut(text, ":")
	trimmed := strings.TrimRight(name, " ")
	if called, ok := spec.CalledDef(trimmed); ok {
		h.add(at, at+len(spec.DefCall), OpsRef)
		h.add(at+len(spec.DefCall), at+len(spec.DefCall)+len(called), Operation)
	} else {
		h.add(at, at+len(trimmed), Operation)
	}
	if !hasColon {
		return
	}
	colon := at + len(name)
	h.add(colon, colon+1, Punct)
	if strings.TrimSpace(rest) == `'''` {
		h.blockOpener(rest, colon+1)
		return
	}
	h.arg(trimmed, rest, colon+1, true)
}

func (h *highlighter) blockOpener(rest string, at int) {
	i := strings.Index(rest, `'''`)
	h.add(at+i, at+i+3, Punct)
	h.inBlock = true
}

// arg is what an operation takes, as its Input says: after the colon
// (inline), or on a - line.
func (h *highlighter) arg(opName, text string, at int, inline bool) {
	if _, called := spec.CalledDef(opName); called {
		h.paramList(text, at, false)
		return
	}
	d, ok := h.reg.Lookup(opName)
	if !ok {
		h.expression(text, at)
		return
	}
	if d.LineParams() && !inline {
		h.paramList(text, at, false) // a param, on a - line
		return
	}
	if d.Wraps && inline {
		// an operation line, whose - lines follow
		if line, _, isOp, _ := spec.OperationValue(text, 0); isOp {
			lead := len(text) - len(strings.TrimLeft(text, " "))
			h.lastOp = line.Op
			h.operationLine(strings.TrimSpace(text), at+lead)
		}
		return
	}
	if d.Binds {
		// the name, read like it after it
		name := strings.TrimSpace(text)
		lead := len(text) - len(strings.TrimLeft(text, " "))
		h.add(at+lead, at+lead+len(name), It)
		if h.bound == nil {
			h.bound = map[string]bool{}
		}
		h.bound[name] = true
		return
	}
	switch d.Input {
	case op.Named:
		h.paramList(text, at, false)
	case op.Expression:
		h.expression(text, at)
	case op.Values:
		if inline {
			h.values(text, at)
		} else {
			h.datum(text, at)
		}
	case op.Raw:
		if d.Shell {
			h.shell(text, at)
		} else if d.Name == "select" {
			h.selectors(text, at)
		} else if t := strings.TrimSpace(text); strings.HasPrefix(t, "{") || strings.HasPrefix(t, "[") {
			h.expression(text, at) // JSON reads like an expression
		}
	}
}

// paramList is name = value; ... , or in a declaration also bare names.
func (h *highlighter) paramList(text string, at int, decl bool) {
	for _, p := range paramParts(text) {
		part := text[p.from:p.to]
		lead := len(part) - len(strings.TrimLeft(part, " "))
		name, value, hasEq := strings.Cut(part, "=")
		if !hasEq || strings.HasPrefix(value, "=") {
			if decl {
				h.add(at+p.from+lead, at+p.from+len(strings.TrimRight(part, " ")), Param)
			} else {
				h.expression(part, at+p.from)
			}
		} else {
			h.add(at+p.from+lead, at+p.from+len(strings.TrimRight(name, " ")), Param)
			eq := at + p.from + len(name)
			h.add(eq, eq+1, Punct)
			h.value(value, eq+1)
		}
		if p.to < len(text) {
			h.add(at+p.to, at+p.to+1, Punct) // the ;
		}
	}
}

// value is a param's or constant's value: an operation line, or else an
// expression (literals are expressions too).
func (h *highlighter) value(text string, at int) {
	if _, _, isOp, _ := spec.OperationValue(text, 0); isOp {
		lead := len(text) - len(strings.TrimLeft(text, " "))
		h.operationLine(strings.TrimSpace(text), at+lead)
		return
	}
	h.expression(text, at)
}

// values is data separated by ;.
func (h *highlighter) values(text string, at int) {
	for _, p := range splitTop(text, false) {
		h.datum(text[p.from:p.to], at+p.from)
		if p.to < len(text) {
			h.add(at+p.to, at+p.to+1, Punct)
		}
	}
}

// datum is one value of data: a literal, JSON, or text as written.
func (h *highlighter) datum(text string, at int) {
	t := strings.TrimSpace(text)
	lead := len(text) - len(strings.TrimLeft(text, " "))
	switch {
	case t == "":
	case strings.HasPrefix(t, `"`), strings.HasPrefix(t, "{"), strings.HasPrefix(t, "["):
		h.expression(text, at)
	case t == "true" || t == "false" || spec.IsNumber(t) || isRange(t):
		h.expression(text, at)
	default:
		h.add(at+lead, at+lead+len(t), String)
	}
}

func isRange(t string) bool {
	for _, r := range t {
		if !unicode.IsDigit(r) && r != '.' && r != '-' {
			return false
		}
	}
	return strings.Contains(t, "..")
}

// shell marks the $variables of a shell line.
func (h *highlighter) shell(text string, at int) {
	for i := 0; i < len(text); i++ {
		if text[i] != '$' {
			continue
		}
		j := i + 1
		braced := j < len(text) && text[j] == '{'
		if braced {
			j++
		}
		for j < len(text) && (isWordByte(text[j])) {
			j++
		}
		if braced && j < len(text) && text[j] == '}' {
			j++
		}
		if j > i+1 {
			name := strings.Trim(text[i+1:j], "{}")
			tok := ShellVar
			switch {
			case name == eval.It || h.bound[name]:
				tok = It
			case h.fieldOf(name) != "":
				// $it_ and $<name>_ like it, the field like a field
				head := strings.Index(text[i:j], h.fieldOf(name)) + len(h.fieldOf(name))
				h.add(at+i, at+i+head, It)
				tok, i = Key, i+head
			case strings.HasPrefix(name, eval.ShellDefs):
				tok = DefName
			case strings.HasPrefix(name, eval.ShellCtx) && len(name) > len(eval.ShellCtx):
				// $ctx_ like ctx, the name like the names read from it
				head := strings.Index(text[i:j], eval.ShellCtx) + len(eval.ShellCtx)
				h.add(at+i, at+i+head, Ctx)
				tok, i = CtxName, i+head
			case h.params[name]:
				tok = Param
			}
			h.add(at+i, at+j, tok)
			i = j - 1
		}
	}
}

// expression marks the parts of an expression, and of the {{ }} parts of
// its strings.
func (h *highlighter) expression(text string, at int) { h.expressionIn(text, at, nil, 0) }

// expressionIn marks the parts of a line of an expression, within the
// brackets open before it, the last byte before it that is not blank being
// prev.
func (h *highlighter) expressionIn(text string, at int, open []byte, prev byte) {
	// open holds the brackets around i, prev the last byte before i that
	// is not blank
	open = append([]byte(nil), open...)
	for i := 0; i < len(text); {
		c := text[i]
		start := i
		switch {
		case c == ' ' || c == '\t':
			i++
			continue
		case c == '"':
			i = h.dqString(text, i, at)
		case c == '\'' || c == '`':
			j := skipQuote(text, i)
			h.add(at+i, at+j, String)
			i = j
		case c >= '0' && c <= '9':
			j := i
			for j < len(text) && (isWordByte(text[j]) || (text[j] == '.' && j+1 < len(text) && text[j+1] >= '0' && text[j+1] <= '9')) {
				j++
			}
			h.add(at+i, at+j, Literal)
			i = j
		case isWordByte(c):
			j := i
			for j < len(text) && isWordByte(text[j]) {
				j++
			}
			inMap := len(open) > 0 && open[len(open)-1] == '{'
			switch {
			case prev == '.' && !(j < len(text) && text[j] == '('):
				h.add(at+i, at+j, Key) // a field: it.name
				i = j
			case inMap && (prev == '{' || prev == ',') && nextByte(text, j) == ':':
				h.add(at+i, at+j, Key) // a key: {name: ...}
				i = j
			case wordOps[text[i:j]] && !(j < len(text) && text[j] == '('):
				h.add(at+i, at+j, WordOp)
				i = j
			default:
				i = h.word(text, i, j, at)
			}
		default:
			j := i + 1
			if c == '{' && j < len(text) && text[j] == '{' {
				j++
			}
			h.add(at+i, at+j, Punct)
			switch c {
			case '(', '[', '{':
				open = append(open, c)
			case ')', ']', '}':
				if len(open) > 0 {
					open = open[:len(open)-1]
				}
			}
			i = j
		}
		prev = text[i-1]
		if i-start > 1 && prev != '.' {
			prev = 'a' // a name, number or string: what matters is its last byte only for .
		}
	}
}

// lastByte is the last byte of l that is not blank, or 0.
func lastByte(l string) byte {
	if t := strings.TrimRight(l, " \t\r"); t != "" {
		return t[len(t)-1]
	}
	return 0
}

// fieldOf returns the prefix of a shell variable that names a field of
// the item or of a sidechain's value: it_ or <name>_; "" if it has none.
func (h *highlighter) fieldOf(name string) string {
	head, field, ok := strings.Cut(name, "_")
	if !ok || field == "" || (head != eval.It && !h.bound[head]) {
		return ""
	}
	return head + "_"
}

// wordOps are the operators of expressions written as words.
var wordOps = map[string]bool{
	"in": true, "and": true, "or": true, "not": true, "matches": true,
	"contains": true, "startsWith": true, "endsWith": true,
}

// nextByte is the first byte at or after i that is not blank, or 0.
func nextByte(text string, i int) byte {
	for ; i < len(text); i++ {
		if text[i] != ' ' && text[i] != '\t' {
			return text[i]
		}
	}
	return 0
}

// selectors marks select's selectors, separated by ;: names as Key,
// "quoted" names as String, positions as Literal.
func (h *highlighter) selectors(text string, at int) {
	inBrackets := false
	for i := 0; i < len(text); {
		c := text[i]
		switch {
		case c == ' ' || c == '\t':
			i++
		case c == '"':
			j := skipQuote(text, i)
			h.add(at+i, at+j, String)
			i = j
		case strings.IndexByte(".*[]{}()|:;", c) >= 0:
			switch c {
			case '[':
				inBrackets = true
			case ']':
				inBrackets = false
			}
			h.add(at+i, at+i+1, Punct)
			i++
		default:
			j := i
			for j < len(text) && strings.IndexByte(" \t\".*[]{}()|:;", text[j]) < 0 {
				j++
			}
			if inBrackets {
				h.add(at+i, at+j, Literal)
			} else {
				h.add(at+i, at+j, Key)
			}
			i = j
		}
	}
}

// word marks the name text[i:j] and, for ctx and def, the name read from
// them; it returns where the expression goes on.
func (h *highlighter) word(text string, i, j, at int) int {
	w := text[i:j]
	member := func(head, name Token) int {
		h.add(at+i, at+j, head)
		k := j
		if k < len(text) && text[k] == '?' {
			k++
		}
		if k < len(text) && text[k] == '.' {
			e := k + 1
			for e < len(text) && isWordByte(text[e]) {
				e++
			}
			h.add(at+j, at+k+1, Punct)
			h.add(at+k+1, at+e, name)
			return e
		}
		return j
	}
	switch {
	case w == eval.It:
		h.add(at+i, at+j, It)
	case w == eval.Ctx:
		return member(Ctx, CtxName)
	case w == eval.Defs:
		return member(Def, DefName)
	case w == "true" || w == "false" || w == "nil":
		h.add(at+i, at+j, Literal)
	case j < len(text) && text[j] == '(':
		h.add(at+i, at+j, Function)
	case h.params[w]:
		h.add(at+i, at+j, Param)
	case h.bound[w]:
		h.add(at+i, at+j, It)
	}
	return j
}

// dqString marks a "string", with its {{ }} parts, and returns the index
// after it.
func (h *highlighter) dqString(text string, i, at int) int {
	lit := i
	j := i + 1
	for j < len(text) {
		switch {
		case text[j] == '\\':
			j += 2
			continue
		case text[j] == '"':
			h.add(at+lit, at+j+1, String)
			return j + 1
		case strings.HasPrefix(text[j:], "{{"):
			end := strings.Index(text[j+2:], "}}")
			if end < 0 {
				break
			}
			end += j + 2
			h.add(at+lit, at+j, String)
			h.add(at+j, at+j+2, Template)
			h.expression(text[j+2:end], at+j+2)
			h.add(at+end, at+end+2, Template)
			j = end + 2
			lit = j
			continue
		}
		j++
	}
	h.add(at+lit, at+len(text), String) // not closed yet
	return len(text)
}

func skipQuote(text string, i int) int {
	q := text[i]
	for j := i + 1; j < len(text); j++ {
		if text[j] == '\\' && q != '`' {
			j++
			continue
		}
		if text[j] == q {
			return j + 1
		}
	}
	return len(text)
}

func isWordByte(c byte) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}

type part struct{ from, to int }

// splitTop splits text at the semicolons outside of strings (and, with
// brackets set, of brackets).
func splitTop(text string, brackets bool) []part {
	var out []part
	depth, from := 0, 0
	for i := 0; i < len(text); i++ {
		switch c := text[i]; {
		case c == '"' || c == '\'' || c == '`':
			i = skipQuote(text, i) - 1
		case brackets && (c == '(' || c == '[' || c == '{'):
			depth++
		case brackets && (c == ')' || c == ']' || c == '}'):
			depth--
		case c == ';' && depth <= 0:
			out = append(out, part{from, i})
			from = i + 1
		}
	}
	return append(out, part{from, len(text)})
}

// paramParts splits params at the semicolons that start a new param, as
// spec.SplitParams does: a part that does not start with name = (or is a
// bare name) belongs to the one before it.
func paramParts(text string) []part {
	var out []part
	for _, p := range splitTop(text, true) {
		piece := strings.TrimSpace(text[p.from:p.to])
		_, _, named := spec.CutParam(piece)
		if len(out) > 0 && !named && !spec.ValidWord(piece) {
			out[len(out)-1].to = p.to
			continue
		}
		out = append(out, p)
	}
	return out
}
