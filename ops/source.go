package ops

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/mrechtien/fluent-shell-commands/eval"
	"github.com/mrechtien/fluent-shell-commands/op"
	"github.com/mrechtien/fluent-shell-commands/stream"
)

// Initiating operators run once for every item they receive; at the start of
// a chain that is once. The items they emit keep the ctx of the item they
// run for.
func sources() []op.Def {
	return []op.Def{
		{
			Name: "range", Kind: op.Initiating, Input: op.Values, Usage: "<from>..<to>[..<step>]",
			Doc:   "emit the integers from..to, both inclusive (computed bounds: map: 1..ctx.n, then flatten)",
			Build: buildRange,
		},
		{
			Name: "values", Kind: op.Initiating, Input: op.Values, Usage: "<v1>; <v2>; ...",
			Doc:   `emit each value: "strings", numbers, true/false, JSON lists and objects`,
			Build: buildValues,
		},
		{
			Name: "read", Kind: op.Initiating, Input: op.Values, Usage: "[path]",
			Doc:   "emit the content of a file as one string; without a path, the item is the path",
			Build: buildRead,
		},
		{
			Name: "exec", Kind: op.Initiating, Input: op.Raw, Effects: true, Usage: "<shell line>",
			Doc:   "run a shell line per item and emit its stdout; the item is its stdin, `it` and ctx values are in its environment",
			Build: buildExec,
		},
	}
}

func buildRange(arg op.Arg, _ op.Env) (stream.Stage, error) {
	s, err := oneArg(arg)
	if err != nil {
		return nil, err
	}
	s = eval.Unquote(s)
	parts := strings.Split(s, "..")
	if len(parts) != 2 && len(parts) != 3 {
		return nil, fmt.Errorf("expects <from>..<to> or <from>..<to>..<step>, got %q", s)
	}
	n := []int{0, 0, 1}
	for i, p := range parts {
		if n[i], err = strconv.Atoi(strings.TrimSpace(p)); err != nil {
			return nil, fmt.Errorf("range bound %q is not an integer (to compute bounds, use map: 1..ctx.n, then flatten)", p)
		}
	}
	from, to, step := n[0], n[1], n[2]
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
				if !yield(it.WithValue(i)) {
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
	values := make([]any, len(el))
	for i, e := range el {
		values[i] = eval.Literal(e)
	}
	return stream.FlatMap(func(_ context.Context, it stream.Item) stream.Stream {
		items := make([]stream.Item, len(values))
		for i, v := range values {
			items[i] = it.WithValue(v)
		}
		return stream.Items(items...)
	}), nil
}

func buildRead(arg op.Arg, env op.Env) (stream.Stage, error) {
	fixed, err := optArg(arg)
	if err != nil {
		return nil, err
	}
	fixed = eval.Unquote(fixed)
	return stream.Map(func(_ context.Context, it stream.Item) (stream.Item, error) {
		p := fixed
		if p == "" {
			p = eval.Text(it.Value)
		}
		if env.Dir != "" && !filepath.IsAbs(p) {
			p = filepath.Join(env.Dir, p)
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return it, err
		}
		return it.WithValue(string(data)), nil
	}), nil
}

func buildExec(arg op.Arg, env op.Env) (stream.Stage, error) {
	line, err := oneArg(arg)
	if err != nil {
		return nil, fmt.Errorf(`expects one shell line (write several lines as a """ block): %w`, err)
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
		return it.WithValue(strings.TrimSuffix(stdout.String(), "\n")), nil
	}), nil
}

// commandEnv is the process environment plus `it` and every ctx value, as
// text: a shell line reads them as "$it" and "$name", and the shell does the
// quoting.
func commandEnv(ctx context.Context, it stream.Item) []string {
	env := os.Environ()
	for name, v := range eval.Context(ctx, it) {
		env = append(env, name+"="+eval.Text(v))
	}
	return append(env, eval.It+"="+eval.Text(it.Value))
}
