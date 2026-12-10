package ops

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/mrechtien/go-definition-operation-stream/eval"
	"github.com/mrechtien/go-definition-operation-stream/op"
	"github.com/mrechtien/go-definition-operation-stream/stream"
)

func parallelOps() []op.Def {
	return []op.Def{
		{
			Name: "parallel", Kind: op.Intermediate, Input: op.Named, Nested: true, Until: "gather", Usage: `[lanes = <n>]; [receivers = "single" | "all"]`,
			Doc: "run the steps after it, up to gather, in lanes at once, each item in one of them; with steps indented below it, each is a branch followed by the steps up to gather, and every branch gets every item (all) or each item goes to one of them (single)",
			Params: []op.Param{
				{Name: "lanes", Type: op.Number, Doc: "how many lanes run at once, a literal; with branches, their number (or 1: one branch after the other)"},
				{Name: "receivers", Type: op.Text, Choices: []string{string(all), string(single)}, Doc: "with branches, which get an item: all (the default) or a single one, a literal; without branches, each item goes to one lane"},
			},
			Build: buildParallel,
		},
		{
			Name: "gather", Kind: op.Intermediate, Arity: op.NoValues,
			Doc:   "end the block of the parallel above: what its lanes emit goes on as one stream, in no particular order",
			Build: func(arg op.Arg, _ op.Env) (stream.Stage, error) { return stream.Identity(), noArg(arg) },
		},
	}
}

// receivers says which lanes get an item.
type receivers string

const (
	single receivers = "single" // one lane, the first free one
	all    receivers = "all"    // every lane
)

func buildParallel(arg op.Arg, _ op.Env) (stream.Stage, error) {
	n, mode := 0, receivers("")
	if v, ok, err := fixedParam(arg, "lanes"); err != nil {
		return nil, err
	} else if ok {
		k, whole := v.(int)
		if !whole || k <= 0 {
			return nil, fmt.Errorf("param lanes: expected a whole number > 0, got %v", v)
		}
		n = k
	}
	if v, ok, err := fixedParam(arg, "receivers"); err != nil {
		return nil, err
	} else if ok {
		mode = receivers(v.(string))
	}
	branches, err := arg.Branches()
	if err != nil {
		return nil, err
	}
	rest, err := arg.Rest()
	if err != nil {
		return nil, err
	}
	if len(branches) == 0 {
		if mode == all {
			return nil, op.Pending(errors.New(`receivers = "all" gives every item to every branch, but there are no branches indented below it`))
		}
		if n == 0 {
			return nil, op.Pending(errors.New("expects the number of lanes (parallel: lanes = 4), or branches indented below it"))
		}
		if n == 1 {
			return oneLane(rest), nil
		}
		lanes := make([]stream.Stage, n)
		for i := range lanes {
			lanes[i] = rest
		}
		return lanesOf(lanes, true), nil
	}
	if n != 0 && n != 1 && n != len(branches) {
		return nil, op.Pending(fmt.Errorf("has %d branches indented below it, so it runs %d lanes: leave out lanes, or give lanes = 1 to run the branches one after the other", len(branches), len(branches)))
	}
	lanes := make([]stream.Stage, len(branches))
	for i, b := range branches {
		lanes[i] = stream.Pipe(b, rest)
	}
	if n == 1 {
		return oneByOne(lanes, mode == single), nil
	}
	return lanesOf(lanes, mode == single), nil
}

// handoff is an item given to a lane, with the ctx of the chain as it was
// when the item came: the lane works on a copy of it.
type handoff struct {
	it  stream.Item
	ctx *eval.Context
}

// laneSource is a lane's input: the items handed to it. Before the lane
// gets one, its ctx (own) takes the item's.
func laneSource(own *eval.Context, next func(ctx context.Context) (handoff, bool, error)) stream.Stream {
	return func(ctx context.Context, yield func(stream.Item) bool) error {
		for {
			h, ok, err := next(ctx)
			if err != nil || !ok {
				return err
			}
			own.Reset(h.ctx)
			if !yield(h.it) {
				return nil
			}
		}
	}
}

// oneLane runs lane on the items as they come, without other goroutines,
// but like a lane: with the ctx copied per item.
func oneLane(lane stream.Stage) stream.Stage {
	return func(in stream.Stream) stream.Stream {
		return func(ctx context.Context, yield func(stream.Item) bool) error {
			own := eval.NewContext(nil)
			src := func(_ context.Context, y func(stream.Item) bool) error {
				return in(ctx, func(it stream.Item) bool {
					own.Reset(eval.CtxOf(ctx).Copy())
					return y(it)
				})
			}
			return lane(src)(eval.WithCtx(ctx, own), yield)
		}
	}
}

// oneByOne runs the lanes one after the other: the items are held until the
// input ends. Each lane gets all of them, or with single, every so many: the
// first lane the first item, the second the second, and so on.
func oneByOne(lanes []stream.Stage, single bool) stream.Stage {
	return func(in stream.Stream) stream.Stream {
		return func(ctx context.Context, yield func(stream.Item) bool) error {
			var held []handoff
			err := in(ctx, func(it stream.Item) bool {
				held = append(held, handoff{it, eval.CtxOf(ctx).Copy()})
				return true
			})
			if err != nil {
				return err
			}
			more := true
			for k, lane := range lanes {
				own := eval.NewContext(nil)
				i, step := 0, 1
				if single {
					i, step = k, len(lanes)
				}
				src := laneSource(own, func(context.Context) (handoff, bool, error) {
					if i >= len(held) {
						return handoff{}, false, nil
					}
					i += step
					return held[i-step], true, nil
				})
				err := lane(src)(eval.WithCtx(ctx, own), func(it stream.Item) bool {
					more = yield(it)
					return more
				})
				if err != nil || !more {
					return err
				}
			}
			return nil
		}
	}
}

// lanesOf runs the lanes at once, each in a goroutine. With spread, each
// item goes to one lane, the first that takes it; otherwise every item
// goes to every lane. What the lanes emit goes on in the order it comes.
// The steps before and after run in the calling goroutine, so only it uses
// the chain's ctx; each lane works on a copy per item.
func lanesOf(lanes []stream.Stage, spread bool) stream.Stage {
	return func(in stream.Stream) stream.Stream {
		return func(parent context.Context, yield func(stream.Item) bool) error {
			ctx, cancel := context.WithCancel(parent)
			defer cancel()

			inputs := make([]chan handoff, len(lanes))
			done := make([]chan struct{}, len(lanes))
			shared := make(chan handoff)
			for i := range lanes {
				inputs[i] = shared
				if !spread {
					inputs[i] = make(chan handoff)
				}
				done[i] = make(chan struct{})
			}
			out := make(chan stream.Item)

			var mu sync.Mutex
			var failed error
			var wg sync.WaitGroup
			for i, lane := range lanes {
				own := eval.NewContext(nil)
				src := laneSource(own, func(ctx context.Context) (handoff, bool, error) {
					select {
					case h, ok := <-inputs[i]:
						return h, ok, nil
					case <-ctx.Done():
						return handoff{}, false, ctx.Err()
					}
				})
				wg.Add(1)
				go func() {
					defer wg.Done()
					defer close(done[i])
					err := lane(src)(eval.WithCtx(ctx, own), func(it stream.Item) bool {
						select {
						case out <- it:
							return true
						case <-ctx.Done():
							return false
						}
					})
					if err != nil && ctx.Err() == nil {
						// the first failure; the ones it causes are not
						mu.Lock()
						if failed == nil {
							failed = err
						}
						mu.Unlock()
						cancel()
					}
				}()
			}
			go func() {
				wg.Wait()
				close(out)
			}()

			stopped := false // downstream wants no more
			emit := func(it stream.Item) {
				if !stopped && !yield(it) {
					stopped = true
					cancel()
				}
			}
			targets := inputs
			if spread {
				targets = inputs[:1]
			}
			fed := in(ctx, func(it stream.Item) bool {
				h := handoff{it, eval.CtxOf(ctx).Copy()}
				for i, ch := range targets {
					var laneDone chan struct{} // a lane that ended takes no more
					if !spread {
						laneDone = done[i]
					}
					for sent := false; !sent; {
						select {
						case ch <- h:
							sent = true
						case <-laneDone:
							sent = true
						case o, ok := <-out:
							if !ok {
								return false // every lane ended
							}
							if emit(o); stopped {
								return false
							}
						case <-ctx.Done():
							return false
						}
					}
				}
				return true
			})
			if spread {
				close(shared)
			} else {
				for _, ch := range inputs {
					close(ch)
				}
			}
			if fed != nil && ctx.Err() == nil {
				cancel() // the input failed: the lanes stop too
			}
			for o := range out {
				emit(o)
			}

			mu.Lock()
			defer mu.Unlock()
			switch {
			case failed != nil:
				return failed
			case parent.Err() != nil:
				return parent.Err()
			case stopped:
				return nil
			case fed != nil && !errors.Is(fed, context.Canceled):
				return fed
			}
			return nil
		}
	}
}
