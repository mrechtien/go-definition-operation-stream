package ops

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/mrechtien/go-definition-operation-stream/eval"
	"github.com/mrechtien/go-definition-operation-stream/op"
	"github.com/mrechtien/go-definition-operation-stream/stream"
)

// parser reads a text into the values it holds.
type parser func(text string) ([]any, error)

// buildParse builds fromJSON and fromYAML. Without values, they parse each
// item. With values, the text to parse is given: they emit what it holds,
// for each item they receive (at the start of a chain, once), so no source
// is needed before them. The given text is checked when the document
// loads.
func buildParse(format string, parse parser) func(op.Arg, op.Env) (stream.Stage, error) {
	return func(arg op.Arg, _ op.Env) (stream.Stage, error) {
		texts := arg.Elements()
		var given []any
		for _, t := range texts {
			vs, err := parse(t)
			if err != nil {
				return nil, fmt.Errorf("invalid %s: %w", format, err)
			}
			given = append(given, vs...)
		}
		return stream.FlatMap(func(_ context.Context, it stream.Item) stream.Stream {
			return func(ctx context.Context, yield func(stream.Item) bool) error {
				vs := given
				if len(texts) == 0 {
					var err error
					if vs, err = parse(eval.Text(it.Value)); err != nil {
						return fmt.Errorf("invalid %s: %w", format, err)
					}
				}
				for _, v := range vs {
					if !yield(it.With(v)) {
						return nil
					}
				}
				return nil
			}
		}), nil
	}
}

// parseJSON reads one JSON value.
func parseJSON(text string) ([]any, error) {
	var v any
	if err := json.Unmarshal([]byte(text), &v); err != nil {
		return nil, err
	}
	return []any{v}, nil
}

// parseYAML reads the documents of a YAML stream, one value each. Dates and
// times stay the text they are written as, and keys become strings, so the
// values are the same kinds JSON gives.
func parseYAML(text string) ([]any, error) {
	dec := yaml.NewDecoder(strings.NewReader(text))
	var out []any
	for {
		var doc yaml.Node
		err := dec.Decode(&doc)
		if errors.Is(err, io.EOF) {
			return out, nil
		}
		if err != nil {
			return nil, err
		}
		timestampsAsText(&doc)
		var v any
		if err := doc.Decode(&v); err != nil {
			return nil, err
		}
		out = append(out, stringKeys(v))
	}
}

func timestampsAsText(n *yaml.Node) {
	if n.Kind == yaml.ScalarNode && n.ShortTag() == "!!timestamp" {
		n.Tag = "!!str"
	}
	for _, c := range n.Content {
		timestampsAsText(c)
	}
}

// stringKeys turns the maps in v with keys other than strings, such as
// `1: x`, into maps with string keys.
func stringKeys(v any) any {
	switch v := v.(type) {
	case map[string]any:
		for k, e := range v {
			v[k] = stringKeys(e)
		}
		return v
	case map[any]any:
		m := make(map[string]any, len(v))
		for k, e := range v {
			m[eval.Text(k)] = stringKeys(e)
		}
		return m
	case []any:
		for i, e := range v {
			v[i] = stringKeys(e)
		}
		return v
	}
	return v
}
