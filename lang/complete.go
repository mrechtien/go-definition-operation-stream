package lang

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/mrechtien/fluent-shell-commands/eval"
	"github.com/mrechtien/fluent-shell-commands/op"
	"github.com/mrechtien/fluent-shell-commands/spec"
)

// Completion is what can be offered for the text before the cursor.
//
// Candidates are offered only where the language knows the choices:
// operator names, and the ctx names known at that point. Values and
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
	// ": " after an operator that takes input.
	Value       string
	Description string
	Group       string
}

// Groups of candidates. Operators are grouped by their kind (initiating,
// intermediate, terminal).
const (
	GroupDefs     = "defs"
	GroupOps      = "ops"
	GroupKeywords = "keywords"
	GroupContext  = "ctx"
)

var (
	ctxMember  = regexp.MustCompile(`\bctx\??\.([A-Za-z_][A-Za-z0-9_]*)?$`)
	defsMember = regexp.MustCompile(`\bdefs\??\.([A-Za-z_][A-Za-z0-9_]*)?$`)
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
	if pending.Block > 0 {
		return Completion{Hint: `inside a ''' value, which is text as written; end it with '''`}
	}
	indent := width(before)
	rest := strings.TrimLeft(before, " \t")
	c := completer{s: s, doc: doc, pending: pending, indent: indent}

	switch {
	case strings.HasPrefix(rest, "#"):
		return Completion{}
	case rest == "-" || strings.HasPrefix(rest, "- "):
		// a value line belongs to the operator above
		name, ok := s.lastOperator()
		if !ok {
			return Completion{Hint: "a value line needs an operator above it"}
		}
		return c.input(name, strings.TrimPrefix(strings.TrimPrefix(rest, "-"), " "))
	}
	name, text, hasColon := strings.Cut(rest, ":")
	if !hasColon {
		return c.operators(rest)
	}
	return c.input(strings.TrimSpace(name), strings.TrimLeft(text, " "))
}

// completer completes within one state of the document.
type completer struct {
	s       *Session
	doc     *spec.Document
	pending spec.Pending
	indent  int
}

// inDef reports whether a line at this indentation goes into the body of
// the def that ends the document.
func (c completer) inDef() bool { return c.doc.EndsInDef != "" && c.indent > 0 }

// operators completes an operator name being typed.
func (c completer) operators(prefix string) Completion {
	var out Completion
	out.Prefix = prefix
	add := func(value, desc, group string) {
		if strings.HasPrefix(value, prefix) {
			out.Candidates = append(out.Candidates, Candidate{Value: value, Description: desc, Group: group})
		}
	}
	for _, d := range c.s.reg.Defs() {
		value := d.Name
		if d.Usage != "" {
			value += ": "
		}
		add(value, describe(d), d.Kind.String())
		if d.Name == prefix {
			out.Hint = usageHint(d)
		}
	}
	for _, o := range c.defs() {
		if c.inDef() && o.Name == c.doc.EndsInDef {
			continue // an op cannot call itself
		}
		if len(o.Params) == 0 {
			add(spec.DefCall+o.Name, "declared op, no params", GroupOps)
			continue
		}
		add(spec.DefCall+o.Name+": ", "declared op, params: "+strings.Join(o.Params, ", "), GroupOps)
	}
	if c.indent == 0 {
		add(spec.KeywordConsts+":", "declare constants, one name=value per indented line", GroupKeywords)
		add(spec.KeywordOperator+": ", "declare an operator: ops: name; param; ... with its operators indented below, called as ops.<name>", GroupKeywords)
	}
	return out
}

// input completes the text after "name:".
func (c completer) input(name, text string) Completion {
	switch name {
	case spec.KeywordConsts:
		return Completion{Hint: `defs: one name=value per indented line; a value is a "string", a number or $ENV_VAR`}
	case spec.KeywordOperator:
		return Completion{Hint: "ops: name; param; ... then the operators of its body indented below; inside, ctx holds only the params; called as ops.<name>"}
	}
	if called, ok := spec.CalledDef(name); ok {
		for _, o := range c.defs() {
			if o.Name == called {
				return c.call(o, text)
			}
		}
		return Completion{Hint: fmt.Sprintf("no op %s is declared: ops: %s; params", called, called)}
	}
	d, ok := c.s.reg.Lookup(name)
	if !ok {
		return Completion{Hint: fmt.Sprintf("%q is not an operator", name)}
	}
	hint := usageHint(d)
	switch d.Input {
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

// call completes the `param = expression` values of a def call.
func (c completer) call(o spec.Operator, text string) Completion {
	hint := fmt.Sprintf("%s%s: <param> = <expr>, one per value line (params: %s)", spec.DefCall, o.Name, strings.Join(o.Params, ", "))
	param, expr, ok := strings.Cut(text, "=")
	if !ok {
		var out Completion
		out.Prefix = strings.TrimSpace(param)
		for _, p := range o.Params {
			if strings.HasPrefix(p, out.Prefix) {
				out.Candidates = append(out.Candidates, Candidate{Value: p + " = ", Description: "param of " + o.Name, Group: GroupContext})
			}
		}
		out.Hint = hint
		return out
	}
	comp := c.expression(expr)
	comp.Hint = or(comp.Hint, hint+"; "+c.exprSyntax())
	return comp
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
	out := Completion{Prefix: m[1]}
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
		out := c.ctxNames(m[1])
		if strings.HasPrefix(eval.It, m[1]) {
			out.Candidates = append([]Candidate{{Value: eval.It, Description: "the item", Group: GroupContext}}, out.Candidates...)
		}
		for _, k := range c.consts() {
			if name := eval.ShellDefs + k.Name; strings.HasPrefix(name, m[1]) {
				out.Candidates = append(out.Candidates, Candidate{Value: name, Description: "= " + k.Value + " (defs, line " + fmt.Sprint(k.Line) + ")", Group: GroupDefs})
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

// constants completes the constants declared under defs: anywhere in the
// document, which every chain and def reads as defs.<name>. replace is the
// text a candidate replaces: $<name> becomes defs.<name>, and after
// defs. the name is completed.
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
		out.Candidates = append(out.Candidates, Candidate{Value: value, Description: "= " + k.Value + " (defs, line " + fmt.Sprint(k.Line) + ")", Group: GroupDefs})
	}
	if len(c.consts()) == 0 {
		out.Hint = "no constants yet: declare them under defs: (F3 shows the defs)"
	}
	return out
}

// defs returns the defs of the whole document, also those declared below
// the point; if it does not parse, those above.
func (c completer) defs() []spec.Operator {
	if doc, pending, err := spec.ParseDraft(c.s.Text()); err == nil {
		return append(doc.Operators, pending.Defs...)
	}
	return append(c.doc.Operators, c.pending.Defs...)
}

// consts returns the constants of the whole document, also those declared
// below the point; if it does not parse, those above.
func (c completer) consts() []spec.Const {
	if doc, _, err := spec.ParseDraft(c.s.Text()); err == nil {
		return doc.Consts
	}
	return c.doc.Consts
}

func (c completer) exprSyntax() string {
	return "an expression: `it` is the item, `ctx.<name>` its context (" + c.ctxSummary("ctx.") + "), `defs.<name>` a constant ($ lists them)"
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
	return "a shell line, not split: $it is the item, $<name> a ctx value (" + c.ctxSummary("$") + "), $" + eval.ShellDefs + "<name> a constant"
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

// visible returns the ctx names a new line at the completer's indentation
// can rely on: the `set` names of the steps before it in its chain and the
// chains around it. Inside a def, only its params and sets.
func (c completer) visible() []ctxName {
	var names []ctxName
	steps := c.doc.Steps
	if c.inDef() {
		var params []string
		params, steps = c.defBody(c.doc.EndsInDef)
		for _, p := range params {
			names = append(names, ctxName{p, "param"})
		}
	}
	for len(steps) > 0 {
		for _, st := range steps {
			if st.Op != "set" {
				continue
			}
			for _, n := range setNames(st) {
				names = append(names, ctxName{n, fmt.Sprintf("set, line %d", st.Line)})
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
	for _, o := range c.doc.Operators {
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

// ValueLines says why the operator name, used at the point, takes no
// values on `- ` lines, or is nil if it does: defs: and ops: do, a call of a declared op
// does if the op has params, a builtin if its arity allows it. A name
// not known there is not refused: checking the document tells.
func (s *Session) ValueLines(name string) error {
	switch name {
	case spec.KeywordConsts, spec.KeywordOperator:
		return nil
	}
	if called, ok := spec.CalledDef(name); ok {
		if doc, _, err := spec.ParseDraft(s.Text()); err == nil {
			for _, o := range doc.Operators {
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

// lastOperator returns the operator of the last line above the point that
// is one.
func (s *Session) lastOperator() (string, bool) {
	for i := s.point - 1; i >= 0; i-- {
		t := strings.TrimSpace(s.lines[i])
		if t == "" || strings.HasPrefix(t, "#") || strings.HasPrefix(t, "-") || t == `'''` {
			continue
		}
		name, _, _ := strings.Cut(t, ":")
		name = strings.TrimSpace(name)
		if spec.ValidOperator(name) {
			return name, true
		}
	}
	return "", false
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
