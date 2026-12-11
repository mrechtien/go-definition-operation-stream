package lang

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/mrechtien/go-defops/engine"
	"github.com/mrechtien/go-defops/eval"
	"github.com/mrechtien/go-defops/op"
	"github.com/mrechtien/go-defops/spec"
)

// Completion is what can be offered for the text before the cursor.
//
// Candidates are offered only where the language knows the choices:
// operation names, and the ctx names known at that point. Values and
// expressions are the user's own text; for those, Hint describes the
// syntax.
type Completion struct {
	// Prefix is the text before the cursor that a candidate replaces.
	Prefix     string
	Candidates []Candidate
	// Hint describes what is expected where the cursor is.
	Hint string
	// Shell is set when the cursor is in a shell line (exec's input).
	Shell bool
}

// Candidate is one possible completion.
type Candidate struct {
	// Value replaces Prefix; it already includes what follows it, such as
	// ": " after an operation that takes input.
	Value       string
	Description string
	Group       string
}

// Groups of candidates. Operations are grouped by their kind (initiating,
// intermediate, aggregate).
const (
	GroupDefs     = "def"
	GroupOps      = "ops"
	GroupKeywords = "keywords"
	GroupContext  = "ctx"
)

var (
	ctxMember  = regexp.MustCompile(`\bctx\??\.([A-Za-z_][A-Za-z0-9_]*)?$`)
	defsMember = regexp.MustCompile(`\bdef\??\.([A-Za-z_][A-Za-z0-9_]*)?$`)
	identifier = regexp.MustCompile(`(?:^|[^A-Za-z0-9_.$])([A-Za-z_][A-Za-z0-9_]*)$`)
	shellVar   = regexp.MustCompile(`\$\{?([A-Za-z_][A-Za-z0-9_]*)?$`)
	constRef   = regexp.MustCompile(`\$([A-Za-z_][A-Za-z0-9_]*)?$`)
)

// Complete returns what can be completed in line, which is to be added to
// the document, with the cursor at byte offset cursor.
func (s *Session) Complete(line string, cursor int) Completion {
	if cursor < 0 || cursor > len(line) {
		cursor = len(line)
	}
	before := line[:cursor]
	// the line goes at the point: only the lines above it are its context
	doc, pending, err := spec.ParseDraft(s.textBefore())
	if err != nil {
		return Completion{Hint: "the document has an error: " + err.Error()}
	}
	if pending.Block > 0 && pending.Open == `'''` {
		return Completion{Hint: `inside a ''' value, which is text as written; end it with '''`}
	}
	if pending.Block > 0 {
		return Completion{Hint: "inside a list or map written over several lines; close it with " + spec.Closer(pending.Open)}
	}
	indent := width(before)
	rest := strings.TrimLeft(before, " \t")
	c := completer{s: s, doc: doc, pending: pending, indent: indent}

	switch {
	case strings.HasPrefix(rest, "#"):
		return Completion{}
	case rest == "-" || strings.HasPrefix(rest, "- "):
		// a value line belongs to the operation above
		name, ok := s.lastOperation()
		if !ok {
			return Completion{Hint: "a value line needs an operation above it"}
		}
		text := strings.TrimPrefix(strings.TrimPrefix(rest, "-"), " ")
		if d, ok := s.reg.Lookup(name); ok && d.LineParams() {
			// its text is after the colon, its params on - lines
			return c.named(name, d.Params, text)
		}
		return c.input(name, text)
	}
	if name, _, ok := strings.Cut(rest, "="); ok && indent > 0 && eval.ValidName(strings.TrimSpace(name)) {
		return c.constLine(rest) // name=value: a line of a def: block
	}
	if c.declaring() {
		return c.declaration(rest)
	}
	return c.line(rest)
}

// line completes an operation line: its name, or what follows the colon.
func (c completer) line(rest string) Completion {
	name, text, hasColon := strings.Cut(rest, ":")
	if !hasColon {
		return c.operations(rest)
	}
	return c.input(strings.TrimSpace(name), strings.TrimLeft(text, " "))
}

const constHint = `def: one name=value per line: a number (123, -1.5), "a string" in quotes ("{{def.a}}" puts a value in), true or false, $ENV_VAR, $@ (the arguments after -- on the command line), JSON, an expression such as def.a + 1, or an operation line that computes it, such as exec: date +%Y`

// constLine completes a line of a def: block, name=value. The value may be
// an operation line, which is completed like one in the chain.
func (c completer) constLine(text string) Completion {
	_, value, ok := strings.Cut(text, "=")
	value = strings.TrimLeft(value, " ")
	if !ok || value == "" || strings.ContainsAny(value[:1], "\"0123456789+-.$[{") {
		return Completion{Hint: constHint}
	}
	if _, _, isOp, _ := spec.OperationValue(value, 0); isOp {
		sub := c
		sub.inline = true // no keywords: a value is not a declaration
		out := sub.line(value)
		if out.Hint == "" || strings.Contains(out.Hint, "is not an operation") {
			out.Hint = constHint
		}
		return out
	}
	// an expression, or an operation's name being typed
	out := c.expression(value)
	if operationPrefix(value) {
		out.Prefix = value
		out.Candidates = append(out.Candidates, c.operationsOnly(value).Candidates...)
	}
	out.Hint = or(out.Hint, constHint)
	return out
}

// completer completes within one state of the document.
type completer struct {
	s       *Session
	doc     *spec.Document
	pending spec.Pending
	indent  int
	// inline is set for an operation line written after a colon, as a
	// constant's value or after peek:, not on a line of its own
	inline bool
}

// inDef reports whether a line at this indentation goes into the body of
// the operation declared last under the ops: that ends the document.
func (c completer) inDef() bool { return c.doc.EndsInDef != "" && c.indent > c.doc.DefIndent }

// declaring reports whether a line at this indentation declares an
// operation under the ops: that ends the document.
func (c completer) declaring() bool {
	return c.doc.EndsInOps && c.indent > 0 && (c.doc.DefIndent < 0 || c.indent <= c.doc.DefIndent)
}

const declHint = "name: param; ... declares an operation under ops:, called as ops.<name>; its body goes indented below it, where ctx holds only the params"

// declaration completes a line that declares an operation: nothing to
// complete, but a hint, and a warning if the name is taken.
func (c completer) declaration(text string) Completion {
	name, _, _ := strings.Cut(text, ":")
	name = strings.TrimSpace(name)
	if _, ok := c.s.reg.Lookup(name); ok {
		return Completion{Hint: fmt.Sprintf("%s is a builtin operation: an operation declared under ops: needs a name of its own", name)}
	}
	for _, o := range c.doc.Operations {
		if o.Name == name {
			return Completion{Hint: fmt.Sprintf("ops.%s is declared already, in line %d", name, o.Line)}
		}
	}
	return Completion{Hint: declHint}
}

// has reports whether the document has a keyword's line already.
func (c completer) has(keyword string) bool {
	for _, l := range c.s.lines {
		if strings.TrimRight(l, " ") == keyword+":" {
			return true
		}
	}
	return false
}

// operations completes an operation name being typed.
func (c completer) operations(prefix string) Completion {
	var out Completion
	out.Prefix = prefix
	add := func(value, desc, group string) {
		if strings.HasPrefix(value, prefix) {
			out.Candidates = append(out.Candidates, Candidate{Value: value, Description: desc, Group: group})
		}
	}
	parent := ""
	if !c.inline {
		parent = c.parent()
	}
	clauses := false
	for _, d := range c.s.reg.Defs() {
		clauses = clauses || d.Under == parent && parent != ""
	}
	for _, d := range c.s.reg.Defs() {
		if d.Under != parent && (clauses || d.Under != "") {
			continue // below switch only its clauses, and those only there
		}
		value := d.Name
		if d.Usage != "" {
			value += ": "
		}
		add(value, describe(d), d.Kind.String())
		if d.Name == prefix {
			out.Hint = usageHint(d)
		}
	}
	if clauses {
		return out
	}
	for _, o := range c.defs() {
		if c.inDef() && o.Name == c.doc.EndsInDef {
			continue // an op cannot call itself
		}
		about := ""
		if doc := engine.Doc(c.s.reg, o.Doc); doc != "" {
			about = " · " + doc
		}
		if len(o.Params) == 0 {
			add(spec.DefCall+o.Name, "declared op, no params"+about, GroupOps)
			continue
		}
		add(spec.DefCall+o.Name+": ", "declared op, "+engine.ParamList(engine.OpParams(&o))+about, GroupOps)
	}
	if c.indent == 0 && !c.inline {
		add(spec.KeywordConsts+":", "declare constants, one name=value per indented line", GroupKeywords)
		if !c.has(spec.KeywordIncludes) {
			add(spec.KeywordIncludes+":", "include the def: and ops: of other files, one - path per indented line", GroupKeywords)
		}
		if !c.has(spec.KeywordOperation) {
			add(spec.KeywordOperation+":", "declare operations, once: each indented below it as name: params, with its body below that; called as ops.<name>", GroupKeywords)
		}
	}
	return out
}

// input completes the text after "name:".
func (c completer) input(name, text string) Completion {
	switch name {
	case spec.KeywordConsts:
		return c.constLine(text)
	case spec.KeywordOperation:
		// ops: alone, or a declaration row under it in the editor
		return c.declaration(text)
	case spec.KeywordIncludes:
		return c.s.includePaths(text)
	}
	if called, ok := spec.CalledDef(name); ok {
		for _, o := range c.defs() {
			if o.Name == called {
				return c.named(spec.DefCall+o.Name, engine.OpParams(&o), text)
			}
		}
		return Completion{Hint: fmt.Sprintf("no op %s is declared: declare it under ops: as %s: params", called, called)}
	}
	d, ok := c.s.reg.Lookup(name)
	if !ok {
		return Completion{Hint: fmt.Sprintf("%q is not an operation", name)}
	}
	hint := usageHint(d)
	if d.Wraps {
		return c.wrapped(name, text)
	}
	switch d.Input {
	case op.Named:
		return c.named(name, d.Params, text)
	case op.Expression:
		if d.Usage == "" {
			return Completion{Hint: name + " takes no values"}
		}
		if name == "set" && !strings.Contains(text, "=") {
			// the target: a new name, or a known one to replace
			comp := c.setTarget(text)
			comp.Hint = or(comp.Hint, hint+": a new ctx name, or a known one to replace or extend with += or [<key>] ("+c.ctxSummary("ctx.")+"); it is read-only")
			return comp
		}
		comp := c.expression(text)
		comp.Hint = or(comp.Hint, hint+"; "+c.exprSyntax())
		return comp
	case op.Raw:
		if !d.Shell {
			return Completion{Hint: hint + "; the text as written, a value per line, or a ''' value for several lines"}
		}
		comp := c.shell(text)
		comp.Hint = hint + "; " + c.shellSyntax()
		return comp
	}
	if d.Usage == "" {
		return Completion{Hint: name + " takes no values"}
	}
	return Completion{Hint: hint + `; literal values, not expressions: "strings", numbers, true/false, JSON, separated by ; (compute values with map)`}
}

// wrapped completes what follows the colon of peek: an operation line,
// completed like one in the chain, or nothing, with the steps indented
// below it.
func (c completer) wrapped(name, text string) Completion {
	sub := c
	sub.inline = true // no keywords: the line is a step
	out := sub.line(text)
	if out.Hint == "" || strings.Contains(out.Hint, "is not an operation") {
		out.Hint = fmt.Sprintf("%s: <operation line>, run per item for its effects, such as %s: exec: mkdir -p out; or nothing after the colon, and the steps indented below it", name, name)
	}
	return out
}

// expression completes the names of an expression: it, ctx and defs, the
// ctx names known at this point and the constants.
func (c completer) expression(text string) Completion {
	if m := constRef.FindStringSubmatch(text); m != nil && !inString(text) {
		return c.constants("$"+m[1], m[1])
	}
	if m := defsMember.FindStringSubmatch(text); m != nil {
		return c.constants(m[1], m[1])
	}
	if m := ctxMember.FindStringSubmatch(text); m != nil {
		return c.ctxNames(m[1])
	}
	m := identifier.FindStringSubmatch(text)
	if m == nil {
		return Completion{}
	}
	out := Completion{Prefix: m[1], Candidates: c.paramNames("", m[1])}
	for _, cand := range []Candidate{
		{Value: eval.It, Description: "the item", Group: GroupContext},
		{Value: eval.Ctx + ".", Description: "the item's context", Group: GroupContext},
		{Value: eval.Defs + ".", Description: "the constants, read-only", Group: GroupContext},
	} {
		if strings.HasPrefix(cand.Value, m[1]) {
			out.Candidates = append(out.Candidates, cand)
		}
	}
	return out
}

// setTarget completes the ctx.<name> that set assigns to.
func (c completer) setTarget(text string) Completion {
	if m := ctxMember.FindStringSubmatch(text); m != nil {
		return c.ctxNames(m[1])
	}
	prefix := strings.TrimSpace(text)
	if strings.HasPrefix(eval.Ctx+".", prefix) {
		return Completion{Prefix: prefix, Candidates: []Candidate{{Value: eval.Ctx + ".", Description: "the chain's context", Group: GroupContext}}}
	}
	return Completion{}
}

// shell completes a shell line: $variables (it and the ctx names), command
// names in command position, and paths.
func (c completer) shell(text string) Completion {
	// in a ''' value, only its last line is being typed
	if i := strings.LastIndex(text, "\n"); i >= 0 {
		text = text[i+1:]
	} else {
		text = strings.TrimPrefix(text, `'''`)
	}
	if m := shellVar.FindStringSubmatch(text); m != nil {
		out := Completion{Prefix: m[1]}
		if strings.HasPrefix(eval.It, m[1]) {
			out.Candidates = append(out.Candidates, Candidate{Value: eval.It, Description: "the item", Group: GroupContext})
		}
		out.Candidates = append(out.Candidates, c.paramNames("", m[1])...)
		for _, n := range c.visible() {
			if name := eval.ShellCtx + n.name; strings.HasPrefix(name, m[1]) {
				out.Candidates = append(out.Candidates, Candidate{Value: name, Description: "ctx." + n.name + " (" + n.from + ")", Group: GroupContext})
			}
		}
		for _, k := range c.consts() {
			if name := eval.ShellDefs + k.Name; strings.HasPrefix(name, m[1]) {
				out.Candidates = append(out.Candidates, Candidate{Value: name, Description: "= " + k.Value + " (def, " + spec.At(k.File, k.Line) + ")", Group: GroupDefs})
			}
		}
		out.Shell = true
		return out
	}
	word, command := shellWord(text)
	out := Completion{Prefix: word, Shell: true}
	switch {
	case strings.ContainsAny(word, "$`"):
		// expanded by the shell: nothing to complete
	case command && !strings.Contains(word, "/"):
		out.Candidates = c.s.shellCommands(word)
	default:
		out.Candidates = c.s.shellPaths(word, command)
	}
	return out
}

func (c completer) ctxNames(prefix string) Completion {
	out := Completion{Prefix: prefix}
	for _, n := range c.visible() {
		if strings.HasPrefix(n.name, prefix) {
			out.Candidates = append(out.Candidates, Candidate{Value: n.name, Description: n.from, Group: GroupContext})
		}
	}
	return out
}

// constants completes the constants declared under def: anywhere in the
// document, which every chain and def reads as def.<name>. replace is the
// text a candidate replaces: $<name> becomes def.<name>, and after
// def. the name is completed.
func (c completer) constants(replace, prefix string) Completion {
	out := Completion{Prefix: replace}
	whole := strings.HasPrefix(replace, "$")
	for _, k := range c.consts() {
		if !strings.HasPrefix(k.Name, prefix) {
			continue
		}
		value := k.Name
		if whole {
			value = eval.Defs + "." + k.Name
		}
		out.Candidates = append(out.Candidates, Candidate{Value: value, Description: "= " + k.Value + " (def, " + spec.At(k.File, k.Line) + ")", Group: GroupDefs})
	}
	if len(c.consts()) == 0 {
		out.Hint = "no constants yet: declare them under def: (F4 shows them)"
	}
	return out
}

// defs returns the defs of the whole document, also those declared below
// the point; if it does not parse, those above.
func (c completer) defs() []spec.Operation {
	if doc, pending, err := spec.ParseDraft(c.s.Text()); err == nil {
		return append(c.s.resolved(doc).Operations, pending.Defs...)
	}
	return append(c.s.resolved(c.doc).Operations, c.pending.Defs...)
}

// consts returns the constants of the whole document, also those declared
// below the point; if it does not parse, those above.
func (c completer) consts() []spec.Const {
	if doc, _, err := spec.ParseDraft(c.s.Text()); err == nil {
		return c.s.resolved(doc).Consts
	}
	return c.s.resolved(c.doc).Consts
}

func (c completer) exprSyntax() string {
	return "an expression: `it` is the item, `ctx.<name>` its context (" + c.ctxSummary("ctx.") + "), `def.<name>` a constant ($ lists them)" + c.paramSummary("")
}

// paramSummary names the params a body reads and the names sidechains
// bound, as prefix + name; "" if there are none.
func (c completer) paramSummary(prefix string) string {
	out := ""
	if params := c.params(); len(params) > 0 {
		for i, p := range params {
			params[i] = prefix + p
		}
		out = ", params by name: " + strings.Join(params, ", ")
	}
	if side := c.sideNames(); len(side) > 0 {
		names := make([]string, len(side))
		for i, n := range side {
			names[i] = prefix + n.name
		}
		out += ", sidechain names: " + strings.Join(names, ", ")
	}
	return out
}

// inString reports whether the end of an expression is inside a string
// literal.
func inString(text string) bool {
	var quote rune
	escaped := false
	for _, r := range text {
		switch {
		case escaped:
			escaped = false
		case quote != 0 && r == '\\':
			escaped = true
		case quote != 0 && r == quote:
			quote = 0
		case quote == 0 && (r == '"' || r == '\'' || r == '`'):
			quote = r
		}
	}
	return quote != 0
}

// or returns hint, or else alt.
func or(hint, alt string) string {
	if hint != "" {
		return hint
	}
	return alt
}

func (c completer) shellSyntax() string {
	return "a shell line, not split: $it is the item, $" + eval.ShellIt + "<field> a field of a map item, $" + eval.ShellCtx + "<name> a ctx value (" + c.ctxSummary("$"+eval.ShellCtx) + "), $" + eval.ShellDefs + "<name> a constant" + c.paramSummary("$")
}

func (c completer) ctxSummary(prefix string) string {
	names := c.visible()
	if len(names) == 0 {
		return "ctx is empty here"
	}
	parts := make([]string, len(names))
	for i, n := range names {
		parts[i] = prefix + n.name
	}
	return "known: " + strings.Join(parts, ", ")
}

// ctxName is a name in ctx and where it comes from.
type ctxName struct{ name, from string }

// params returns the params a new line at the completer's indentation
// reads by name: those of the declared operation whose body it goes into.
func (c completer) params() []string {
	if !c.inDef() {
		return nil
	}
	params, _ := c.defBody(c.doc.EndsInDef)
	return params
}

// paramNames completes the params, as replace + name.
func (c completer) paramNames(replace, prefix string) []Candidate {
	var out []Candidate
	for _, p := range c.params() {
		if strings.HasPrefix(p, prefix) {
			out = append(out, Candidate{Value: replace + p, Description: "param of " + c.doc.EndsInDef + ", read-only", Group: GroupParams})
		}
	}
	for _, n := range c.sideNames() {
		if strings.HasPrefix(n.name, prefix) {
			out = append(out, Candidate{Value: replace + n.name, Description: n.from, Group: GroupContext})
		}
	}
	return out
}

// sideNames returns the names sidechains bind that a new line at the
// completer's indentation can read: those before it in its chain and the
// chains around it, and inside a sidechain its own. An aggregate step ends
// the names of its level; a declared operation's body sees none.
func (c completer) sideNames() []ctxName {
	var outer []ctxName
	steps := c.doc.Steps
	if c.inDef() {
		_, steps = c.defBody(c.doc.EndsInDef)
	}
	for len(steps) > 0 {
		var level []ctxName
		for _, st := range steps {
			d, ok := c.s.reg.Lookup(st.Op)
			switch {
			case !ok:
			case d.Kind == op.Aggregate:
				level = nil
			case d.Binds && eval.CheckParam(st.Inline) == nil:
				level = append(level, ctxName{st.Inline, fmt.Sprintf("sidechain, line %d", st.Line)})
			}
		}
		outer = append(outer, level...)
		last := steps[len(steps)-1]
		if c.indent <= last.Indent {
			break
		}
		steps = last.Children
	}
	return unique(outer)
}

// sameLevel returns st and, for an operation with clauses such as switch,
// the steps of its clauses, which go on with the level it is in.
func (c completer) sameLevel(st spec.Step) []spec.Step {
	out := []spec.Step{st}
	for _, cl := range st.Children {
		if d, ok := c.s.reg.Lookup(cl.Op); ok && d.Under == st.Op {
			for _, b := range cl.Children {
				out = append(out, c.sameLevel(b)...)
			}
		}
	}
	return out
}

// parent returns the operation of the step that a new line at the
// completer's indentation goes below, or "" at the top of a chain or body.
func (c completer) parent() string {
	steps := c.doc.Steps
	if c.inDef() {
		_, steps = c.defBody(c.doc.EndsInDef)
	}
	parent := ""
	for len(steps) > 0 {
		last := steps[len(steps)-1]
		if c.indent <= last.Indent {
			break
		}
		parent, steps = last.Op, last.Children
	}
	return parent
}

// visible returns the ctx names a new line at the completer's indentation
// can rely on: the `set` names of the steps before it in its chain and the
// chains around it. Inside a def, only its own sets: its ctx starts empty.
func (c completer) visible() []ctxName {
	var names []ctxName
	steps := c.doc.Steps
	if c.inDef() {
		_, steps = c.defBody(c.doc.EndsInDef)
	}
	for len(steps) > 0 {
		for _, st := range steps {
			for _, st := range c.sameLevel(st) {
				if st.Op != "set" {
					continue
				}
				for _, n := range setNames(st) {
					names = append(names, ctxName{n, fmt.Sprintf("set, line %d", st.Line)})
				}
			}
		}
		last := steps[len(steps)-1]
		if c.indent <= last.Indent {
			break
		}
		steps = last.Children
	}
	return unique(names)
}

func (c completer) defBody(name string) ([]string, []spec.Step) {
	for _, o := range c.doc.Operations {
		if o.Name == name {
			return o.Params, o.Steps
		}
	}
	for _, o := range c.pending.Defs {
		if o.Name == name {
			return o.Params, nil
		}
	}
	return nil, nil
}

// textBefore is the document above the point.
func (s *Session) textBefore() string {
	if s.point == 0 {
		return ""
	}
	return strings.Join(s.lines[:s.point], "\n") + "\n"
}

// ValueLines says why the operation name, used at the point, takes no
// values on `- ` lines, or is nil if it does: def: and ops: do, a call of a declared op
// does if the op has params, a builtin if its arity allows it. A name
// not known there is not refused: checking the document tells.
func (s *Session) ValueLines(name string) error {
	switch name {
	case spec.KeywordConsts, spec.KeywordOperation, spec.KeywordIncludes:
		return nil
	}
	if called, ok := spec.CalledDef(name); ok {
		if doc, _, err := spec.ParseDraft(s.Text()); err == nil {
			for _, o := range doc.Operations {
				if o.Name == called && len(o.Params) == 0 {
					return fmt.Errorf("%s takes no values: op %s has no params", name, called)
				}
			}
		}
		return nil
	}
	if d, ok := s.reg.Lookup(name); ok {
		if err := d.ValueLinesError(); err != nil {
			return fmt.Errorf("%s %w", name, err)
		}
	}
	return nil
}

// lastOperation returns the operation of the last line above the point that
// is one.
func (s *Session) lastOperation() (string, bool) {
	for i := s.point - 1; i >= 0; i-- {
		t := strings.TrimSpace(s.lines[i])
		if t == "" || strings.HasPrefix(t, "#") || strings.HasPrefix(t, "-") || t == `'''` {
			continue
		}
		name, _, _ := strings.Cut(t, ":")
		if spec.ValidOperation(strings.TrimSpace(name)) {
			return lineOperation(s.reg, t), true
		}
	}
	return "", false
}

// LineOperation returns the operation that the `- ` lines below an
// operation line belong to: its own, or for peek: <operation line>, that
// line's.
func (s *Session) LineOperation(line string) string { return lineOperation(s.reg, line) }

func lineOperation(reg *op.Registry, line string) string {
	name, rest, _ := strings.Cut(strings.TrimSpace(line), ":")
	name = strings.TrimSpace(name)
	if d, ok := reg.Lookup(name); ok && d.Wraps {
		if _, _, isOp, _ := spec.OperationValue(rest, 0); isOp {
			return lineOperation(reg, rest)
		}
	}
	return name
}

func setNames(st spec.Step) []string {
	all := st.Values
	if st.Inline != "" {
		all = append([]string{st.Inline}, all...)
	}
	var out []string
	for _, v := range all {
		if a, err := eval.ParseAssignment(v); err == nil {
			out = append(out, a.Name)
		}
	}
	return out
}

func unique(names []ctxName) []ctxName {
	seen := map[string]bool{}
	out := names[:0]
	for _, n := range names {
		if !seen[n.name] {
			seen[n.name] = true
			out = append(out, n)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].name < out[j].name })
	return out
}

func usageHint(d op.Def) string {
	if d.Usage == "" {
		return d.Name
	}
	return d.Name + ": " + d.Usage
}

func describe(d op.Def) string {
	var tags []string
	if d.ShortCircuit {
		tags = append(tags, "short-circuit")
	}
	if d.Effects {
		tags = append(tags, "effects")
	}
	if len(tags) == 0 {
		return d.Doc
	}
	return d.Doc + " [" + strings.Join(tags, ", ") + "]"
}

// width is the width of the indentation of line; a tab counts as 4.
func width(line string) int {
	w := 0
	for _, r := range line {
		switch r {
		case ' ':
			w++
		case '\t':
			w += 4
		default:
			return w
		}
	}
	return w
}
