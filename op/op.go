// Package op is the extension contract: what an operation is, how it is
// described, and the registry chains are compiled against.
//
// An operation never sees the document syntax. It receives its argument as
// a list of text elements (the short form `cmd: a;b` and the long form of
// `- a` lines look the same to it) and returns a stream.Stage.
package op

import (
	"errors"
	"fmt"
	"io"
	"sort"
	"time"
	"unicode"

	"github.com/mrechtien/fluent-shell-commands/stream"
)

// Kind is the role an operation plays in a pipeline.
type Kind int

const (
	// Initiating operators produce items: they generate or gather data for
	// each item they receive. At the start of a chain they run once.
	Initiating Kind = iota
	// Intermediate transforms the stream item by item (or, if Stateful, after
	// seeing several items) and passes items on.
	Intermediate
	// Terminal consumes the stream and emits at most one result item.
	Terminal
)

func (k Kind) String() string {
	switch k {
	case Initiating:
		return "initiating"
	case Intermediate:
		return "intermediate"
	case Terminal:
		return "terminal"
	}
	return fmt.Sprintf("kind(%d)", int(k))
}

// Input is how an operator reads the text after its colon. Values written
// on `- ` lines or in blocks are never split, whatever the Input.
type Input int

const (
	// Values: the text is a list of literal values separated by ; outside
	// of double quotes. Values are data, never expressions; to compute one,
	// use map before the operator.
	Values Input = iota
	// Raw: the text is a single value taken as written, e.g. a shell line.
	Raw
	// Expression: the text is a single expression, evaluated per item.
	Expression
)

func (in Input) String() string {
	switch in {
	case Values:
		return "values"
	case Raw:
		return "raw"
	case Expression:
		return "expression"
	}
	return fmt.Sprintf("input(%d)", int(in))
}

// Arity is how many values an operation takes, and where they are
// written.
type Arity int

const (
	// ManyValues: any number, after the colon and on `- ` lines below the
	// operator (the default).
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
	// as their own body (see Arg.Compile and Arg.Branches). For all others,
	// indented steps form a sub-chain run per item the operation emits.
	Nested bool
	// Until is set for operations that open a block: they take the steps
	// after them at the same level, up to the step named Until (or the end
	// of that level), as part of their work (see Arg.Rest). Blocks nest: an
	// Until step closes the nearest block before it. Outside of a block,
	// the Until step is an error.
	Until string
	// Usage is the argument syntax, e.g. "<expr>" or "[n]".
	Usage string
	// Doc is a one-line description.
	Doc string
	// Build validates arg and returns the stage. It runs once at load time,
	// so errors are reported before anything executes.
	Build func(arg Arg, env Env) (stream.Stage, error)
}

// ValueLinesError says why d takes no values on `- ` lines, or is nil if
// it does.
func (d Def) ValueLinesError() error {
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

// Arg is an operation's argument as written in the document.
type Arg interface {
	// Elements returns the operator's values in order: the text after the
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
	// Rest builds the steps of the block an operation with Until opens:
	// the steps after it, up to the closing step. Only called by those
	// operations.
	Rest() (stream.Stage, error)
	// Pos describes where the step is written, for error messages.
	Pos() string
}

// Env is what the runtime offers operations. It holds no per-run data.
type Env struct {
	// Stdout receives what print writes.
	Stdout io.Writer
	// Stderr receives diagnostics and the stderr of commands.
	Stderr io.Writer
	// Dir is the working directory for commands and relative file paths.
	Dir string
	// Shell runs commands, e.g. []string{"sh", "-c"}.
	Shell []string
	// LookupEnv resolves $NAME references in constants; os.LookupEnv by
	// default.
	LookupEnv func(name string) (string, bool)
}

// Registry maps operation names to their definitions.
type Registry struct {
	defs map[string]Def
}

// NewRegistry returns an empty registry.
func NewRegistry() *Registry { return &Registry{defs: map[string]Def{}} }

// Register adds defs; a name may be registered only once.
func (r *Registry) Register(defs ...Def) error {
	for _, d := range defs {
		if d.Name == "" || d.Build == nil {
			return fmt.Errorf("operation %q: name and Build are required", d.Name)
		}
		if d.Name == "true" || d.Name == "false" || !unicode.IsLetter(rune(d.Name[0])) {
			// so that a constant's value is never taken for an operator
			return fmt.Errorf("operation %q: an operator name starts with a letter and is not true or false, which are values", d.Name)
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
