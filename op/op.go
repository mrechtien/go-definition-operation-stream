// Package op is the extension contract: what an operation is, how it is
// described, and the registry chains are compiled against.
//
// An operation never sees the document syntax. It receives its argument as
// a list of text elements (the short form `cmd: a;b` and the long form of
// `- a` lines look the same to it) and returns a stream.Stage.
package op

import (
	"fmt"
	"io"
	"sort"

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
// on `- ` lines or in """ blocks are never split, whatever the Input.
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
	// Nested is set for operations that take the steps indented below them
	// as their own body (see Arg.Compile). For all others, indented steps
	// form a sub-chain run per item the operation emits.
	Nested bool
	// Usage is the argument syntax, e.g. "<expr>" or "[n]".
	Usage string
	// Doc is a one-line description.
	Doc string
	// Build validates arg and returns the stage. It runs once at load time,
	// so errors are reported before anything executes.
	Build func(arg Arg, env Env) (stream.Stage, error)
}

// Arg is an operation's argument as written in the document.
type Arg interface {
	// Elements returns the operator's values in order: the text after the
	// colon (split at ; only for Input Values), then one per `- ` line or
	// """ block.
	Elements() []string
	// Compile builds the steps indented below the operation. Only called by
	// Nested operations; the steps run in the caller's scope. Wrap the result
	// with stream.Each to run it per item.
	Compile() (stream.Stage, error)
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
