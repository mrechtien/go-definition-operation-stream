package ops

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/mrechtien/go-definition-operation-stream/eval"
	"github.com/mrechtien/go-definition-operation-stream/op"
	"github.com/mrechtien/go-definition-operation-stream/stream"
)

func writes() []op.Def {
	return []op.Def{{
		Name: "write", Kind: op.Intermediate, Input: op.Named, Effects: true, Usage: `path = "<file>"; <param> = <value> ...`,
		Doc: "write each item to a file, as read reads it: the file is the item, or one line or one separated part per item; the item passes on unchanged",
		Params: []op.Param{
			{Name: "path", Type: op.Text, Required: true, Doc: `the file, relative to the document's folder; it may be computed per item: "{{it.name}}.json"`},
			{Name: "lines", Type: op.Bool, Default: "false", Doc: "one line per item: the first item of a run starts the file afresh, the others are added, each ending with \\n"},
			{Name: "separator", Type: op.Text, Doc: "one part per item, separated by it: the first item of a run starts the file afresh, the others are added after it; no separator at the end"},
		},
		Build: buildWrite,
	}}
}

// written records the files a run has started, by path: lines and parts
// go on after those of earlier items, in this step or another, and in the
// sub-chains that run per item.
type written struct {
	mu      sync.Mutex
	started map[string]bool
}

type writtenKey struct{}

// buildWrite writes each item's text: the whole file, a line or a part.
// A file is opened for each item, so nothing stays open between them.
func buildWrite(arg op.Arg, env op.Env) (stream.Stage, error) {
	params := arg.Params()
	if _, hasSep := params["separator"]; hasSep {
		if on, _ := params["lines"].Literal(); on == true {
			return nil, errors.New("lines and separator exclude each other")
		}
	}
	return stream.Map(func(ctx context.Context, it stream.Item) (stream.Item, error) {
		path, err := params["path"].Eval(ctx, it)
		if err != nil {
			return it, err
		}
		p, ok := path.(string)
		if !ok || p == "" {
			return it, fmt.Errorf("param path: expected a file name, got %s", eval.Text(path))
		}
		if env.Dir != "" && !filepath.IsAbs(p) {
			p = filepath.Join(env.Dir, p)
		}
		lines, err := params["lines"].Eval(ctx, it)
		if err != nil {
			return it, err
		}
		text := []byte(eval.Text(it.Value))
		var sep []byte
		switch sepParam, hasSep := params["separator"]; {
		case hasSep && lines == true:
			return it, errors.New("lines and separator exclude each other")
		case hasSep:
			s, err := sepParam.Eval(ctx, it)
			if err != nil {
				return it, err
			}
			if s == "" {
				return it, errors.New("param separator: expected a non-empty string")
			}
			sep = []byte(eval.Text(s))
		case lines == true:
			text = append(text, '\n')
		default:
			return it, os.WriteFile(p, text, 0o644) // the item is the file
		}
		w := op.RunValue(ctx, writtenKey{}, func() any { return &written{started: map[string]bool{}} }).(*written)
		w.mu.Lock()
		defer w.mu.Unlock()
		flags := os.O_WRONLY | os.O_CREATE | os.O_APPEND
		if !w.started[p] {
			flags = os.O_WRONLY | os.O_CREATE | os.O_TRUNC
		} else if sep != nil {
			text = append(bytes.Clone(sep), text...)
		}
		f, err := os.OpenFile(p, flags, 0o644)
		if err != nil {
			return it, err
		}
		_, err = f.Write(text)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err == nil {
			w.started[p] = true
		}
		return it, err
	}), nil
}
