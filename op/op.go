// Package op is the extension contract: what an operation is, how it is
// described, and the registry chains are compiled against.
//
// An operation never sees the document syntax. It receives its argument as
// a list of text elements (the short form `cmd: a;b` and the long form of
// `- a` lines look the same to it) and returns a stream.Stage.
package op

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/mrechtien/go-defops/stream"
)

// Kind is the role an operation plays in a pipeline.
type Kind int

const (
	// Initiating operations produce items: they generate or gather data for
	// each item they receive. At the start of a chain they run once.
	Initiating Kind = iota
	// Intermediate transforms the stream item by item (or, if Stateful, after
	// seeing several items) and passes items on.
	Intermediate
	// Aggregate consumes the stream and emits at most one result item,
	// which the steps after it work on.
	Aggregate
)

func (k Kind) String() string {
	switch k {
	case Initiating:
		return "initiating"
	case Intermediate:
		return "intermediate"
	case Aggregate:
		return "aggregate"
	}
	return fmt.Sprintf("kind(%d)", int(k))
}

// Input is how an operation reads the text after its colon. Values written
// on `- ` lines or in blocks are never split, whatever the Input.
type Input int

const (
	// Values: the text is a list of literal values separated by ; outside
	// of double quotes. Values are data, never expressions: literals, or
	// def.<name>, a constant known when a run starts. To compute one,
	// use map before the operation.
	Values Input = iota
	// Raw: the text is a single value taken as written, e.g. a shell line.
	Raw
	// Expression: the text is a single expression, evaluated per item.
	Expression
	// Named: the values are the params the operation declares (Def.Params),
	// each written name = value, separated by ; after the colon or one per
	// `- ` line. A value is a literal, an expression or an operation line.
	Named
)

func (in Input) String() string {
	switch in {
	case Values:
		return "values"
	case Raw:
		return "raw"
	case Expression:
		return "expression"
	case Named:
		return "named"
	}
	return fmt.Sprintf("input(%d)", int(in))
}

// Arity is how many values an operation takes, and where they are
// written.
type Arity int

const (
	// ManyValues: any number, after the colon and on `- ` lines below the
	// operation (the default).
	ManyValues Arity = iota
	// OneValue: at most one, written after the colon, or as a block value
	// opened there; never on `- ` lines.
	OneValue
	// NoValues: none.
	NoValues
	// InlineValues: a few, all written after the colon, separated by ;
	// (Input Values); never on `- ` lines.
	InlineValues
)

// Def describes an operation and how to build it.
type Def struct {
	Name string
	Kind Kind
	// ShortCircuit is set for operations that may stop the upstream early,
	// such as limit or first.
	ShortCircuit bool
	// Stateful is set for operations that need more than the current item,
	// such as sort or distinct.
	Stateful bool
	// Effects is set for operations that act on the world outside the
	// stream, such as running a command. Tools that run a chain only to show
	// it (previews, completion) ask before running such a step. An operation
	// with effects must handle each item on its own, so its results can be
	// cached per item.
	Effects bool
	// Input is how the text after the colon is read.
	Input Input
	// Arity is how many values the operation takes. Build still checks
	// whether one is required.
	Arity Arity
	// Shell is set for operations whose Raw text is a shell line, which
	// editors complete like a shell does.
	Shell bool
	// Nested is set for operations that take the steps indented below them
	// as their own body (see Arg.Compile, Arg.Block and Arg.Branches). For all others,
	// indented steps form a sub-chain run per item the operation emits.
	Nested bool
	// Binds is set for sidechain: its one value is a name. The steps
	// indented below it read what flows through them by that name, while it
	// stays the item they run for; each item they emit comes out as the
	// item sidechain received, with the name bound to what they emitted.
	// The steps after it read the name. Binds implies Nested.
	Binds bool
	// Wraps is set for peek: it takes an operation line after its colon,
	// as the one step of its body. `peek: exec: mkdir x` is peek with
	// `exec: mkdir x` indented below it; the `- ` lines, block value and
	// indented steps written for the line are that step's. Wraps implies
	// Nested.
	Wraps bool
	// Under names the operation this one is a clause of, such as case and
	// default of switch: it is written only on a line indented directly
	// below that operation, which reads it with Arg.Clauses. It is not a
	// step of its own, and its Build is not called.
	Under string
	// Many, if set, reports whether a use of the operation may emit several
	// items for one it receives, such as lines or flatten (op.Always). A
	// sidechain whose steps include one is noted: it may turn one item into
	// several.
	Many func(arg Arg) bool
	// Params are the params of an operation with Input Named, in the order
	// they are shown. An operation with Input Raw may have params too (see
	// LineParams): its text is after the colon, its params on `- ` lines.
	Params []Param
	// ReadOnly, if set, reports whether a use of an operation with Effects
	// only reads, such as an HTTP GET: previews run it without asking (and
	// still cache its results).
	ReadOnly func(arg Arg) bool
	// Usage is the argument syntax, e.g. "<expr>" or "[n]".
	Usage string
	// Doc is a one-line description.
	Doc string
	// Build validates arg and returns the stage. It runs once at load time,
	// so errors are reported before anything executes.
	Build func(arg Arg, env Env) (stream.Stage, error)
}

// ErrNoSteps is what Arg.Compile returns when no steps are indented below
// the operation.
var ErrNoSteps = errors.New("expects steps indented below it")

// Always is Def.Many for operations that may always emit several items
// for one.
func Always(Arg) bool { return true }

// LineParams reports whether d takes its text after the colon, as written,
// and its params on `- ` lines, one per line, as exec does.
func (d Def) LineParams() bool { return d.Input == Raw && len(d.Params) > 0 }

// ValueLinesError says why d takes no values on `- ` lines, or is nil if
// it does.
func (d Def) ValueLinesError() error {
	if d.LineParams() {
		return nil
	}
	switch d.Arity {
	case NoValues:
		return errors.New("takes no values")
	case OneValue:
		where := fmt.Sprintf("%s: %s", d.Name, d.Usage)
		if d.Input == Raw {
			where += `, or several lines as a ''' value after the colon`
		}
		return fmt.Errorf("takes one value, written after the colon (%s), not on - lines", where)
	case InlineValues:
		return fmt.Errorf("takes its values after the colon (%s: %s), not on - lines", d.Name, d.Usage)
	}
	return nil
}

// RepeatError is what an operation returns to run the chain again from its
// start (repeatIf): the run stops, and the program starts a new one with a
// fresh ctx, as long as the limits allow. At least one limit is set.
type RepeatError struct {
	// At is where the repeat was asked for, as Arg.Pos gives it.
	At string
	// Max is how many repeats are allowed; 0 is no limit.
	Max int
	// Timeout is how long after the first run started a repeat is still
	// allowed; 0 is no limit.
	Timeout time.Duration
}

func (e *RepeatError) Error() string { return e.At + ": repeat the chain" }

// Type is the kind of value a param takes. Values of the wrong type are
// refused when the document is checked if they are written as literals,
// otherwise when they are worked out.
type Type int

const (
	// Any value.
	Any Type = iota
	// Text is a string.
	Text
	// Number is an int or a float64.
	Number
	// Bool is true or false.
	Bool
	// Map is a map[string]any, such as {a: 1} or JSON.
	Map
	// List is a []any.
	List
	// Duration is a string such as "30s" or "1m30s"; the operation gets a
	// time.Duration.
	Duration
	// Predicate is an expression in which # stands for a value the
	// operation gives, such as an answer: # > 0. The operation gets an
	// *eval.Expr to evaluate with EvalOn.
	Predicate
)

func (t Type) String() string {
	switch t {
	case Any:
		return "any value"
	case Text:
		return "a string"
	case Number:
		return "a number"
	case Bool:
		return "true or false"
	case Map:
		return "a map"
	case List:
		return "a list"
	case Duration:
		return `a duration such as "30s"`
	case Predicate:
		return "an expression of #"
	}
	return fmt.Sprintf("type(%d)", int(t))
}

// Param is a param of an operation with Input Named.
type Param struct {
	Name string
	Type Type
	// Default is the value, as written in a document, used when the param
	// is not given. A param without one is optional unless Required.
	Default string
	// Required params must be given.
	Required bool
	// Choices, if set, are the strings a Text param takes.
	Choices []string
	// Doc is a short description.
	Doc string
}

// Describe describes the param for hints: its type or choices, whether it
// is required or its default, and its doc.
func (p Param) Describe() string {
	parts := []string{p.Type.String()}
	if len(p.Choices) > 0 {
		parts[0] = "one of " + strings.Join(p.Choices, ", ")
	}
	switch {
	case p.Required:
		parts = append(parts, "required")
	case p.Default != "":
		parts = append(parts, "default "+p.Default)
	}
	if p.Doc != "" {
		parts = append(parts, p.Doc)
	}
	return strings.Join(parts, " · ")
}

// Value is the value of a param, worked out for each item.
type Value interface {
	// Eval works the value out for it.
	Eval(ctx context.Context, it stream.Item) (any, error)
	// Literal returns the value if it is written as a literal, known before
	// anything runs.
	Literal() (any, bool)
	// String returns the value as written.
	String() string
}

// Arg is an operation's argument as written in the document.
type Arg interface {
	// Params returns the params of an operation with Input Named: those
	// given and those with a Default, checked against their Type. Optional
	// params not given are absent.
	Params() map[string]Value
	// Elements returns the operation's values in order: the text after the
	// colon (split at ; only for Input Values), then one per `- ` line or
	// block.
	Elements() []string
	// Compile builds the steps indented below the operation. Only called by
	// Nested operations. The result runs the steps once per item it
	// receives, each time with a copy of the caller's ctx.
	Compile() (stream.Stage, error)
	// Branches builds each step indented below the operation, with the
	// steps indented below that one, as a chain of its own; none if there
	// are none. Only called by Nested operations.
	Branches() ([]stream.Stage, error)
	// Block builds the steps indented below the operation as one chain
	// that runs on the stream it is given, not once per item, and goes on
	// with the level it is in, such as the steps of parallel's lanes.
	// ErrNoSteps if there are none. Only called by Nested operations.
	Block() (stream.Stage, error)
	// Clauses builds the lines indented below the operation as its clauses
	// (Def.Under), in order: each with its expression and the steps
	// indented below it. The steps run on the stream they are given and go
	// on with the level the operation is in, as Block's do. Only called by
	// Nested operations.
	Clauses() ([]Clause, error)
	// Pos describes where the step is written, for error messages.
	Pos() string
	// Scope returns the names an expression of the step may read by
	// themselves: the params of the declared operation whose body it is in,
	// and the names of the sidechains around it and before it.
	Scope() []string
}

// Clause is a line indented below an operation that takes clauses, such
// as a case of switch, with the steps indented below it.
type Clause struct {
	// Op is the clause's operation: case, default.
	Op string
	// When is its expression, worked out per item; nil if it has none.
	When func(ctx context.Context, it stream.Item) (bool, error)
	// Body runs the steps indented below it; nil if there are none.
	Body stream.Stage
	// Pos describes where it is written, for error messages.
	Pos string
}

// Env is what the runtime offers operations. It holds no per-run data.
type Env struct {
	// Stdin is what is piped into a run, which the stdin operation reads;
	// nil where nothing is, such as in editor previews, or when the input
	// is a terminal.
	Stdin io.Reader
	// Stdout receives what print writes.
	Stdout io.Writer
	// Stderr receives diagnostics and the stderr of commands.
	Stderr io.Writer
	// Log receives what the engine tells about loading and running a
	// document: its phases at info level, details and the items each step
	// emits at debug level. nil logs nothing.
	Log *slog.Logger
	// Args are the arguments after -- on the command line, which a
	// constant declared as $@ takes.
	Args []string
	// Dir is the working directory for commands and relative file paths.
	Dir string
	// Shell runs commands, e.g. []string{"sh", "-c"}.
	Shell []string
	// LookupEnv resolves $NAME references in constants; os.LookupEnv by
	// default.
	LookupEnv func(name string) (string, bool)
	// Prompts says how prompt gets its answers.
	Prompts PromptMode
	// Ask shows text on the terminal and returns the line typed, without
	// its line break, for Prompts == PromptAsk. It returns ctx's error when
	// ctx ends first.
	Ask func(ctx context.Context, text string) (string, error)
}

// PromptMode is how prompt gets its answers.
type PromptMode int

const (
	// PromptDefaults takes each prompt's default and asks nothing, as defops
	// run does; a prompt without a default is an error when the document
	// loads.
	PromptDefaults PromptMode = iota
	// PromptAsk asks on the terminal, as defops cli does.
	PromptAsk
	// PromptPreview takes the defaults, as defops check and editor previews
	// do; a prompt without one is no error when the document loads, but
	// stops a run when it is reached.
	PromptPreview
)

// Registry maps operation names to their definitions.
type Registry struct {
	defs map[string]Def
}

// NewRegistry returns an empty registry.
func NewRegistry() *Registry { return &Registry{defs: map[string]Def{}} }

// Register adds defs; a name may be registered only once.
func (r *Registry) Register(defs ...Def) error {
	for _, d := range defs {
		if d.Name == "" || d.Build == nil && d.Under == "" {
			return fmt.Errorf("operation %q: name and Build are required (but for a clause, Under)", d.Name)
		}
		if d.Name == "true" || d.Name == "false" || !unicode.IsLetter(rune(d.Name[0])) {
			// so that a constant's value is never taken for an operation
			return fmt.Errorf("operation %q: an operation name starts with a letter and is not true or false, which are values", d.Name)
		}
		if _, dup := r.defs[d.Name]; dup {
			return fmt.Errorf("operation %q is already registered", d.Name)
		}
		r.defs[d.Name] = d
	}
	return nil
}

// MustRegister is Register that panics on error.
func (r *Registry) MustRegister(defs ...Def) *Registry {
	if err := r.Register(defs...); err != nil {
		panic(err)
	}
	return r
}

// Lookup returns the definition registered under name.
func (r *Registry) Lookup(name string) (Def, bool) {
	d, ok := r.defs[name]
	return d, ok
}

// Defs returns all definitions, ordered by kind and name.
func (r *Registry) Defs() []Def {
	out := make([]Def, 0, len(r.defs))
	for _, d := range r.defs {
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Kind != out[j].Kind {
			return out[i].Kind < out[j].Kind
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// PendingError is what Build returns when the steps around an operation
// do not fit it yet, but lines still to be written may fix that, such as
// parallel's lanes for branches not written yet. Editors keep such a draft
// and mark the step as invalid; loading it for a run fails.
type PendingError struct{ Err error }

func (e *PendingError) Error() string { return e.Err.Error() }
func (e *PendingError) Unwrap() error { return e.Err }

// Pending marks err as one that lines still to be written may fix.
func Pending(err error) error { return &PendingError{Err: err} }

// runKey is the context key of the data of a run.
type runKey struct{}

// run holds what operations keep for the length of a run.
type run struct {
	mu   sync.Mutex
	data map[any]any
}

// WithRun returns a context for a run of a program: RunValue keeps values
// for as long as it lasts. If ctx already belongs to a run, it is returned
// as is. The engine starts one when it works out the constants, and keeps
// it for the chain and its repeats.
func WithRun(ctx context.Context) context.Context {
	if _, ok := ctx.Value(runKey{}).(*run); ok {
		return ctx
	}
	return context.WithValue(ctx, runKey{}, &run{data: map[any]any{}})
}

// RunValue returns the value kept under key for the current run, made by
// create the first time it is asked for, such as the cookies the HTTP
// requests of a run share. Use a key of a type of your own. Outside of a
// run, it returns a new value each time.
func RunValue(ctx context.Context, key any, create func() any) any {
	r, ok := ctx.Value(runKey{}).(*run)
	if !ok {
		return create()
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	v, ok := r.data[key]
	if !ok {
		v = create()
		r.data[key] = v
	}
	return v
}
