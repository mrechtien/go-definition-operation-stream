// Package engine compiles a document against an operation registry into a
// Program, and runs it.
//
// The borders data cannot cross:
//
//   - Every chain level has one ctx (an eval.Context), shared by all its
//     steps: what `set` puts there for one item, later items and steps see.
//     The top-level ctx starts with the document's constants (defs,
//     overridable per run), fresh for every run.
//   - Steps indented below a step form a sub-chain. It runs once per item
//     that step emits, with a copy of the outer ctx as it is at that moment:
//     values it sets stay inside.
//   - A declared operation (def) runs with a ctx of only the params its
//     caller passes, never the caller's ctx.
//   - A sidechain binds a name to what its steps emit for an item. The
//     name travels with the item (stream.Names) to the steps after it on
//     its level and below, never out of the level, nor into a declared
//     operation. An aggregate step ends the names of its level: its result
//     stands for many items.
package engine

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mrechtien/go-defops/eval"
	"github.com/mrechtien/go-defops/op"
	"github.com/mrechtien/go-defops/spec"
	"github.com/mrechtien/go-defops/stream"
)

// Engine compiles documents with a fixed set of operations.
type Engine struct {
	reg  *op.Registry
	env  op.Env
	hook Hook
}

// Hook may wrap the stage built for a step of a builtin operation, e.g. to
// observe, gate or cache it. It sees the operation and the step as written.
// readOnly is set if the step has effects but only reads (op.Def.ReadOnly).
type Hook func(def op.Def, step spec.Step, readOnly bool, stage stream.Stage) stream.Stage

// WithHook returns a copy of the engine that passes every built step
// through h.
func (e *Engine) WithHook(h Hook) *Engine {
	c := *e
	c.hook = h
	return &c
}

// New returns an engine using the operations in reg.
func New(reg *op.Registry, env op.Env) *Engine {
	if env.Stdout == nil {
		env.Stdout = os.Stdout
	}
	if env.Stderr == nil {
		env.Stderr = os.Stderr
	}
	// steps in parallel lanes write at the same time
	env.Stdout, env.Stderr = syncWriter(env.Stdout), syncWriter(env.Stderr)
	if len(env.Shell) == 0 {
		env.Shell = []string{"sh", "-c"}
	}
	if env.LookupEnv == nil {
		env.LookupEnv = os.LookupEnv
	}
	if env.Log == nil {
		env.Log = discard
	}
	return &Engine{reg: reg, env: env}
}

// Program is a compiled document, ready to run.
type Program struct {
	consts    []constant
	lookupEnv func(string) (string, bool)
	// dir is the folder expressions read relative paths against
	dir string
	// args are the arguments after -- on the command line, for $@
	args  []string
	chain stream.Stage
	log   *slog.Logger
	// Notes point out what may not be meant, such as a sidechain that may
	// give several values per item; nothing that keeps it from running.
	Notes []Note
}

// Note points out something about a step that may not be meant.
type Note struct {
	// File is the included file of the step, or "" for the document.
	File string
	Line int
	Text string
}

func (n Note) String() string { return spec.At(n.File, n.Line) + ": " + n.Text }

// constant is a constant of the document, with the compiled operation line
// that computes it, if it is computed.
type constant struct {
	spec.Const
	stage stream.Stage
}

// LoadFile parses and compiles the document at path.
func (e *Engine) LoadFile(path string) (*Program, error) {
	e.env.Log.Info("load", "file", path)
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	p, err := e.Load(string(data))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return p, nil
}

// Load parses and compiles a document.
func (e *Engine) Load(src string) (*Program, error) {
	log := e.env.Log
	log.Info("parse", "lines", strings.Count(src, "\n")+1)
	doc, err := spec.Parse(src)
	if err != nil {
		log.Info("fail", "phase", "parse", "error", err.Error())
		return nil, err
	}
	log.Info("parsed", "constants", len(doc.Consts), "ops", len(doc.Operations), "steps", countSteps(doc.Steps), "includes", len(doc.Includes))
	return e.Compile(doc)
}

// Compile turns a parsed document into a Program. Every step is built here,
// so unknown commands and invalid arguments fail before anything runs.
func (e *Engine) Compile(doc *spec.Document) (_ *Program, err error) {
	log := e.env.Log
	began := time.Now()
	defer func() {
		if err != nil {
			log.Info("fail", "phase", "compile", "error", err.Error())
		}
	}()
	doc, err = spec.Resolve(doc, e.env.Dir, func(path string) ([]byte, error) {
		log.Info("include", "file", path)
		return os.ReadFile(path)
	})
	if err != nil {
		return nil, err
	}
	log.Info("compile", "constants", len(doc.Consts), "ops", len(doc.Operations), "steps", countSteps(doc.Steps))
	if debugging(log) {
		for _, d := range doc.Operations {
			log.Debug("op", append(where(d.File, d.Line), "name", d.Name, "params", strings.Join(d.Params, " "), "steps", countSteps(d.Steps))...)
			logTree(log, d.Steps, 1)
		}
		for _, k := range doc.Consts {
			attrs := append(where(k.File, k.Line), "name", k.Name)
			if k.Chain != nil {
				attrs = append(attrs, "op", k.Chain.Op, "text", k.Chain.Inline)
			} else {
				attrs = append(attrs, "text", k.Value)
			}
			log.Debug("def", attrs...)
		}
		logTree(log, doc.Steps, 0)
	}
	c := &compiler{
		reg:      e.reg,
		env:      e.env,
		hook:     e.hook,
		defs:     map[string]*spec.Operation{},
		compiled: map[string]stream.Stage{},
		building: map[string]bool{},
		defMany:  map[string]*spec.Step{},
	}
	for i := range doc.Operations {
		d := &doc.Operations[i]
		if _, clash := e.reg.Lookup(d.Name); clash {
			return nil, fmt.Errorf("%s: ops: %s has the name of a builtin operation", spec.At(d.File, d.Line), d.Name)
		}
		if _, dup := c.defs[d.Name]; dup {
			return nil, fmt.Errorf("%s: ops: %s is declared twice", spec.At(d.File, d.Line), d.Name)
		}
		c.defs[d.Name] = d
	}
	// Compile every def, also unused ones, so mistakes surface early.
	for _, d := range doc.Operations {
		if _, err := c.def(d.Name); err != nil {
			return nil, err
		}
	}
	consts := make([]constant, len(doc.Consts))
	for i, k := range doc.Consts {
		consts[i].Const = k
		if k.Chain == nil {
			continue
		}
		if _, builtin := c.reg.Lookup(k.Chain.Op); !builtin && !c.isDef(k.Chain.Op) {
			return nil, fmt.Errorf(`%s: def: %s: %q is neither a value nor an operation: a string is written in "quotes"`, spec.At(k.File, k.Line), k.Name, k.Chain.Op)
		}
		st, _, err := c.step(*k.Chain)
		if err != nil {
			return nil, fmt.Errorf("def %s: %w", k.Name, err)
		}
		if debugging(log) {
			st = traced(log, st, *k.Chain)
		}
		consts[i].stage = located(st, *k.Chain, About{})
	}
	chain, err := c.steps(doc.Steps)
	if err != nil {
		return nil, err
	}
	// last, so an IncompleteError or an UndeclaredError means everything
	// else is fine
	if len(c.incomplete) > 0 {
		return nil, &IncompleteError{Steps: c.incomplete}
	}
	if err := checkDefs(e.reg, doc); err != nil {
		return nil, err
	}
	log.Info("compiled", "took", time.Since(began).Round(time.Microsecond), "notes", len(c.notes))
	return &Program{consts: consts, lookupEnv: e.env.LookupEnv, dir: e.env.Dir, args: e.env.Args, chain: chain, log: log, Notes: c.notes}, nil
}

// Stream returns the output of the document's chain. overrides replace
// constants; only declared constants can be overridden. Every run of the
// stream starts with an empty ctx.
func (p *Program) Stream(overrides map[string]any) (stream.Stream, error) {
	if err := p.checkOverrides(overrides); err != nil {
		return nil, err
	}
	return p.Runs(overrides, func(int, map[string]any) *eval.Context { return eval.NewContext(nil) }), nil
}

// Runs returns the output of the document's chain. It first works out the
// constants (see Defs), with overrides replacing them, then runs the chain
// with the ctx fresh returns, which also learns the constants. When a step asks to repeat (op.RepeatError), the run stops and a
// new one starts from the chain's start with a fresh ctx, as long as the
// step's limits allow; past them, the stream fails. fresh is called before
// each run with its number, from 0; what earlier runs emitted is not taken
// back.
func (p *Program) Runs(overrides map[string]any, fresh func(run int, defs map[string]any) *eval.Context) stream.Stream {
	return func(ctx context.Context, yield func(stream.Item) bool) error {
		log := p.logger()
		began := time.Now()
		items, runs := 0, 0
		err := func() error {
			ctx = op.WithRun(ctx) // the constants, the chain and its repeats share it
			log.Info("constants", "count", len(p.consts))
			defs, err := p.Defs(ctx, overrides)
			if err != nil {
				return err
			}
			count := func(it stream.Item) bool {
				items++
				return yield(it)
			}
			repeats := map[string]int{}
			for run := 0; ; run++ {
				runs++
				log.Info("run", "n", run+1)
				err := p.Run(defs, fresh(run, defs))(ctx, count)
				var r *op.RepeatError
				if !errors.As(err, &r) {
					return err
				}
				if err := ctx.Err(); err != nil {
					return err
				}
				repeats[r.At]++
				n := repeats[r.At]
				if r.Max > 0 && n > r.Max {
					return fmt.Errorf("%s: repeatIf: still true after %s", r.At, plural(r.Max, "repeat"))
				}
				if r.Timeout > 0 && time.Since(began) >= r.Timeout {
					return fmt.Errorf("%s: repeatIf: still true after %v (%s)", r.At, r.Timeout, plural(n-1, "repeat"))
				}
				log.Info("repeat", "at", r.At, "repeats", n)
			}
		}()
		took := time.Since(began).Round(time.Microsecond)
		if err != nil {
			log.Info("fail", "phase", "run", "items", items, "runs", runs, "took", took, "error", err.Error())
			return err
		}
		log.Info("finish", "items", items, "runs", runs, "took", took)
		return nil
	}
}

// logger is the program's log, or one that writes nothing.
func (p *Program) logger() *slog.Logger {
	if p.log == nil {
		return discard
	}
	return p.log
}

func plural(n int, what string) string {
	if n == 1 {
		return "1 " + what
	}
	return fmt.Sprintf("%d %ss", n, what)
}

// Declared reports whether the document declares the constant name.
func (p *Program) Declared(name string) bool {
	for _, c := range p.consts {
		if c.Name == name {
			return true
		}
	}
	return false
}

// Required returns the constants declared without a value, which each run
// must be given.
func (p *Program) Required() []spec.Const {
	var out []spec.Const
	for _, c := range p.consts {
		if c.Required {
			out = append(out, c.Const)
		}
	}
	return out
}

// Missing returns the required constants that overrides gives no value.
func (p *Program) Missing(overrides map[string]any) []spec.Const {
	var out []spec.Const
	for _, c := range p.Required() {
		if _, given := overrides[c.Name]; !given {
			out = append(out, c)
		}
	}
	return out
}

// MissingError is a run without a value for each required constant.
type MissingError struct{ Consts []spec.Const }

func (e *MissingError) Error() string {
	if len(e.Consts) == 1 {
		c := e.Consts[0]
		msg := fmt.Sprintf("the constant %s has no value: give it after the file, %s=<value>", c.Name, c.Name)
		if c.Doc != "" {
			msg += " (" + c.Doc + ")"
		}
		return msg
	}
	var b strings.Builder
	b.WriteString("these constants have no value: give each after the file, name=<value>")
	for _, c := range e.Consts {
		b.WriteString("\n  " + c.Name)
		if c.Doc != "" {
			b.WriteString(": " + c.Doc)
		}
	}
	return b.String()
}

func (p *Program) checkOverrides(overrides map[string]any) error {
	declared := map[string]bool{}
	for _, c := range p.consts {
		declared[c.Name] = true
	}
	for _, k := range sortedKeys(overrides) {
		if !declared[k] {
			return fmt.Errorf("unknown constant %q: declare it under def: to make it settable", k)
		}
	}
	return nil
}

// Defs returns the constants a run reads as def.<name>, with overrides
// replacing them. They are worked out in the order they are declared: a
// literal is read, an operation line runs (with the constants above it) and
// its output is the value: its one item, or a list of all of them.
func (p *Program) Defs(ctx context.Context, overrides map[string]any) (map[string]any, error) {
	if err := p.checkOverrides(overrides); err != nil {
		return nil, err
	}
	if missing := p.Missing(overrides); len(missing) > 0 {
		return nil, &MissingError{Consts: missing}
	}
	log := p.logger()
	ctx = eval.WithDir(ctx, p.dir)
	defs := map[string]any{}
	for _, k := range p.consts {
		v, overridden := overrides[k.Name]
		if overridden {
			log.Info("override", append(where(k.File, k.Line), "name", k.Name, "value", short(v))...)
		} else {
			var err error
			if v, err = p.constValue(ctx, k, defs); err != nil {
				return nil, err
			}
			log.Debug("def", append(where(k.File, k.Line), "name", k.Name, "value", short(v))...)
		}
		defs[k.Name] = v
	}
	return defs, nil
}

// Run returns the output of the document's chain, run with the constants
// defs and c as the top-level ctx. c changes as the stream runs; defs do
// not.
func (p *Program) Run(defs map[string]any, c *eval.Context) stream.Stream {
	// The seed is a single empty item: sources emit once for it.
	out := p.chain(stream.Items(stream.Item{}))
	return func(ctx context.Context, yield func(stream.Item) bool) error {
		return out(op.WithRun(eval.WithDir(eval.WithDefs(eval.WithCtx(ctx, c), defs), p.dir)), yield)
	}
}

// syncWriter makes w safe to write to from several goroutines. A file is
// left as it is: commands get it as their own stderr, and its writes do not
// interleave within a line.
func syncWriter(w io.Writer) io.Writer {
	if _, ok := w.(*os.File); ok {
		return w
	}
	if _, ok := w.(*lockedWriter); ok {
		return w
	}
	return &lockedWriter{w: w}
}

type lockedWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

// StepError locates a failure in the document.
type StepError struct {
	// File is the included file of the step, or "" for the document.
	File string
	Line int
	Op   string
	Err  error
	// About is what the comments of the document say about the step.
	About
}

// About is what the comments of a document tell about a step: those right
// above it, and those right above the nearest block around it that has
// some, such as a peek, a case or the declaration of an operation.
type About struct {
	Doc    string
	Within string
	// WithinFile and WithinLine are where that block is.
	WithinFile string
	WithinLine int
}

func (e *StepError) Error() string {
	msg := fmt.Sprintf("%s: %s: %v", spec.At(e.File, e.Line), e.Op, e.Err)
	var notes []string
	if e.Doc != "" {
		notes = append(notes, "# "+e.Doc)
	}
	if e.Within != "" {
		notes = append(notes, "in "+spec.At(e.WithinFile, e.WithinLine)+": # "+e.Within)
	}
	if len(notes) > 0 {
		msg += " (" + strings.Join(notes, "; ") + ")"
	}
	return msg
}
func (e *StepError) Unwrap() error { return e.Err }

// constValue works out a constant: an operation line runs, with the
// constants above it; $NAME is the environment variable NAME, a string
// unless its default is of another kind; anything else is a literal.
func (p *Program) constValue(ctx context.Context, c constant, above map[string]any) (any, error) {
	if c.stage != nil {
		run := c.stage(stream.Items(stream.Item{}))
		in := eval.WithDefs(eval.WithCtx(ctx, eval.NewContext(nil)), maps.Clone(above))
		items, err := stream.Collect(in, run)
		if err != nil {
			return nil, fmt.Errorf("def %s: %w", c.Name, err)
		}
		switch len(items) {
		case 0:
			return nil, fmt.Errorf("%s: def: %s: %s gave no value", spec.At(c.File, c.Line), c.Name, c.Chain.Op)
		case 1:
			return items[0].Value, nil
		}
		list := make([]any, len(items))
		for i, it := range items {
			list[i] = it.Value
		}
		return list, nil
	}
	if c.Expr {
		e, err := eval.Compile(c.Value)
		if err == nil {
			in := eval.WithDefs(eval.WithCtx(ctx, eval.NewContext(nil)), maps.Clone(above))
			var v any
			if v, err = e.Eval(in, stream.Item{}); err == nil {
				return v, nil
			}
		}
		return nil, fmt.Errorf("%s: def: %s: %w", spec.At(c.File, c.Line), c.Name, err)
	}
	if c.Value == spec.ArgsRef {
		args := make([]any, len(p.args))
		for i, a := range p.args {
			args[i] = a
		}
		return args, nil
	}
	if strings.HasPrefix(c.Value, "$") {
		ref, err := spec.ParseEnvRef(c.Value)
		if err != nil {
			return nil, fmt.Errorf("%s: def: %s: %w", spec.At(c.File, c.Line), c.Name, err)
		}
		like, err := envKind(ref)
		if err != nil {
			return nil, fmt.Errorf("%s: def: %s: %w", spec.At(c.File, c.Line), c.Name, err)
		}
		v, ok := p.lookupEnv(ref.Name)
		switch {
		case ok && (v != "" || !ref.HasDefault):
			val, err := eval.FromText(like, v)
			if err != nil {
				return nil, fmt.Errorf("%s: def: %s: environment variable %s: %w", spec.At(c.File, c.Line), c.Name, ref.Name, err)
			}
			return val, nil
		case ref.HasDefault:
			why := "not set"
			if ok {
				why = "empty"
			}
			p.logger().Info("default", append(where(c.File, c.Line), "name", c.Name, "env", ref.Name, "is", why, "value", short(like))...)
			return like, nil
		}
		return nil, fmt.Errorf(`%s: def: %s: environment variable %s is not set; ${%s:<default>} gives a value for that case`, spec.At(c.File, c.Line), c.Name, ref.Name, ref.Name)
	}
	v, err := eval.ParseLiteral(c.Value)
	if err != nil {
		return nil, fmt.Errorf("%s: def: %s: %w", spec.At(c.File, c.Line), c.Name, err)
	}
	return v, nil
}

// envKind returns the value that gives an environment variable's text its
// kind: the default, or without one a string.
func envKind(ref spec.EnvRef) (any, error) {
	if !ref.HasDefault {
		return "", nil
	}
	return eval.ParseLiteral(ref.Default)
}

// ArgsConst returns the name of the constant that takes the arguments
// after -- on the command line, declared as $@, or "" if there is none.
func (p *Program) ArgsConst() string {
	for _, c := range p.consts {
		if c.Value == spec.ArgsRef {
			return c.Name
		}
	}
	return ""
}

// Override reads the text of an override, name=text (after the file or
// with -def on the command line), the way the
// constant it overrides takes it: a constant declared as a string takes
// the text as written (in quotes or not); any other, a literal of its kind
// (one worked out when the run starts, any literal).
func (p *Program) Override(name, text string) (any, error) {
	for _, c := range p.consts {
		if c.Name != name {
			continue
		}
		var like any
		switch {
		case c.Required:
			like = "" // text, as an environment variable
		case c.stage != nil || c.Expr:
		case c.Value == spec.ArgsRef:
			like = []any{}
		case strings.HasPrefix(c.Value, "$"):
			ref, err := spec.ParseEnvRef(c.Value)
			if err == nil {
				like, err = envKind(ref)
			}
			if err != nil {
				return nil, err
			}
		default:
			var err error
			if like, err = eval.ParseLiteral(c.Value); err != nil {
				return nil, err
			}
		}
		if _, isText := like.(string); isText && strings.HasPrefix(strings.TrimSpace(text), `"`) {
			if v, err := eval.ParseLiteral(text); err == nil {
				if s, ok := v.(string); ok {
					return s, nil
				}
			}
		}
		v, err := eval.FromText(like, text)
		if err != nil {
			return nil, fmt.Errorf("%s=%s: %w", name, text, err)
		}
		return v, nil
	}
	return nil, fmt.Errorf("unknown constant %q: declare it under def: to make it settable", name)
}

type compiler struct {
	reg      *op.Registry
	env      op.Env
	hook     Hook
	defs     map[string]*spec.Operation
	compiled map[string]stream.Stage
	building map[string]bool
	// incomplete are the steps a draft may still fix, in the order found
	incomplete []*StepError
	// scope are the params of the declared operation whose body is being
	// compiled, which its expressions read by name
	scope []string
	// names are those sidechains bound, visible to the step being compiled;
	// those from base on are bound on its level. flow is the name of what
	// flows in the sidechain being compiled, or "".
	names []string
	base  int
	flow  string
	// last describes the step compiled last, for the level it is on
	last stepInfo
	// outer are the blocks around the steps being compiled, innermost
	// last
	outer []frame
	// many is the first step of the level compiled last that may emit
	// several items per item, or nil; defMany is that of each declared
	// operation's body
	many    *spec.Step
	defMany map[string]*spec.Step
	notes   []Note
}

// stepInfo is what a step means for the level it is on.
type stepInfo struct {
	// aggregate steps end the names bound on the level
	aggregate bool
	// binds is the name a sidechain binds, or ""
	binds string
	// many is set if the step may emit several items per item: the step
	// that does
	many *spec.Step
}

// visible returns the names an expression may read by themselves.
func (c *compiler) visible() []string {
	v := append(slices.Clone(c.scope), c.names...)
	if c.flow != "" {
		v = append(v, c.flow)
	}
	return v
}

// steps compiles a chain that runs per item: a sub-chain, a body.
func (c *compiler) steps(steps []spec.Step) (stream.Stage, error) { return c.level(steps, true) }

// level compiles a chain. A step's indented children run as a sub-chain per
// item the step emits, unless the step is Nested and takes them as its body.
// A chain that runs per item starts a level of its own; one that does not,
// such as the steps of a block, goes on with the level it is in. Names bound
// in it are not visible after it.
func (c *compiler) level(steps []spec.Step, perItem bool) (stream.Stage, error) {
	names, base := c.names, c.base
	if perItem {
		c.base = len(c.names)
	}
	defer func() { c.names, c.base = names, base }()
	var many *spec.Step
	stages := make([]stream.Stage, 0, len(steps))
	for _, s := range steps {
		st, nested, err := c.step(s)
		if err != nil {
			return nil, c.describe(err, s)
		}
		info := c.last
		if debugging(c.env.Log) {
			st = traced(c.env.Log, st, s)
		}
		stages = append(stages, located(st, s, c.about(s)))
		switch {
		case info.aggregate:
			many = nil
			c.names = slices.Clone(c.names[:c.base])
		case many == nil:
			many = info.many
		}
		if info.binds != "" {
			c.names = append(slices.Clone(c.names), info.binds)
		}
		if len(s.Children) > 0 && !nested {
			var sub stream.Stage
			err := c.within(s, func() (err error) {
				sub, err = c.steps(s.Children)
				return err
			})
			if err != nil {
				return nil, err
			}
			if many == nil {
				many = c.many
			}
			stages = append(stages, child(sub))
		}
	}
	c.many = many
	return stream.Pipe(stages...), nil
}

// isDef reports whether the operation name calls a declared one: ops.<name>.
func (c *compiler) isDef(name string) bool {
	_, ok := spec.CalledDef(name)
	return ok
}

// errNoLineBlock is the error for a block value opened by an operation line
// after the colon of an operation that takes none there.
var errNoLineBlock = errors.New("takes no operation line after its colon (only peek does): a ''' value goes right after the colon")

func (c *compiler) step(s spec.Step) (st stream.Stage, nested bool, err error) {
	if called, ok := spec.CalledDef(s.Op); ok {
		if s.Block && s.Inline != "" {
			return nil, false, &StepError{File: s.File, Line: s.Line, Op: s.Op, Err: errNoLineBlock}
		}
		d, declared := c.defs[called]
		if !declared {
			// checkDefs reports it, once the rest of the document compiled
			return stream.Fail(fmt.Errorf("op %s is not declared", called)), false, nil
		}
		st, err := c.call(d, s)
		c.last = stepInfo{many: c.defMany[called]}
		return st, false, err
	}
	def, ok := c.reg.Lookup(s.Op)
	if !ok {
		err := errors.New("unknown operation")
		if _, isDef := c.defs[s.Op]; isDef {
			err = fmt.Errorf("unknown operation: an operation declared with ops: is called as %s%s", spec.DefCall, s.Op)
		}
		return nil, false, &StepError{File: s.File, Line: s.Line, Op: s.Op, Err: err}
	}
	if def.Under != "" {
		return nil, false, &StepError{File: s.File, Line: s.Line, Op: s.Op, Err: fmt.Errorf("is written only directly below %s, as one of its clauses", def.Under)}
	}
	if def.Wraps && s.Inline != "" {
		if s, err = wrapped(s); err != nil {
			return nil, false, &StepError{File: s.File, Line: s.Line, Op: s.Op, Err: err}
		}
	}
	if s.Block && s.Inline != "" {
		return nil, false, &StepError{File: s.File, Line: s.Line, Op: s.Op, Err: errNoLineBlock}
	}
	if s.ValueLines() > 0 {
		if err := def.ValueLinesError(); err != nil {
			return nil, false, &StepError{File: s.File, Line: s.Line, Op: s.Op, Err: err}
		}
	}
	elements, err := elementsOf(s, def.Input)
	if err != nil {
		return nil, false, &StepError{File: s.File, Line: s.Line, Op: s.Op, Err: err}
	}
	paramArgs := elements
	if def.LineParams() {
		elements, paramArgs = lineParams(s)
	}
	if def.Binds {
		name, err := c.bindName(elements)
		if err != nil {
			return nil, false, &StepError{File: s.File, Line: s.Line, Op: s.Op, Err: err}
		}
		if name != "" { // without a name, Build says what is missing
			// the body reads the item flowing in it by name: an outer
			// sidechain's flow is a name of the item there
			names, flow := c.names, c.flow
			if c.flow != "" {
				c.names = append(slices.Clone(c.names), c.flow)
			}
			c.flow = name
			defer func() {
				c.names, c.flow = names, flow
				info := stepInfo{binds: name}
				if body := c.many; body != nil {
					info.many = &s
					c.notes = append(c.notes, Note{File: s.File, Line: s.Line, Text: fmt.Sprintf(
						"sidechain %s may give several values per item, and the item goes on once for each: %s (line %d) may emit several items", name, body.Op, body.Line)})
				}
				c.last = info
			}()
			c.many = nil
		}
	}
	a := &arg{step: s, elements: elements, c: c, scope: c.visible()}
	if def.Input == op.Named || def.LineParams() {
		missing := len(c.incomplete)
		if a.params, err = c.bind(paramArgs, def.Params, s.Op, s); err != nil {
			return nil, false, &StepError{File: s.File, Line: s.Line, Op: s.Op, Err: err}
		}
		if len(c.incomplete) > missing {
			// a required param is missing: building it would only fail on
			// that; the step fails with what is missing
			return stream.Fail(c.incomplete[missing]), def.Nested, nil
		}
	}
	st, err = def.Build(a, c.env)
	if pending, ok := errors.AsType[*op.PendingError](err); ok {
		// the rest is checked: lines below may still fix it, in an editor
		se := &StepError{File: s.File, Line: s.Line, Op: s.Op, Err: pending.Err}
		c.incomplete = append(c.incomplete, se)
		return stream.Fail(se), def.Nested, nil
	}
	if se, ok := errors.AsType[*StepError](err); ok && se.Line == s.Line && se.File == s.File {
		return nil, false, se // the line after its colon, as in peek: map: x
	}
	if err != nil {
		return nil, false, &StepError{File: s.File, Line: s.Line, Op: s.Op, Err: err}
	}
	if c.hook != nil {
		st = c.hook(def, s, def.Effects && def.ReadOnly != nil && def.ReadOnly(a), st)
	}
	info := stepInfo{aggregate: def.Kind == op.Aggregate}
	switch {
	case def.Many != nil && def.Many(a):
		info.many = &s
	case a.many != nil:
		info.many = a.many // the steps of its block or branches
	}
	c.last = info
	return st, def.Nested, nil
}

// bindName checks the name a sidechain binds, its first element: one a
// param could have, not known here yet, and not an environment variable,
// which shell lines read the same way. Without elements, it is "".
func (c *compiler) bindName(elements []string) (string, error) {
	if len(elements) == 0 {
		return "", nil
	}
	name := strings.TrimSpace(elements[0])
	if err := eval.CheckParam(name); err != nil {
		return "", err
	}
	if slices.Contains(c.visible(), name) {
		return "", fmt.Errorf("%s is known here already: choose another name", name)
	}
	if _, set := c.env.LookupEnv(name); set {
		return "", fmt.Errorf("%s is an environment variable, which shell lines read as $%s too: choose another name", name, name)
	}
	return name, nil
}

// def compiles the body of a def once, detecting cycles.
func (c *compiler) def(name string) (stream.Stage, error) {
	if st, ok := c.compiled[name]; ok {
		return st, nil
	}
	if c.building[name] {
		return nil, fmt.Errorf("op %s calls itself", name)
	}
	c.building[name] = true
	defer delete(c.building, name)
	// a body sees its params, nothing of its caller's
	d := c.defs[name]
	scope, names, base, flow, outer := c.scope, c.names, c.base, c.flow, c.outer
	c.scope, c.names, c.base, c.flow = d.Params, nil, 0, ""
	// what its steps are about: its declaration's comment, not the caller's
	c.outer = []frame{{c.docOf(d.Doc), d.File, d.Line}}
	st, err := c.steps(d.Steps)
	c.scope, c.names, c.base, c.flow, c.outer = scope, names, base, flow, outer
	if err != nil {
		return nil, fmt.Errorf("op %s: %w", name, err)
	}
	c.compiled[name] = st
	c.defMany[name] = c.many
	return st, nil
}

// child runs body once per item, each time with a copy of the ctx it is
// running in: what body sets stays inside. The item's names are the frame
// of the level body is.
func child(body stream.Stage) stream.Stage {
	return stream.FlatMap(func(_ context.Context, it stream.Item) stream.Stream {
		run := body(stream.Items(it))
		return func(ctx context.Context, yield func(stream.Item) bool) error {
			return run(stream.WithFrame(eval.WithCtx(ctx, eval.CtxOf(ctx).Copy()), it.Names), yield)
		}
	})
}

// call builds the use of a def: per item, evaluate the params in the
// caller's view and run the body with them, read by name, and an empty
// ctx.
func (c *compiler) call(d *spec.Operation, s spec.Step) (stream.Stage, error) {
	fail := func(err error) (stream.Stage, error) {
		return nil, &StepError{File: s.File, Line: s.Line, Op: s.Op, Err: err}
	}

	args, err := elementsOf(s, op.Named)
	if err != nil {
		return fail(err)
	}
	params, err := c.bind(args, OpParams(d), "op "+d.Name, s)
	if err != nil {
		return fail(err)
	}
	body, err := c.def(d.Name)
	if err != nil {
		return fail(err)
	}
	return stream.FlatMap(func(_ context.Context, it stream.Item) stream.Stream {
		return func(ctx context.Context, yield func(stream.Item) bool) error {
			values := make(map[string]any, len(d.Params))
			for _, name := range d.Params {
				v, err := params[name].Eval(ctx, it)
				if err != nil {
					return err
				}
				values[name] = v
			}
			// what flows is it there, and the names the item has stay
			// with it, unseen, for the steps after the call
			inner := eval.WithParams(eval.WithCtx(ctx, eval.NewContext(nil)), values)
			inner = stream.WithFrame(eval.WithSide(inner, eval.Side{}), it.Names)
			return body(stream.Items(it))(inner, yield)
		}
	}), nil
}

// elementsOf reads a step's values the way its operation's Input asks for.
// For Input Values, a ”' block is the text as written: it comes as a
// "quoted" literal, like the others.
func elementsOf(s spec.Step, input op.Input) ([]string, error) {
	var out []string
	switch {
	case input == op.Values:
		inline, err := spec.SplitValues(s.Inline)
		if err != nil {
			return nil, err
		}
		values := slices.Clone(s.Values)
		for _, i := range s.TextValues {
			values[i] = strconv.Quote(values[i])
		}
		return append(inline, values...), nil
	case input == op.Named:
		inline, err := spec.SplitParams(s.Inline)
		if err != nil {
			return nil, err
		}
		out = inline
	case s.Inline != "":
		out = []string{s.Inline}
	}
	return append(out, s.Values...), nil
}

// wrapped is the step a short form such as `peek: exec: mkdir x` stands
// for: the operation, with the line after its colon as the one step of its
// body (op.Def.Wraps). That step takes the values, block value and
// indented steps written for the line.
func wrapped(s spec.Step) (spec.Step, error) {
	line, _, isOp, err := spec.OperationValue(s.Inline, s.Line)
	if !isOp {
		return s, fmt.Errorf("expects an operation line after its colon, such as %s: exec: mkdir -p out, or the steps indented below it; got %q", s.Op, s.Inline)
	}
	if err != nil {
		return s, err
	}
	line.File, line.Indent = s.File, s.Indent+1
	line.Block, line.Values, line.TextValues, line.Children, line.Doc = s.Block, s.Values, s.TextValues, s.Children, s.Doc
	return spec.Step{Op: s.Op, Line: s.Line, File: s.File, Indent: s.Indent, Children: []spec.Step{line}}, nil
}

// lineParams splits the values of an operation that takes its text after
// the colon and its params on `- ` lines (op.Def.LineParams): the text,
// written after the colon or as a block value opened there, and the params.
func lineParams(s spec.Step) (text, params []string) {
	params = s.Values
	switch {
	case s.Block:
		text, params = s.Values[:1], s.Values[1:]
	case s.Inline != "":
		text = []string{s.Inline}
	}
	return text, params
}

// located tags runtime errors with the step they come from, unless an
// upstream step already did.
func located(st stream.Stage, s spec.Step, about About) stream.Stage {
	return func(in stream.Stream) stream.Stream {
		out := st(in)
		return func(ctx context.Context, yield func(stream.Item) bool) error {
			err := out(ctx, yield)
			var located *StepError
			if err == nil || errors.As(err, &located) || errors.Is(err, context.Canceled) {
				return err
			}
			return &StepError{File: s.File, Line: s.Line, Op: s.Op, Err: err, About: about}
		}
	}
}

// frame is a block that the steps being compiled are in: a step with a
// sub-chain or a body, a clause, or a declared operation.
type frame struct {
	doc  string
	file string
	line int
}

// within runs compile with the block of s around the steps it compiles.
func (c *compiler) within(s spec.Step, compile func() error) error {
	c.outer = append(c.outer, frame{c.docOf(s.Doc), s.File, s.Line})
	defer func() { c.outer = c.outer[:len(c.outer)-1] }()
	return compile()
}

// about is what the comments tell about s, where it is compiled.
func (c *compiler) about(s spec.Step) About {
	a := About{Doc: c.docOf(s.Doc)}
	for i := len(c.outer) - 1; i >= 0; i-- {
		f := c.outer[i]
		if f.doc != "" && (f.line != s.Line || f.file != s.File) {
			a.Within, a.WithinFile, a.WithinLine = f.doc, f.file, f.line
			break
		}
	}
	return a
}

// describe adds what the comments tell about s to err, if it is the error
// of s itself, and not one of a step inside it, which tells its own.
func (c *compiler) describe(err error, s spec.Step) error {
	se, ok := err.(*StepError)
	if !ok || se.Line != s.Line || se.File != s.File || se.About != (About{}) || errors.As(se.Err, new(*StepError)) {
		return err
	}
	se.About = c.about(s)
	return se
}

func (c *compiler) docOf(lines []string) string { return Doc(c.reg, lines) }

// Doc joins the lines of a comment above a step or a declaration (spec.Step.Doc)
// into what it says about it, leaving out those that are steps commented
// out: an operation line of reg (op: ..., op alone, ops.<name>) or a -
// line.
func Doc(reg *op.Registry, lines []string) string {
	var out []string
	for _, l := range lines {
		word := l
		if i := strings.IndexAny(l, ": "); i >= 0 {
			word = l[:i]
		}
		_, known := reg.Lookup(word)
		_, called := spec.CalledDef(word)
		switch {
		case l == "", l == "-", strings.HasPrefix(l, "- "), l == "'''":
		case called:
		case known && (len(word) == len(l) || l[len(word)] == ':'):
		default:
			out = append(out, l)
		}
	}
	return strings.Join(out, " ")
}

// arg is the op.Arg handed to operations.
type arg struct {
	step     spec.Step
	elements []string
	params   map[string]op.Value
	c        *compiler
	scope    []string
	// many is the first step of the block or branches built that may emit
	// several items per item, or nil
	many *spec.Step
}

func (a *arg) Branches() ([]stream.Stage, error) {
	var out []stream.Stage
	for _, s := range a.step.Children {
		var b stream.Stage
		err := a.c.within(a.step, func() (err error) {
			b, err = a.c.level([]spec.Step{s}, false)
			return err
		})
		if err != nil {
			return nil, err
		}
		if a.many == nil {
			a.many = a.c.many
		}
		out = append(out, b)
	}
	return out, nil
}

func (a *arg) Block() (stream.Stage, error) {
	if len(a.step.Children) == 0 {
		return nil, op.ErrNoSteps
	}
	var b stream.Stage
	err := a.c.within(a.step, func() (err error) {
		b, err = a.c.level(a.step.Children, false)
		return err
	})
	if err != nil {
		return nil, err
	}
	a.many = a.c.many
	return b, nil
}

func (a *arg) Clauses() ([]op.Clause, error) {
	var out []op.Clause
	for _, s := range a.step.Children {
		fail := func(err error) error {
			var described error
			a.c.within(a.step, func() error {
				described = a.c.describe(&StepError{File: s.File, Line: s.Line, Op: s.Op, Err: err}, s)
				return nil
			})
			return described
		}
		def, ok := a.c.reg.Lookup(s.Op)
		if !ok || def.Under != a.step.Op {
			return nil, fail(fmt.Errorf("is not a clause of %s: below it go %s", a.step.Op, a.c.clausesOf(a.step.Op)))
		}
		if s.ValueLines() > 0 {
			if err := def.ValueLinesError(); err != nil {
				return nil, fail(err)
			}
		}
		text, err := elementsOf(s, def.Input)
		if err != nil {
			return nil, fail(err)
		}
		cl := op.Clause{Op: s.Op, Pos: spec.At(s.File, s.Line)}
		switch {
		case len(text) == 0:
		case def.Input != op.Expression:
			return nil, fail(errors.New("takes no values"))
		default:
			e, err := eval.Compile(text[0], a.c.visible()...)
			if err != nil {
				return nil, fail(err)
			}
			cl.When = e.Bool
		}
		if len(s.Children) > 0 {
			err := a.c.within(a.step, func() error {
				return a.c.within(s, func() (err error) {
					cl.Body, err = a.c.level(s.Children, false)
					return err
				})
			})
			if err != nil {
				return nil, err
			}
			if a.many == nil {
				a.many = a.c.many
			}
		}
		out = append(out, cl)
	}
	return out, nil
}

// clausesOf lists the clauses of the operation name, for messages.
func (c *compiler) clausesOf(name string) string {
	var out []string
	for _, d := range c.reg.Defs() {
		if d.Under == name {
			out = append(out, d.Name+":")
		}
	}
	return strings.Join(out, " and ")
}

func (a *arg) Params() map[string]op.Value { return a.params }

func (a *arg) Elements() []string { return append([]string(nil), a.elements...) }
func (a *arg) Pos() string        { return spec.At(a.step.File, a.step.Line) }
func (a *arg) Scope() []string    { return slices.Clone(a.scope) }

func (a *arg) Compile() (stream.Stage, error) {
	if len(a.step.Children) == 0 {
		return nil, op.ErrNoSteps
	}
	var body stream.Stage
	err := a.c.within(a.step, func() (err error) {
		body, err = a.c.steps(a.step.Children)
		return err
	})
	if err != nil {
		return nil, err
	}
	return child(body), nil
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
