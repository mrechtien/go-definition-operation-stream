package ops

import (
	"context"
	"fmt"
	"math/rand/v2"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/mrechtien/fluent-shell-commands/eval"
	"github.com/mrechtien/fluent-shell-commands/op"
	"github.com/mrechtien/fluent-shell-commands/stream"
)

// Operations that steer the run: pause it, or repeat it.
func flow() []op.Def {
	return []op.Def{
		{
			Name: "pause", Kind: op.Intermediate, Arity: op.OneValue, Input: op.Values, Usage: "<ms> | <min>..<max>",
			Doc:   "wait before passing each item on: so many milliseconds, or a random number of them from min to max",
			Build: buildPause,
		},
		{
			Name: "repeatIf", Kind: op.Intermediate, Input: op.Expression, Usage: "<expr>; max=<n> and/or timeout=<ms>",
			Doc:   "if the expression is true for an item, stop the run and run the chain again from its start, with a fresh ctx; at most max times, or until timeout ms after the first run started. Other items pass on",
			Build: buildRepeatIf,
		},
	}
}

func buildPause(arg op.Arg, _ op.Env) (stream.Stage, error) {
	s, err := oneArg(arg)
	if err != nil {
		return nil, err
	}
	from, to, err := pauseRange(eval.Unquote(s))
	if err != nil {
		return nil, err
	}
	return stream.Map(func(ctx context.Context, it stream.Item) (stream.Item, error) {
		ms := from
		if to > from {
			ms += rand.IntN(to - from + 1)
		}
		if ms == 0 {
			return it, nil
		}
		t := time.NewTimer(time.Duration(ms) * time.Millisecond)
		defer t.Stop()
		select {
		case <-t.C:
			return it, nil
		case <-ctx.Done():
			return it, ctx.Err()
		}
	}), nil
}

// pauseRange reads "<ms>" or "<min>..<max>".
func pauseRange(s string) (from, to int, err error) {
	lo, hi, isRange := strings.Cut(s, "..")
	if from, err = millis(lo); err != nil {
		return 0, 0, err
	}
	if !isRange {
		return from, from, nil
	}
	if to, err = millis(hi); err != nil {
		return 0, 0, err
	}
	if to < from {
		return 0, 0, fmt.Errorf("expects <min>..<max> with min <= max, got %q", s)
	}
	return from, to, nil
}

func millis(s string) (int, error) {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil || n < 0 {
		return 0, fmt.Errorf("expects milliseconds, a whole number >= 0, or <min>..<max>, got %q", s)
	}
	return n, nil
}

// repeatOption matches a max=… or timeout=… after the expression.
var repeatOption = regexp.MustCompile(`^\s*(max|timeout)\s*=\s*(\S*)\s*$`)

func buildRepeatIf(arg op.Arg, _ op.Env) (stream.Stage, error) {
	el := arg.Elements()
	if len(el) == 0 || strings.TrimSpace(el[0]) == "" {
		return nil, fmt.Errorf("expects an expression, then max=<n> and/or timeout=<ms>")
	}
	// the options follow the expression after ;, or on - lines
	parts := strings.Split(el[0], ";")
	n := len(parts)
	for n > 1 && repeatOption.MatchString(parts[n-1]) {
		n--
	}
	src := strings.Join(parts[:n], ";")
	opts := append(parts[n:], el[1:]...)
	e, err := eval.Compile(src)
	if err != nil {
		return nil, err
	}
	r := op.RepeatError{At: arg.Pos()}
	seen := map[string]bool{}
	for _, o := range opts {
		m := repeatOption.FindStringSubmatch(o)
		if m == nil {
			return nil, fmt.Errorf("expects max=<n> or timeout=<ms> after the expression, got %q", strings.TrimSpace(o))
		}
		name, value := m[1], m[2]
		if seen[name] {
			return nil, fmt.Errorf("%s is given twice", name)
		}
		seen[name] = true
		v, err := strconv.Atoi(value)
		if err != nil || v <= 0 {
			return nil, fmt.Errorf("%s expects a whole number > 0, got %q", name, value)
		}
		if name == "max" {
			r.Max = v
		} else {
			r.Timeout = time.Duration(v) * time.Millisecond
		}
	}
	if r.Max == 0 && r.Timeout == 0 {
		return nil, fmt.Errorf("needs max=<n> or timeout=<ms> (or both), so it cannot repeat forever")
	}
	return stream.Map(func(ctx context.Context, it stream.Item) (stream.Item, error) {
		again, err := e.Bool(ctx, it)
		if err != nil {
			return it, err
		}
		if again {
			repeat := r
			return it, &repeat
		}
		return it, nil
	}), nil
}
