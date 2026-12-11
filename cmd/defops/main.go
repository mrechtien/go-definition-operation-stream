// Command defops runs DefOpS (definition operation streams): chains of operations, shell
// commands among them, described in .dos files.
//
//	defops run   <file> [name=value ...] [-v | -debug] [-- args ...]
//	defops cli   <file> [name=value ...] [-v | -debug] [-- args ...]
//	defops check <file> [-v | -debug]
//	defops edit  [file] [name=value ...]
//	defops ops [-md]
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"text/tabwriter"

	"github.com/mrechtien/go-defops/engine"
	"github.com/mrechtien/go-defops/eval"
	"github.com/mrechtien/go-defops/op"
	"github.com/mrechtien/go-defops/ops"
	"github.com/mrechtien/go-defops/stream"
)

const usage = `usage:
  defops run   <file> [name=value ...]        run the file's chain; prompts take their defaults
  defops cli   <file> [name=value ...]        run it and ask the prompts on the terminal
  defops check <file>                         validate a file without running it
  defops edit  [file] [name=value ...]        edit a chain in a full-screen editor,
                                           with completion and live previews;
                                           name=value are values for previews
  defops ops [-md]                            list the builtin operations;
                                           -md as the Markdown of docs/operations.md
  defops help                                 show this

name=value overrides a constant from def: for the run (-def name=value
does the same); a constant declared by its name alone needs one, which
cli asks for. Arguments after -- go to the constant declared as
name=$@, as a list: defops run backup.dos src=/home/ -- --dry-run

run, cli and check log warnings to stderr; -v adds the phases of loading
and running, -debug the details of each step and every item it emits.
DEFOPS_LOG=info or DEFOPS_LOG=debug does the same without a flag.
`

func main() {
	if err := run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "defops:", err)
		os.Exit(1)
	}
}

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return errors.New("missing command\n" + usage)
	}
	switch args[0] {
	case "run":
		return runCmd(args[1:], stdin, stdout, stderr, nil)
	case "cli":
		t, err := openTerminal()
		if err != nil {
			return err
		}
		defer t.close()
		return runCmd(args[1:], stdin, stdout, stderr, t)
	case "check":
		return checkCmd(args[1:], stdout, stderr)
	case "edit":
		return editCmd(args[1:], stdin, stdout, stderr)
	case "ops":
		switch {
		case len(args) == 1:
			listOps(ops.Registry(), stdout)
		case len(args) == 2 && args[1] == "-md":
			markdownOps(ops.Registry(), stdout)
		default:
			return errors.New(usage)
		}
		return nil
	case "help", "-h", "--help":
		fmt.Fprint(stdout, usage)
		return nil
	}
	return fmt.Errorf("unknown command %q\n%s", args[0], usage)
}

// newEngine returns an engine for the document at path. Commands and relative
// file paths resolve against the document's directory, so a document behaves
// the same wherever defops is started.
func newEngine(path string, env op.Env) *engine.Engine {
	env.Dir = filepath.Dir(path)
	return engine.New(ops.Registry(), env)
}

// varFlags are the -def overrides, as written: what a value means depends
// on the constant it overrides (engine.Program.Override).
type varFlags map[string]string

func (v varFlags) String() string { return "" }

func (v varFlags) Set(s string) error {
	name, value, err := eval.ParseOverride(s)
	if err != nil {
		return err
	}
	v[name] = value
	return nil
}

// piped returns what is piped in, or nil if stdin is a terminal: the stdin
// operation then says that nothing is, instead of waiting for typing.
func piped(stdin io.Reader) io.Reader {
	if f, ok := stdin.(*os.File); ok && isTerminal(f) {
		return nil
	}
	return stdin
}

// checkCmd loads a file without running it: its notes go to stdout, with
// ok if it can run.
func checkCmd(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("check", flag.ContinueOnError)
	fs.SetOutput(stderr)
	logger := logFlags(fs, stderr)
	path, err := oneFile(fs, args)
	if err != nil {
		return err
	}
	log, err := logger()
	if err != nil {
		return err
	}
	env := op.Env{Stdout: stdout, Stderr: stderr, Prompts: op.PromptPreview, Log: log}
	p, err := newEngine(path, env).LoadFile(path)
	if err != nil {
		return err
	}
	for _, n := range p.Notes {
		fmt.Fprintf(stdout, "note: %s: %s\n", path, n)
	}
	fmt.Fprintln(stdout, "ok")
	return nil
}

// oneFile parses args with fs, flags before and after the file, and
// returns the file, which comes alone.
func oneFile(fs *flag.FlagSet, args []string) (string, error) {
	path, overrides, rest, err := fileAndArgs(fs, args)
	if err == nil && (len(overrides) > 0 || rest != nil) {
		err = errors.New("expected exactly one file\n" + usage)
	}
	return path, err
}

// fileAndArgs parses args with fs, flags before and after the file, and
// returns the file, the name=value overrides after it, and the arguments
// after --, nil if there is no --.
func fileAndArgs(fs *flag.FlagSet, args []string) (path string, overrides, rest []string, err error) {
	if i := slices.Index(args, "--"); i >= 0 {
		args, rest = args[:i], append([]string{}, args[i+1:]...)
	}
	var positional []string
	for len(args) > 0 {
		if err := fs.Parse(args); err != nil {
			return "", nil, nil, err
		}
		if fs.NArg() == 0 {
			break
		}
		positional = append(positional, fs.Arg(0))
		args = fs.Args()[1:]
	}
	if len(positional) == 0 {
		return "", nil, nil, errors.New("expected a file\n" + usage)
	}
	for _, a := range positional[1:] {
		if !strings.Contains(a, "=") {
			return "", nil, nil, fmt.Errorf("after the file, expected name=value to override a constant, got %q: one file at a time", a)
		}
		if _, _, err := eval.ParseOverride(a); err != nil {
			return "", nil, nil, fmt.Errorf("%s: %w", a, err)
		}
	}
	return positional[0], positional[1:], rest, nil
}

// askMissing asks for the value of each required constant that values
// does not have, and adds it.
func askMissing(ctx context.Context, p *engine.Program, values map[string]any, ask func(context.Context, string) (string, error)) error {
	for _, c := range p.Missing(values) {
		question := c.Name
		if c.Doc != "" {
			question += " (" + c.Doc + ")"
		}
		for {
			text, err := ask(ctx, question+": ")
			if err != nil {
				return fmt.Errorf("%s: %w", c.Name, err)
			}
			if strings.TrimSpace(text) == "" {
				continue // a value is required
			}
			if values[c.Name], err = p.Override(c.Name, text); err != nil {
				return err
			}
			break
		}
	}
	return nil
}

// runCmd runs a file. With a terminal, its prompts ask there (defops cli);
// without one, they take their defaults (defops run).
func runCmd(args []string, stdin io.Reader, stdout, stderr io.Writer, t *terminal) error {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	fs.SetOutput(stderr)
	vars := varFlags{}
	fs.Var(vars, "def", "override a constant from def:, name=value (repeatable); the same as name=value after the file")
	logger := logFlags(fs, stderr)
	path, overrides, rest, err := fileAndArgs(fs, args)
	if err != nil {
		return err
	}
	for _, o := range overrides {
		if err := vars.Set(o); err != nil {
			return err
		}
	}
	log, err := logger()
	if err != nil {
		return err
	}
	env := op.Env{Stdin: piped(stdin), Stdout: stdout, Stderr: stderr, Log: log, Args: rest}
	if t != nil {
		env.Prompts, env.Ask = op.PromptAsk, t.ask
	}
	p, err := newEngine(path, env).LoadFile(path)
	if err != nil {
		return err
	}
	logNotes(log, path, p.Notes)
	if len(rest) > 0 && p.ArgsConst() == "" {
		return fmt.Errorf("%s: no constant takes the arguments after --: declare one under def: as name=$@", path)
	}
	values := map[string]any{}
	for name, text := range vars {
		if values[name], err = p.Override(name, text); err != nil {
			return err
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if t != nil {
		// defops cli asks for the required constants not given
		if err := askMissing(ctx, p, values, t.ask); err != nil {
			return err
		}
	}
	s, err := p.Stream(values)
	if err != nil {
		return err
	}

	out := bufio.NewWriter(stdout)
	defer out.Flush()
	var werr error
	err = s(ctx, func(it stream.Item) bool {
		if it.Value == nil {
			return true
		}
		_, werr = fmt.Fprintln(out, eval.Text(it.Value))
		if werr == nil {
			werr = out.Flush() // stream output as it is produced
		}
		return werr == nil
	})
	if err != nil {
		return err
	}
	return werr
}

func listOps(reg *op.Registry, w io.Writer) {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	kind := op.Kind(-1)
	for _, d := range reg.Defs() {
		if d.Kind != kind {
			kind = d.Kind
			fmt.Fprintf(tw, "\n%s\n", strings.ToUpper(kind.String()))
		}
		var flags []string
		if d.Usage != "" {
			flags = append(flags, d.Input.String())
		}
		if d.Stateful {
			flags = append(flags, "stateful")
		}
		if d.ShortCircuit {
			flags = append(flags, "short-circuit")
		}
		tag := ""
		if len(flags) > 0 {
			tag = " [" + strings.Join(flags, ", ") + "]"
		}
		fmt.Fprintf(tw, "  %s: %s\t%s%s\n", d.Name, d.Usage, d.Doc, tag)
		for _, p := range d.Params {
			fmt.Fprintf(tw, "      %s\t%s\n", p.Name, p.Describe())
		}
	}
	tw.Flush()
}

// opsDocHeader opens docs/operations.md.
const opsDocHeader = `# DefOpS operations

The builtin operations, as ` + "`defops ops`" + ` lists them. This file is generated
from their definitions by ` + "`make docs`" + ` (` + "`defops ops -md`" + `): change the
definitions, not this file. [language.md](language.md) tells how they work
together.
`

// markdownOps writes the operations as Markdown: a section per kind, and
// one per operation with what it takes, what it does and its params.
func markdownOps(reg *op.Registry, w io.Writer) {
	fmt.Fprint(w, opsDocHeader)
	kind := op.Kind(-1)
	for _, d := range reg.Defs() {
		if d.Kind != kind {
			kind = d.Kind
			name := kind.String()
			fmt.Fprintf(w, "\n## %s\n", strings.ToUpper(name[:1])+name[1:])
		}
		fmt.Fprintf(w, "\n### %s\n\n", d.Name)
		usage := d.Name
		if d.Usage != "" {
			usage += ": " + d.Usage
		}
		fmt.Fprintf(w, "`%s`\n\n%s.\n", usage, mdText(upperFirst(d.Doc)))
		var facts []string
		if d.Usage != "" {
			facts = append(facts, "takes "+inputDoc(d.Input))
		}
		if d.LineParams() {
			facts = append(facts, "takes params on the - lines below it, name = <value>, one per line")
		}
		if d.Under != "" {
			facts = append(facts, "written only on a line indented directly below "+d.Under)
		}
		if d.Nested {
			facts = append(facts, "takes the steps indented below it")
		}
		if d.Stateful {
			facts = append(facts, "stateful: it needs more than the current item")
		}
		if d.ShortCircuit {
			facts = append(facts, "short-circuit: it may stop the steps before it early")
		}
		if d.Effects {
			facts = append(facts, "has effects: previews ask before running it")
		}
		if len(facts) > 0 {
			fmt.Fprintf(w, "\n%s.\n", mdText(upperFirst(strings.Join(facts, "; "))))
		}
		if len(d.Params) > 0 {
			fmt.Fprint(w, "\n| Param | Is |\n|---|---|\n")
			for _, p := range d.Params {
				fmt.Fprintf(w, "| `%s` | %s |\n", p.Name, strings.ReplaceAll(mdText(p.Describe()), "|", "\\|"))
			}
		}
	}
}

// inputDoc tells how an operation with Input in reads its text.
func inputDoc(in op.Input) string {
	switch in {
	case op.Values:
		return "values: literals or constants (def.<name>), split at ;"
	case op.Raw:
		return "raw text, taken as written"
	case op.Expression:
		return "an expression, evaluated per item"
	case op.Named:
		return "params, name = <value>"
	}
	return in.String()
}

// mdText escapes what Markdown would take for markup in plain text: a <
// would open an HTML tag.
func mdText(s string) string { return strings.ReplaceAll(s, "<", "\\<") }

func upperFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}
