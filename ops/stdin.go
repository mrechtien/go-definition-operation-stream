package ops

import (
	"context"
	"errors"
	"sync"

	"github.com/mrechtien/go-defops/op"
	"github.com/mrechtien/go-defops/stream"
)

func stdins() []op.Def {
	return []op.Def{{
		Name: "stdin", Kind: op.Initiating, Input: op.Named, Many: readsParts, Usage: `[lines = true | separator = "<text>"]`,
		Doc: "emit what is piped into defops run or cli, as one string, one item per line, or one item per separated part; a run reads it once",
		Params: []op.Param{
			{Name: "lines", Type: op.Bool, Default: "false", Doc: "one item per line (\\n or \\r\\n)"},
			{Name: "separator", Type: op.Text, Doc: `one item per part separated by it; a final separator adds no empty part`},
		},
		Build: buildStdin,
	}}
}

// errNoStdin is what stdin fails with where nothing is piped in.
var errNoStdin = errors.New("nothing is piped in here: pipe data into defops run (… | defops run file.dos), or read a file with read")

// stdinRead marks the run that read stdin: it can be read only once.
type stdinRead struct{ sync.Once }

type stdinKey struct{}

func buildStdin(arg op.Arg, env op.Env) (stream.Stage, error) {
	params := arg.Params()
	if _, hasSep := params["separator"]; hasSep {
		if on, _ := params["lines"].Literal(); on == true {
			return nil, errors.New("lines and separator exclude each other")
		}
	}
	return stream.FlatMap(func(_ context.Context, it stream.Item) stream.Stream {
		return func(ctx context.Context, yield func(stream.Item) bool) error {
			if env.Stdin == nil {
				return errNoStdin
			}
			first := false
			op.RunValue(ctx, stdinKey{}, func() any { return &stdinRead{} }).(*stdinRead).Do(func() { first = true })
			if !first {
				return errors.New("what is piped in was read already in this run: read it once, at the start of the chain")
			}
			split, err := readSplit(ctx, it, params)
			if err != nil {
				return err
			}
			return emitParts(ctx, it, env.Stdin, split, yield)
		}
	}), nil
}
