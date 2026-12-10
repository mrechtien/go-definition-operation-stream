package ops

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/mrechtien/go-defops/eval"
	"github.com/mrechtien/go-defops/op"
	"github.com/mrechtien/go-defops/stream"
)

// Initiating operations run once for every item they receive; at the start of
// a chain that is once. The items they emit keep the ctx of the item they
// run for.
func sources() []op.Def {
	return []op.Def{
		{
			Name: "range", Kind: op.Initiating, Arity: op.OneValue, Many: op.Always, Input: op.Values, Usage: "<from>..<to>[..<step>]",
			Doc:   "emit the integers from..to, both inclusive; a bound or the step may be a constant: 1..def.n",
			Build: buildRange,
		},
		{
			Name: "values", Kind: op.Initiating, Input: op.Values, Many: severalGiven, Usage: "<v1>; <v2>; ...",
			Doc:   `emit each value: "strings", numbers, true/false, JSON lists and objects, or def.<name>, a constant`,
			Build: buildValues,
		},
		{
			Name: "read", Kind: op.Initiating, Input: op.Named, Many: readsParts, Usage: `path = "<file>"; <param> = <value> ...`,
			Doc: "emit a file's content as one string, one item per line, or one item per separated part",
			Params: []op.Param{
				{Name: "path", Type: op.Text, Default: "it", Doc: "the file, relative to the document's folder; by default the item is the path"},
				{Name: "lines", Type: op.Bool, Default: "false", Doc: "one item per line (\\n or \\r\\n)"},
				{Name: "separator", Type: op.Text, Doc: `one item per part separated by it; a final separator adds no empty part`},
			},
			Build: buildRead,
		},
		{
			Name: "exec", Kind: op.Initiating, Arity: op.OneValue, Input: op.Raw, Shell: true, Effects: true, Usage: "<shell line>",
			Doc:   "run a shell line per item and emit its stdout; the item is its stdin, $it, $ctx_<name>, $def_<name> and params are in its environment",
			Build: buildExec,
		},
	}
}

func buildRange(arg op.Arg, _ op.Env) (stream.Stage, error) {
	s, err := oneArg(arg)
	if err != nil {
		return nil, err
	}
	parts := strings.Split(s, "..")
	if len(parts) != 2 && len(parts) != 3 {
		return nil, fmt.Errorf("expects <from>..<to> or <from>..<to>..<step>, got %q", s)
	}
	terms := make([]term, len(parts))
	for i, p := range parts {
		if terms[i], err = whole(p); err != nil {
			return nil, fmt.Errorf("range bound: %w", err)
		}
	}
	return withTerms(terms, func(v []any) (stream.Stage, error) {
		n := []int{0, 0, 1}
		for i, x := range v {
			var err error
			if n[i], err = toInt(x); err != nil {
				return nil, fmt.Errorf("range bound: %w", err)
			}
		}
		return rangeOf(n[0], n[1], n[2])
	})
}

// rangeOf emits the integers from..to, both inclusive, every step.
func rangeOf(from, to, step int) (stream.Stage, error) {
	if step <= 0 {
		return nil, fmt.Errorf("step must be positive, got %d", step)
	}
	if from > to {
		step = -step
	}
	return stream.FlatMap(func(_ context.Context, it stream.Item) stream.Stream {
		return func(ctx context.Context, yield func(stream.Item) bool) error {
			for i := from; (step > 0 && i <= to) || (step < 0 && i >= to); i += step {
				if err := ctx.Err(); err != nil {
					return err
				}
				if !yield(it.With(i)) {
					return nil
				}
			}
			return nil
		}
	}), nil
}

func buildValues(arg op.Arg, _ op.Env) (stream.Stage, error) {
	el, err := args(arg, 1, -1)
	if err != nil {
		return nil, err
	}
	terms, err := parseTerms(el)
	if err != nil {
		return nil, err
	}
	return withTerms(terms, func(values []any) (stream.Stage, error) {
		return stream.FlatMap(func(_ context.Context, it stream.Item) stream.Stream {
			items := make([]stream.Item, len(values))
			for i, v := range values {
				items[i] = it.With(v)
			}
			return stream.Items(items...)
		}), nil
	})
}

// readsParts is read's Def.Many: split into lines or parts, a file gives
// several items.
func readsParts(arg op.Arg) bool {
	p := arg.Params()
	if _, sep := p["separator"]; sep {
		return true
	}
	lines, given := p["lines"]
	if !given {
		return false
	}
	on, literal := lines.Literal()
	return !literal || on != false
}

func buildRead(arg op.Arg, env op.Env) (stream.Stage, error) {
	params := arg.Params()
	if _, hasSep := params["separator"]; hasSep {
		if on, _ := params["lines"].Literal(); on == true {
			return nil, fmt.Errorf("lines and separator exclude each other")
		}
	}
	return stream.FlatMap(func(_ context.Context, it stream.Item) stream.Stream {
		return func(ctx context.Context, yield func(stream.Item) bool) error {
			if it.Value == nil && params["path"].String() == "it" {
				return fmt.Errorf(`expects path = "<file>", or an item that is the path`)
			}
			path, err := params["path"].Eval(ctx, it)
			if err != nil {
				return err
			}
			split, err := readSplit(ctx, it, params)
			if err != nil {
				return err
			}
			p := path.(string)
			if env.Dir != "" && !filepath.IsAbs(p) {
				p = filepath.Join(env.Dir, p)
			}
			f, err := os.Open(p)
			if err != nil {
				return err
			}
			defer f.Close()
			if err := emitParts(ctx, it, f, split, yield); err != nil {
				return fmt.Errorf("%s: %w", p, err)
			}
			return nil
		}
	}), nil
}

// emitParts emits what r holds, as items with it's names: all of it as one
// string if split is nil, otherwise one item per part, read part by part,
// so a short-circuit downstream stops reading.
func emitParts(ctx context.Context, it stream.Item, r io.Reader, split bufio.SplitFunc, yield func(stream.Item) bool) error {
	if split == nil {
		data, err := io.ReadAll(r)
		if err != nil {
			return err
		}
		yield(it.With(string(data)))
		return nil
	}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), maxReadPart)
	sc.Split(split)
	for sc.Scan() {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !yield(it.With(sc.Text())) {
			return nil
		}
	}
	return sc.Err()
}

// maxReadPart is the largest line or part read accepts.
const maxReadPart = 256 << 20

// readSplit returns how read splits a file per its params; nil means not
// at all.
func readSplit(ctx context.Context, it stream.Item, params map[string]op.Value) (bufio.SplitFunc, error) {
	lines, err := params["lines"].Eval(ctx, it)
	if err != nil {
		return nil, err
	}
	sepParam, hasSep := params["separator"]
	if !hasSep {
		if lines == true {
			return bufio.ScanLines, nil // also drops the \r of \r\n
		}
		return nil, nil
	}
	if lines == true {
		return nil, fmt.Errorf("lines and separator exclude each other")
	}
	sep, err := sepParam.Eval(ctx, it)
	if err != nil {
		return nil, err
	}
	if sep == "" {
		return nil, fmt.Errorf("param separator: expected a non-empty string")
	}
	return splitOn([]byte(sep.(string))), nil
}

// splitOn splits at every occurrence of sep. A separator at the very end
// does not start another, empty part.
func splitOn(sep []byte) bufio.SplitFunc {
	return func(data []byte, atEOF bool) (int, []byte, error) {
		if i := bytes.Index(data, sep); i >= 0 {
			return i + len(sep), data[:i], nil
		}
		if atEOF && len(data) > 0 {
			return len(data), data, nil
		}
		return 0, nil, nil
	}
}

func buildExec(arg op.Arg, env op.Env) (stream.Stage, error) {
	line, err := oneArg(arg)
	if err != nil {
		return nil, fmt.Errorf(`expects one shell line (write several lines as a ''' block): %w`, err)
	}
	return stream.Map(func(ctx context.Context, it stream.Item) (stream.Item, error) {
		argv := append(append([]string{}, env.Shell...), line)
		cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
		cmd.Dir = env.Dir
		cmd.Env = commandEnv(ctx, it)
		if it.Value != nil {
			cmd.Stdin = strings.NewReader(eval.Text(it.Value))
		}
		var stdout bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = env.Stderr
		if err := cmd.Run(); err != nil {
			return it, fmt.Errorf("command %q: %w", line, err)
		}
		return it.With(strings.TrimSuffix(stdout.String(), "\n")), nil
	}), nil
}

// commandEnv is the process environment plus `it`, every ctx value, every
// constant and the params, as text: a shell line reads them as "$it",
// "$ctx_name", "$def_name" and "$param", and the shell does the quoting.
func commandEnv(ctx context.Context, it stream.Item) []string {
	env := os.Environ()
	for name, v := range eval.DefsOf(ctx) {
		env = append(env, eval.ShellDefs+name+"="+eval.Text(v))
	}
	for name, v := range eval.CtxOf(ctx).Map() {
		env = append(env, eval.ShellCtx+name+"="+eval.Text(v))
	}
	// params, the names of the item and in a sidechain what flows there,
	// each with the fields of a map, like it
	for name, v := range eval.NamesOf(ctx, it) {
		env = withFields(env, name, v)
	}
	return withFields(env, eval.It, eval.ItOf(ctx, it))
}

// withFields adds name=v to env and, if v is a map, name_<field> for each
// field whose name a shell can read.
func withFields(env []string, name string, v any) []string {
	env = append(env, name+"="+eval.Text(v))
	if m, ok := v.(map[string]any); ok {
		for field, fv := range m {
			if shellName.MatchString(field) {
				env = append(env, name+"_"+field+"="+eval.Text(fv))
			}
		}
	}
	return env
}

var shellName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
