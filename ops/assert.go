package ops

import (
	"context"
	"errors"

	"github.com/mrechtien/go-definition-operation-stream/op"
	"github.com/mrechtien/go-definition-operation-stream/stream"
)

func asserts() []op.Def {
	return []op.Def{
		{
			Name: "assert", Kind: op.Intermediate, Input: op.Named, Usage: `predicate = <expr>; message = "<text>"`,
			Doc: "check each item: if the predicate is true, the item passes on unchanged; if not, the run stops with the message",
			Params: []op.Param{
				{Name: "predicate", Type: op.Bool, Required: true, Doc: "an expression that must be true for the item: it.status == 200"},
				{Name: "message", Type: op.Text, Required: true, Doc: `what the run stops with, per item: "status {{it.status}} for {{it.url}}"`},
			},
			Build: buildAssert,
		},
	}
}

// AssertionError is the error a failed assert stops the run with: its
// message, as the document writes it.
type AssertionError struct{ Message string }

func (e *AssertionError) Error() string { return e.Message }

func buildAssert(arg op.Arg, _ op.Env) (stream.Stage, error) {
	p := arg.Params()
	predicate, message := p["predicate"], p["message"]
	if v, ok := predicate.Literal(); ok {
		if v == false {
			return nil, errors.New("predicate = false: it would stop every run")
		}
	}
	return stream.Map(func(ctx context.Context, it stream.Item) (stream.Item, error) {
		ok, err := predicate.Eval(ctx, it)
		if err != nil || ok == true {
			return it, err
		}
		msg, err := message.Eval(ctx, it)
		if err != nil {
			return it, err
		}
		return it, &AssertionError{Message: msg.(string)}
	}), nil
}
