// Package lang offers language services for building a chain interactively:
// validating a document line by line, previewing the items it produces and
// completing what is being typed. It holds no terminal or UI code, so any
// front end (the REPL, shell completion, an editor) can use it.
package lang

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"strings"
	"sync"

	"github.com/mrechtien/go-defops/engine"
	"github.com/mrechtien/go-defops/eval"
	"github.com/mrechtien/go-defops/op"
	"github.com/mrechtien/go-defops/spec"
	"github.com/mrechtien/go-defops/stream"
)

// Policy decides whether previews may run steps with effects (op.Def.Effects).
type Policy int

const (
	// Ask runs a step with effects only after Approve.
	Ask Policy = iota
	// Allow runs every step.
	Allow
	// Deny never runs a step with effects; previews stop before it.
	Deny
)

func (p Policy) String() string {
	switch p {
	case Ask:
		return "ask"
	case Allow:
		return "on"
	case Deny:
		return "off"
	}
	return fmt.Sprintf("policy(%d)", int(p))
}

// DefaultSampleSize is how many items a preview shows.
const DefaultSampleSize = 5

// Session is a document being written line by line.
type Session struct {
	reg *op.Registry
	env op.Env

	lines []string
	point int     // where Add inserts, see Point
	undo  []state // earlier versions, for Undo
	redo  []state // versions Undo took back, for Redo

	// Effects decides whether previews run steps with effects.
	Effects Policy
	// SampleSize is how many items a preview collects.
	SampleSize int
	// Path is the file the document is kept in, if any: it is not offered
	// as a file to include.
	Path string
	// Values are what previews and runs give constants, by name, written
	// as on the command line (name=value): a value for each required one,
	// or another for one that has its own. They belong to the session and
	// are never written to the document.
	Values map[string]string

	mu       sync.Mutex               // guards approved and memo: previews may run in the background
	approved map[string]bool          // steps with effects the user allowed
	memo     map[string][]stream.Item // their results, per step and input
	commands []string                 // the executables on $PATH, for completion
}

// NewSession starts an empty document.
//
// A session never asks: its prompts take their defaults (op.PromptPreview).
// Nor does it read stdin, which belongs to the terminal or to the lines of
// a piped document: the stdin operation says that nothing is piped in.
func NewSession(reg *op.Registry, env op.Env) *Session {
	env.Prompts, env.Ask, env.Stdin = op.PromptPreview, nil, nil
	return &Session{
		reg:        reg,
		env:        env,
		SampleSize: DefaultSampleSize,
		approved:   map[string]bool{},
		memo:       map[string][]stream.Item{},
	}
}

// Text returns the document written so far.
func (s *Session) Text() string {
	if len(s.lines) == 0 {
		return ""
	}
	return strings.Join(s.lines, "\n") + "\n"
}

// Lines returns the document's lines.
func (s *Session) Lines() []string { return append([]string(nil), s.lines...) }

// Reset empties the document; the undo history, approvals and cached
// results are dropped too.
func (s *Session) Reset() {
	s.lines, s.point, s.undo, s.redo = nil, 0, nil, nil
	s.mu.Lock()
	defer s.mu.Unlock()
	s.approved = map[string]bool{}
	s.memo = map[string][]stream.Item{}
}

// Load replaces the document with text, which must be valid (it may be a
// draft).
func (s *Session) Load(text string) error {
	if _, _, err := s.check(text); err != nil {
		return err
	}
	s.Reset()
	if text = strings.TrimRight(text, "\n"); text != "" {
		s.lines = strings.Split(text, "\n")
	}
	s.point = len(s.lines)
	return nil
}

// Pending reports what the document still lacks.
func (s *Session) Pending() spec.Pending {
	_, pending, _ := spec.ParseDraft(s.Text())
	return pending
}

// check parses a draft and compiles everything that is complete.
//
// A document that reads constants or calls defs it does not declare, or
// leaves out a required param, is accepted, so that a rename or a call
// can be finished in later edits: Problems reports them.
func (s *Session) check(text string) (*spec.Document, spec.Pending, error) {
	doc, pending, err := spec.ParseDraft(text)
	if err != nil || pending.Block > 0 {
		// lines inside an open block are content: nothing to compile yet
		return doc, pending, err
	}
	// an operation declared without a body yet is not compiled: its name is
	// checked here, so it cannot take a builtin's
	for _, d := range pending.Defs {
		if _, clash := s.reg.Lookup(d.Name); clash {
			return doc, pending, fmt.Errorf("line %d: ops: %s has the name of a builtin operation", d.Line, d.Name)
		}
	}
	_, err = engine.New(s.reg, s.env).Compile(doc)
	if _, broken := errors.AsType[*spec.IncludeError](err); broken {
		// an include that cannot be read is reported, not refused, so a
		// file whose library moved can still be opened and fixed; the
		// rest is checked without it
		alone := *doc
		alone.Includes = nil
		_, err = engine.New(s.reg, s.env).Compile(&alone)
	}
	if _, undeclared := errors.AsType[*engine.UndeclaredError](err); undeclared {
		err = nil
	}
	if _, incomplete := errors.AsType[*engine.IncompleteError](err); incomplete {
		err = nil // the - lines below may still give it
	}
	return doc, pending, err
}

// Includes returns the files the document includes, with what each
// declares, or why they cannot be included.
func (s *Session) Includes() ([]spec.Included, error) {
	doc, _, err := spec.ParseDraft(s.Text())
	if err != nil {
		return nil, nil
	}
	doc, err = spec.Resolve(doc, s.env.Dir, os.ReadFile)
	if err != nil {
		return nil, err
	}
	return doc.Included, nil
}

// resolved is doc with what it includes, or doc itself if that fails.
func (s *Session) resolved(doc *spec.Document) *spec.Document {
	if r, err := spec.Resolve(doc, s.env.Dir, os.ReadFile); err == nil {
		return r
	}
	return doc
}

// Problems reports what the document uses but does not declare: constants
// (def.<name>) and declared operations (ops.<name>). Edits are accepted with them, but
// the document does not run until they are fixed.
func (s *Session) Problems() error {
	doc, pending, err := spec.ParseDraft(s.Text())
	if err != nil || pending.Block > 0 {
		return nil
	}
	_, err = engine.New(s.reg, s.env).Compile(doc)
	if inc, broken := errors.AsType[*spec.IncludeError](err); broken {
		return inc
	}
	if u, undeclared := errors.AsType[*engine.UndeclaredError](err); undeclared {
		return u
	}
	if m, incomplete := errors.AsType[*engine.IncompleteError](err); incomplete {
		return m
	}
	return nil
}

// Notes returns what the document's steps may not mean, by line index
// from 0, such as a sidechain that may give several values per item; none
// while the document does not compile.
func (s *Session) Notes() map[int]string {
	out := map[int]string{}
	doc, pending, err := spec.ParseDraft(s.Text())
	if err != nil || pending.Block > 0 {
		return out
	}
	p, err := engine.New(s.reg, s.env).Compile(doc)
	if err != nil {
		return out
	}
	for _, n := range p.Notes {
		if n.File == "" {
			out[n.Line-1] = n.Text
		}
	}
	return out
}

// Invalid returns the lines of the document that Problems reports, by
// index from 0, with what is wrong: a step a draft may still fix, or a
// constant or operation it uses but does not declare.
func (s *Session) Invalid() map[int]string { return InvalidLines(s.Problems()) }

// InvalidLines returns the lines of the document that err, from Problems,
// reports, by index from 0, with what is wrong.
func InvalidLines(err error) map[int]string {
	out := map[int]string{}
	if inc, ok := errors.AsType[*engine.IncompleteError](err); ok {
		for _, st := range inc.Steps {
			if st.File == "" {
				out[st.Line-1] = st.Op + ": " + st.Err.Error()
			}
		}
	}
	if u, ok := errors.AsType[*engine.UndeclaredError](err); ok {
		for _, r := range u.Refs {
			if r.File == "" {
				what := "is not declared"
				if r.Below {
					what = "is declared below it"
				}
				out[r.Line-1] = r.String() + " " + what
			}
		}
	}
	return out
}

// Run returns the complete document's output, running every step for real:
// no preview policy, no cached results.
func (s *Session) Run() (stream.Stream, error) { return s.RunTo(s.env.Stdout, s.env.Stderr) }

// RunTo is Run with what the chain prints going to stdout, and what its
// commands write to stderr to stderr.
func (s *Session) RunTo(stdout, stderr io.Writer) (stream.Stream, error) {
	doc, err := spec.Parse(s.Text())
	if err != nil {
		return nil, err
	}
	env := s.env
	env.Stdout, env.Stderr = stdout, stderr
	p, err := engine.New(s.reg, env).Compile(doc)
	if err != nil {
		return nil, err
	}
	values, err := overrides(p, s.Values)
	if err != nil {
		return nil, err
	}
	return p.Stream(values)
}

// SetValue gives the constant name the value text in previews and runs,
// written as on the command line, name=text. Only the session keeps it.
func (s *Session) SetValue(name, text string) error {
	if err := eval.CheckName(name); err != nil {
		return err
	}
	if s.Values == nil {
		s.Values = map[string]string{}
	}
	s.Values[name] = text
	return nil
}

// ClearValue takes away the value SetValue gave the constant name.
func (s *Session) ClearValue(name string) { delete(s.Values, name) }

// overrides reads the session's values for p, leaving out those of
// constants it does not declare (any more).
func overrides(p *engine.Program, values map[string]string) (map[string]any, error) {
	out := map[string]any{}
	for name, text := range values {
		if !p.Declared(name) {
			continue
		}
		v, err := p.Override(name, text)
		if err != nil {
			return nil, err
		}
		out[name] = v
	}
	return out, nil
}

// Preview is a sample of what the document produces.
type Preview struct {
	Items []stream.Item
	// Printed is what the chain printed while producing the items shown,
	// and Stderr what its commands wrote to stderr.
	Printed, Stderr string
	// Ctx holds, per item, the top-level ctx values as they were when the
	// item came out.
	Ctx []map[string]any
	// Consts are the document's constants in their order, and Defs their
	// values, once worked out.
	Consts []spec.Const
	Defs   map[string]any
	// More is set when the document produces more than the sample.
	More bool
	// Blocked is the step with effects the preview stopped before, if any.
	Blocked *BlockedError
	// Repeats is how often repeatIf ran the chain again; the preview shows
	// the last run.
	Repeats int
}

// BlockedError reports a step with effects that the policy did not allow.
type BlockedError struct {
	Line int
	Op   string
	Text string // the step as written
	key  string
}

func (e *BlockedError) Error() string {
	return fmt.Sprintf("line %d: %s has effects and is not allowed in previews", e.Line, e.Op)
}

// Approve allows the blocked step to run in previews from now on.
func (s *Session) Approve(b *BlockedError) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.approved[b.key] = true
}

// Preview runs the document on a sample. Nothing is previewed while the
// document has no steps or a block is open.
func (s *Session) Preview(ctx context.Context) (Preview, error) {
	return s.Previewer()(ctx)
}

// Previewer returns the preview of the document as it is now, with the
// current policy and sample size, to run later. It may run on another
// goroutine while the session changes.
func (s *Session) Previewer() func(context.Context) (Preview, error) {
	text, policy, n, values := s.Text(), s.Effects, s.SampleSize, maps.Clone(s.Values)
	return func(ctx context.Context) (Preview, error) { return s.preview(ctx, text, policy, n, values) }
}

func (s *Session) preview(ctx context.Context, text string, policy Policy, n int, values map[string]string) (Preview, error) {
	doc, pending, err := spec.ParseDraft(text)
	if err != nil || pending.Block > 0 || (len(doc.Steps) == 0 && len(doc.Consts) == 0) {
		return Preview{}, err
	}
	// What the chain prints is held back, so it can be cut to the items
	// the preview shows: one more item is pulled only to tell whether more
	// follow.
	var printed, stderr bytes.Buffer
	env := s.env
	env.Stdout, env.Stderr = &printed, &stderr
	repeating := false // in a run after a repeat, commands run again
	p, err := engine.New(s.reg, env).WithHook(s.gate(policy, func() bool { return repeating })).Compile(doc)
	if err != nil {
		return Preview{}, err
	}
	given, err := overrides(p, values)
	if err != nil {
		return Preview{Consts: doc.Consts}, err
	}
	if len(doc.Steps) == 0 {
		// no chain yet: only the constants
		defs, err := p.Defs(ctx, given)
		var blocked *BlockedError
		if errors.As(err, &blocked) {
			return Preview{Blocked: blocked, Consts: doc.Consts}, nil
		}
		return Preview{Consts: doc.Consts, Defs: defs}, err
	}
	if n <= 0 {
		n = DefaultSampleSize
	}
	var pv Preview
	var c *eval.Context
	cut := -1
	// a repeat (repeatIf) starts the sample over: it shows the last run
	// the constants are worked out first, as each run starts: a command
	// of theirs passes the same gate as the chain's
	out := p.Runs(given, func(run int, defs map[string]any) *eval.Context {
		c = eval.NewContext(nil)
		pv, cut, repeating = Preview{Repeats: run, Consts: doc.Consts, Defs: defs}, -1, run > 0
		printed.Reset()
		stderr.Reset()
		return c
	})
	err = out(ctx, func(it stream.Item) bool {
		if len(pv.Items) == n {
			pv.More = true
			return false
		}
		pv.Items = append(pv.Items, it)
		pv.Ctx = append(pv.Ctx, c.Map())
		if len(pv.Items) == n {
			cut = printed.Len()
		}
		return true
	})
	shown := printed.Bytes()
	if pv.More {
		shown = shown[:cut]
	}
	pv.Printed, pv.Stderr = string(shown), stderr.String()
	var blocked *BlockedError
	if errors.As(err, &blocked) {
		return Preview{Blocked: blocked, Printed: pv.Printed, Stderr: pv.Stderr, Repeats: pv.Repeats, Consts: doc.Consts, Defs: pv.Defs}, nil
	}
	if err != nil {
		return Preview{Consts: doc.Consts}, err
	}
	return pv, nil
}

// gate wraps steps with effects: they run only if the policy allows, and
// their results are cached per input, so previews do not repeat them. While
// fresh reports true (a run after repeatIf, which waits for something to
// change), they run again and update the cache.
func (s *Session) gate(policy Policy, fresh func() bool) engine.Hook {
	return func(def op.Def, step spec.Step, readOnly bool, stage stream.Stage) stream.Stage {
		return s.gated(policy, fresh, def, step, readOnly, stage)
	}
}

// gated runs a step with effects only if the policy allows; one that only
// reads (readOnly) runs unless the policy denies effects.
func (s *Session) gated(policy Policy, fresh func() bool, def op.Def, step spec.Step, readOnly bool, stage stream.Stage) stream.Stage {
	if !def.Effects {
		return stage
	}
	var parts []string
	for _, v := range append([]string{step.Inline}, step.Values...) {
		if v = strings.TrimSpace(v); v != "" {
			parts = append(parts, strings.ReplaceAll(v, "\n", " ⏎ "))
		}
	}
	written := step.Op + ": " + strings.Join(parts, " | ")
	// the command, not its line: moving it does not ask again
	stepKey := written
	return stream.FlatMap(func(_ context.Context, it stream.Item) stream.Stream {
		return func(ctx context.Context, yield func(stream.Item) bool) error {
			key := stepKey + "\x00" + inputKey(ctx, it)
			s.mu.Lock()
			out, cached := s.memo[key]
			allowed := s.allowed(policy, stepKey) || (readOnly && policy != Deny)
			s.mu.Unlock()
			cached = cached && !fresh()
			if !cached {
				if !allowed {
					return &BlockedError{Line: step.Line, Op: step.Op, Text: strings.TrimSpace(written), key: stepKey}
				}
				var err error
				if out, err = stream.Collect(ctx, stage(stream.Items(it))); err != nil {
					return err
				}
				s.mu.Lock()
				s.memo[key] = out
				s.mu.Unlock()
			}
			return stream.Items(out...)(ctx, yield)
		}
	})
}

// allowed is called with s.mu held.
func (s *Session) allowed(policy Policy, stepKey string) bool {
	switch policy {
	case Allow:
		return true
	case Deny:
		return false
	}
	return s.approved[stepKey]
}

// inputKey identifies what a step sees of an item: its value, it, its names
// and the params, its ctx and the constants.
func inputKey(ctx context.Context, it stream.Item) string {
	// everything a step can read: in a sidechain, it is another value than
	// what flows; names and params are read by themselves
	b, _ := json.Marshal([]any{it.Value, eval.ItOf(ctx, it), eval.NamesOf(ctx, it), eval.CtxOf(ctx).Map(), eval.DefsOf(ctx)})
	return string(b)
}
