// Package lang offers language services for building a chain interactively:
// validating a document line by line, previewing the items it produces and
// completing what is being typed. It holds no terminal or UI code, so any
// front end (the REPL, shell completion, an editor) can use it.
package lang

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/mrechtien/fluent-shell-commands/engine"
	"github.com/mrechtien/fluent-shell-commands/eval"
	"github.com/mrechtien/fluent-shell-commands/op"
	"github.com/mrechtien/fluent-shell-commands/spec"
	"github.com/mrechtien/fluent-shell-commands/stream"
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

	// Effects decides whether previews run steps with effects.
	Effects Policy
	// SampleSize is how many items a preview collects.
	SampleSize int

	approved map[string]bool          // steps with effects the user allowed
	memo     map[string][]stream.Item // their results, per step and input
}

// NewSession starts an empty document.
func NewSession(reg *op.Registry, env op.Env) *Session {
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

// Add checks line in the context of the document and appends it. A line
// that makes the document invalid is rejected and not added. The returned
// Pending tells what the document still lacks, e.g. the end of a """ block.
func (s *Session) Add(line string) (spec.Pending, error) {
	line = strings.TrimRight(line, " \t\r\n")
	text := s.Text() + line + "\n"
	_, pending, err := s.check(text)
	if err != nil {
		return pending, err
	}
	s.lines = append(s.lines, line)
	return pending, nil
}

// Undo removes the last line and returns it.
func (s *Session) Undo() (string, bool) {
	if len(s.lines) == 0 {
		return "", false
	}
	last := s.lines[len(s.lines)-1]
	s.lines = s.lines[:len(s.lines)-1]
	return last, true
}

// Reset empties the document; approvals and cached results are dropped too.
func (s *Session) Reset() {
	s.lines = nil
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
	s.lines = strings.Split(strings.TrimRight(text, "\n"), "\n")
	return nil
}

// Pending reports what the document still lacks.
func (s *Session) Pending() spec.Pending {
	_, pending, _ := spec.ParseDraft(s.Text())
	return pending
}

// check parses a draft and compiles everything that is complete.
func (s *Session) check(text string) (*spec.Document, spec.Pending, error) {
	doc, pending, err := spec.ParseDraft(text)
	if err != nil || pending.Block > 0 {
		// lines inside an open """ block are content: nothing to compile yet
		return doc, pending, err
	}
	_, err = engine.New(s.reg, s.env).Compile(doc)
	return doc, pending, err
}

// Run returns the complete document's output, running every step for real:
// no preview policy, no cached results.
func (s *Session) Run() (stream.Stream, error) {
	doc, err := spec.Parse(s.Text())
	if err != nil {
		return nil, err
	}
	p, err := engine.New(s.reg, s.env).Compile(doc)
	if err != nil {
		return nil, err
	}
	return p.Stream(nil)
}

// Preview is a sample of what the document produces.
type Preview struct {
	Items []stream.Item
	// More is set when the document produces more than the sample.
	More bool
	// Blocked is the step with effects the preview stopped before, if any.
	Blocked *BlockedError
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
func (s *Session) Approve(b *BlockedError) { s.approved[b.key] = true }

// Preview runs the document on a sample. Nothing is previewed while the
// document has no steps or a """ block is open.
func (s *Session) Preview(ctx context.Context) (Preview, error) {
	doc, pending, err := spec.ParseDraft(s.Text())
	if err != nil || pending.Block > 0 || len(doc.Steps) == 0 {
		return Preview{}, err
	}
	p, err := engine.New(s.reg, s.env).WithHook(s.gate).Compile(doc)
	if err != nil {
		return Preview{}, err
	}
	out, err := p.Stream(nil)
	if err != nil {
		return Preview{}, err
	}
	n := s.SampleSize
	if n <= 0 {
		n = DefaultSampleSize
	}
	items, err := stream.Collect(ctx, stream.Limit(n+1)(out))
	var blocked *BlockedError
	if errors.As(err, &blocked) {
		return Preview{Blocked: blocked}, nil
	}
	if err != nil {
		return Preview{}, err
	}
	pv := Preview{Items: items}
	if len(items) > n {
		pv.Items, pv.More = items[:n], true
	}
	return pv, nil
}

// gate wraps steps with effects: they run only if the policy allows, and
// their results are cached per input, so previews do not repeat them.
func (s *Session) gate(def op.Def, step spec.Step, stage stream.Stage) stream.Stage {
	if !def.Effects {
		return stage
	}
	written := step.Op + ": " + strings.Join(append([]string{step.Inline}, step.Values...), " | ")
	stepKey := fmt.Sprintf("%d\x00%s", step.Line, written)
	return stream.FlatMap(func(_ context.Context, it stream.Item) stream.Stream {
		return func(ctx context.Context, yield func(stream.Item) bool) error {
			key := stepKey + "\x00" + inputKey(ctx, it)
			out, cached := s.memo[key]
			if !cached {
				if !s.allowed(stepKey) {
					return &BlockedError{Line: step.Line, Op: step.Op, Text: strings.TrimSpace(written), key: stepKey}
				}
				var err error
				if out, err = stream.Collect(ctx, stage(stream.Items(it))); err != nil {
					return err
				}
				s.memo[key] = out
			}
			return stream.Items(out...)(ctx, yield)
		}
	})
}

func (s *Session) allowed(stepKey string) bool {
	switch s.Effects {
	case Allow:
		return true
	case Deny:
		return false
	}
	return s.approved[stepKey]
}

// inputKey identifies what a step sees of an item: its value and its ctx.
func inputKey(ctx context.Context, it stream.Item) string {
	b, _ := json.Marshal([]any{it.Value, eval.Context(ctx, it)})
	return string(b)
}
