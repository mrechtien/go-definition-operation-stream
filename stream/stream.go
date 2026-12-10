package stream

import "context"

// Stream is a lazy, pull-on-demand sequence of items. Running it pushes items
// to yield one by one; when yield returns false the stream stops early
// (short-circuit) and returns nil. A stream holds no state between runs, so it
// can be run any number of times.
type Stream func(ctx context.Context, yield func(Item) bool) error

// Stage turns one stream into another. Every operation - source,
// intermediate or aggregate - is a Stage, which makes them freely composable.
type Stage func(in Stream) Stream

// Empty is a stream without items.
func Empty() Stream {
	return func(context.Context, func(Item) bool) error { return nil }
}

// Items is a stream of the given items.
func Items(items ...Item) Stream {
	return func(ctx context.Context, yield func(Item) bool) error {
		for _, it := range items {
			if err := ctx.Err(); err != nil {
				return err
			}
			if !yield(it) {
				return nil
			}
		}
		return nil
	}
}

// Values is a stream of the given values, without variables.
func Values(values ...any) Stream {
	items := make([]Item, len(values))
	for i, v := range values {
		items[i] = Of(v)
	}
	return Items(items...)
}

// Collect runs the stream and returns all of its items.
func Collect(ctx context.Context, s Stream) ([]Item, error) {
	var out []Item
	err := s(ctx, func(it Item) bool {
		out = append(out, it)
		return true
	})
	return out, err
}

// Pipe chains stages left to right into a single stage.
func Pipe(stages ...Stage) Stage {
	return func(in Stream) Stream {
		for _, st := range stages {
			in = st(in)
		}
		return in
	}
}

// Identity passes the stream through unchanged.
func Identity() Stage { return func(in Stream) Stream { return in } }

// each runs in and calls f per item, stopping on the first error or when f
// asks to stop. It is the building block for all other stages.
func each(ctx context.Context, in Stream, f func(Item) (more bool, err error)) error {
	var ferr error
	err := in(ctx, func(it Item) bool {
		more, err := f(it)
		if err != nil {
			ferr = err
			return false
		}
		return more
	})
	if ferr != nil {
		return ferr
	}
	return err
}

// Map replaces every item with the result of f.
func Map(f func(context.Context, Item) (Item, error)) Stage {
	return func(in Stream) Stream {
		return func(ctx context.Context, yield func(Item) bool) error {
			return each(ctx, in, func(it Item) (bool, error) {
				out, err := f(ctx, it)
				if err != nil {
					return false, err
				}
				return yield(out), nil
			})
		}
	}
}

// Filter keeps the items for which f returns true.
func Filter(f func(context.Context, Item) (bool, error)) Stage {
	return func(in Stream) Stream {
		return func(ctx context.Context, yield func(Item) bool) error {
			return each(ctx, in, func(it Item) (bool, error) {
				keep, err := f(ctx, it)
				if err != nil || !keep {
					return err == nil, err
				}
				return yield(it), nil
			})
		}
	}
}

// FlatMap replaces every item with the stream f returns for it.
func FlatMap(f func(context.Context, Item) Stream) Stage {
	return func(in Stream) Stream {
		return func(ctx context.Context, yield func(Item) bool) error {
			return each(ctx, in, func(it Item) (bool, error) {
				more := true
				err := f(ctx, it)(ctx, func(out Item) bool {
					more = yield(out)
					return more
				})
				return more, err
			})
		}
	}
}

// Peek calls f for every item and passes it on unchanged.
func Peek(f func(context.Context, Item) error) Stage {
	return Map(func(ctx context.Context, it Item) (Item, error) {
		return it, f(ctx, it)
	})
}

// Limit passes at most n items, then stops the upstream (short-circuit).
func Limit(n int) Stage {
	return func(in Stream) Stream {
		return func(ctx context.Context, yield func(Item) bool) error {
			if n <= 0 {
				return nil
			}
			seen := 0
			return each(ctx, in, func(it Item) (bool, error) {
				seen++
				return yield(it) && seen < n, nil
			})
		}
	}
}

// Skip drops the first n items.
func Skip(n int) Stage {
	return func(in Stream) Stream {
		return func(ctx context.Context, yield func(Item) bool) error {
			seen := 0
			return each(ctx, in, func(it Item) (bool, error) {
				seen++
				if seen <= n {
					return true, nil
				}
				return yield(it), nil
			})
		}
	}
}

// Last passes the last n items, in order, once the input has ended. It
// keeps only n items at a time.
func Last(n int) Stage {
	return func(in Stream) Stream {
		return func(ctx context.Context, yield func(Item) bool) error {
			if n <= 0 {
				return each(ctx, in, func(Item) (bool, error) { return true, nil })
			}
			ring := make([]Item, 0, n)
			next := 0 // where the next item goes once ring is full
			err := each(ctx, in, func(it Item) (bool, error) {
				if len(ring) < n {
					ring = append(ring, it)
				} else {
					ring[next] = it
					next = (next + 1) % n
				}
				return true, nil
			})
			if err != nil {
				return err
			}
			return Items(append(ring[next:], ring[:next]...)...)(ctx, yield)
		}
	}
}

// TakeWhile passes items while f returns true, then stops the upstream
// (short-circuit).
func TakeWhile(f func(context.Context, Item) (bool, error)) Stage {
	return func(in Stream) Stream {
		return func(ctx context.Context, yield func(Item) bool) error {
			return each(ctx, in, func(it Item) (bool, error) {
				ok, err := f(ctx, it)
				if err != nil || !ok {
					return false, err
				}
				return yield(it), nil
			})
		}
	}
}

// Distinct drops items whose key, as returned by f, was seen before.
func Distinct(key func(context.Context, Item) (string, error)) Stage {
	return func(in Stream) Stream {
		return func(ctx context.Context, yield func(Item) bool) error {
			seen := map[string]bool{}
			return each(ctx, in, func(it Item) (bool, error) {
				k, err := key(ctx, it)
				if err != nil || seen[k] {
					return err == nil, err
				}
				seen[k] = true
				return yield(it), nil
			})
		}
	}
}

// Buffer collects the whole input, hands it to f and emits what f returns.
// Use it for stateful stages that need every item first, such as sorting.
func Buffer(f func(context.Context, []Item) ([]Item, error)) Stage {
	return func(in Stream) Stream {
		return func(ctx context.Context, yield func(Item) bool) error {
			items, err := Collect(ctx, in)
			if err != nil {
				return err
			}
			out, err := f(ctx, items)
			if err != nil {
				return err
			}
			return Items(out...)(ctx, yield)
		}
	}
}

// Aggregate is the shape of every aggregate operation: it folds the input into
// a state S and emits at most one result item. The result has the names of
// the level's frame (see WithFrame), not those of the items it folds. step may report more=false to
// stop consuming the input early (short-circuit); finish decides whether and
// what to emit.
func Aggregate[S any](
	init func() S,
	step func(ctx context.Context, state S, it Item) (next S, more bool, err error),
	finish func(state S) (result Item, emit bool, err error),
) Stage {
	return func(in Stream) Stream {
		return func(ctx context.Context, yield func(Item) bool) error {
			state := init()
			err := each(ctx, in, func(it Item) (bool, error) {
				next, more, err := step(ctx, state, it)
				state = next
				return more, err
			})
			if err != nil {
				return err
			}
			result, emit, err := finish(state)
			if err != nil || !emit {
				return err
			}
			result.Names = FrameOf(ctx) // it stands for many items
			yield(result)
			return nil
		}
	}
}

// Each runs body as a separate sub-stream for every item, seeded with that
// item.
func Each(body Stage) Stage {
	return FlatMap(func(_ context.Context, it Item) Stream { return body(Items(it)) })
}

// Fail returns a stage that fails with err when it runs.
func Fail(err error) Stage {
	return func(Stream) Stream {
		return func(context.Context, func(Item) bool) error { return err }
	}
}
