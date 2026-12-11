package ops

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/mrechtien/go-defops/eval"
	"github.com/mrechtien/go-defops/op"
	"github.com/mrechtien/go-defops/stream"
)

// The ways exec gives what a command writes (param output).
const (
	outStdout = "stdout" // the item becomes stdout
	outFull   = "full"   // the item becomes {status, stdout, stderr}
	outPass   = "pass"   // the output goes on as written; the item stays
)

func execDef() op.Def {
	return op.Def{
		Name: "exec", Kind: op.Initiating, Arity: op.OneValue, Input: op.Raw, Shell: true, Effects: true, Usage: "<shell line>",
		Doc: "run a shell line per item and emit its stdout; the item is its stdin, $it, $ctx_<name>, $def_<name> and params are in its environment",
		Params: []op.Param{
			{Name: "args", Type: op.List, Doc: `the shell line's "$@", one argument per element, never split: ["--link-dest=" + dir, def.src]`},
			{Name: "ok", Type: op.List, Default: "[0]", Doc: "the exit codes that count as success; any other stops the run"},
			{Name: "output", Type: op.Text, Default: `"stdout"`, Choices: []string{outStdout, outFull, outPass},
				Doc: "stdout: the item becomes stdout; full: {status, stdout, stderr}; pass: stdout and stderr go on as written, and the item passes on unchanged"},
			{Name: "stdin", Type: op.Any, Doc: `what the command reads, as text; by default the item (in a sidechain, what flows there); "" for nothing`},
			{Name: "timeout", Type: op.Duration, Doc: `how long the command may run, such as "5m"; past it, the command is stopped and the run fails`},
		},
		Build: buildExec,
	}
}

// command is a use of exec, worked out for one item.
type command struct {
	line    string
	args    []string
	hasArgs bool
	ok      []int
	output  string
	stdin   *string
	timeout time.Duration
}

func buildExec(arg op.Arg, env op.Env) (stream.Stage, error) {
	line, err := oneArg(arg)
	if err != nil {
		return nil, fmt.Errorf(`expects one shell line (write several lines as a ''' block): %w`, err)
	}
	params := arg.Params()
	return stream.Map(func(ctx context.Context, it stream.Item) (stream.Item, error) {
		c, err := commandFor(ctx, it, line, params)
		if err != nil {
			return it, err
		}
		v, err := c.run(ctx, it, env)
		if err != nil {
			return it, err
		}
		return it.With(v), nil
	}), nil
}

// commandFor works out the params for it.
func commandFor(ctx context.Context, it stream.Item, line string, params map[string]op.Value) (*command, error) {
	c := &command{line: line, output: outStdout, ok: []int{0}}
	v := map[string]any{}
	for name, p := range params {
		x, err := p.Eval(ctx, it)
		if err != nil {
			return nil, err
		}
		v[name] = x
	}
	if args, ok := v["args"].([]any); ok {
		c.hasArgs = true
		for _, a := range args {
			c.args = append(c.args, eval.Text(a))
		}
	}
	if codes, ok := v["ok"].([]any); ok {
		c.ok = c.ok[:0]
		for _, x := range codes {
			n, whole := wholeNumber(x)
			if !whole || n < 0 || n > 255 {
				return nil, fmt.Errorf("param ok: expected exit codes, whole numbers from 0 to 255, got %s", eval.Describe(x))
			}
			c.ok = append(c.ok, n)
		}
	}
	if out, ok := v["output"].(string); ok {
		c.output = out
	}
	if in, given := v["stdin"]; given && in != nil {
		s := eval.Text(in)
		c.stdin = &s
	} else if !given && it.Value != nil {
		s := eval.Text(it.Value)
		c.stdin = &s
	}
	c.timeout, _ = v["timeout"].(time.Duration)
	return c, nil
}

// wholeNumber returns x as an int if it is a whole number.
func wholeNumber(x any) (int, bool) {
	switch n := x.(type) {
	case int:
		return n, true
	case int64:
		return int(n), true
	case float64:
		if n == math.Trunc(n) && math.Abs(n) < 1<<31 {
			return int(n), true
		}
	}
	return 0, false
}

// run runs the command for it and returns the value the item goes on
// with.
func (c *command) run(ctx context.Context, it stream.Item, env op.Env) (any, error) {
	if c.timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, c.timeout)
		defer cancel()
	}
	argv := append(append([]string{}, env.Shell...), c.line)
	if c.hasArgs {
		argv = append(append(argv, "defops"), c.args...) // $0, then "$@"
	}
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Dir = env.Dir
	cmd.Env = commandEnv(ctx, it)
	if c.stdin != nil {
		cmd.Stdin = strings.NewReader(*c.stdin)
	}
	var stdout, stderr bytes.Buffer
	switch c.output {
	case outPass:
		cmd.Stdout, cmd.Stderr = writerOr(env.Stdout), env.Stderr
	case outFull:
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
	default:
		cmd.Stdout, cmd.Stderr = &stdout, env.Stderr
	}
	status, err := exitStatus(cmd.Run())
	switch {
	case c.timeout > 0 && errors.Is(ctx.Err(), context.DeadlineExceeded):
		return nil, fmt.Errorf("command %q: stopped after the timeout of %s", c.line, c.timeout)
	case err != nil:
		return nil, fmt.Errorf("command %q: %w", c.line, err)
	case !slices.Contains(c.ok, status):
		msg := fmt.Sprintf("command %q: exit status %d", c.line, status)
		if len(c.ok) > 1 || c.ok[0] != 0 {
			msg += fmt.Sprintf(", not one of ok = %v", c.ok)
		}
		if e := strings.TrimSpace(stderr.String()); e != "" {
			msg += ": " + shorten(e, 300)
		}
		return nil, errors.New(msg)
	}
	switch c.output {
	case outPass:
		return it.Value, nil
	case outFull:
		return map[string]any{"status": status, "stdout": trimNewline(stdout.String()), "stderr": trimNewline(stderr.String())}, nil
	}
	return trimNewline(stdout.String()), nil
}

// exitStatus returns the exit code of a command that ran to its end,
// whatever it is, or the error that kept it from that: it did not start,
// or a signal stopped it.
func exitStatus(err error) (int, error) {
	if err == nil {
		return 0, nil
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() >= 0 {
		return exit.ExitCode(), nil
	}
	return -1, err
}

// trimNewline removes a single trailing newline, as a shell's $(...)
// removes them.
func trimNewline(s string) string { return strings.TrimSuffix(s, "\n") }

// shorten cuts s to about n bytes, marking the cut.
func shorten(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

func writerOr(w io.Writer) io.Writer {
	if w == nil {
		return io.Discard
	}
	return w
}
