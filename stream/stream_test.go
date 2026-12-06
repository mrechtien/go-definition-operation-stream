package stream

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

// counting emits 1..n and records how many items were pulled from it.
func counting(n int, pulled *int) Stream {
	return func(ctx context.Context, yield func(Item) bool) error {
		for i := 1; i <= n; i++ {
			*pulled = i
			if !yield(Of(i)) {
				return nil
			}
		}
		return nil
	}
}

func values(t *testing.T, s Stream) []any {
	t.Helper()
	items, err := Collect(context.Background(), s)
	if err != nil {
		t.Fatal(err)
	}
	out := []any{}
	for _, it := range items {
		out = append(out, it.Value)
	}
	return out
}

func double(_ context.Context, it Item) (Item, error) { return it.WithValue(it.Value.(int) * 2), nil }
func odd(_ context.Context, it Item) (bool, error)    { return it.Value.(int)%2 == 1, nil }

func TestPipe(t *testing.T) {
	var pulled int
	got := values(t, Pipe(Filter(odd), Map(double), Skip(1), Limit(2))(counting(100, &pulled)))
	if want := []any{6, 10}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	if pulled != 5 {
		t.Fatalf("limit should stop the source after 5 items, pulled %d", pulled)
	}
}

func TestTakeWhileShortCircuits(t *testing.T) {
	var pulled int
	lt3 := func(_ context.Context, it Item) (bool, error) { return it.Value.(int) < 3, nil }
	got := values(t, TakeWhile(lt3)(counting(100, &pulled)))
	if !reflect.DeepEqual(got, []any{1, 2}) || pulled != 3 {
		t.Fatalf("got %v after pulling %d", got, pulled)
	}
}

func TestAggregateShortCircuits(t *testing.T) {
	var pulled int
	firstOver := Aggregate(func() int { return 0 },
		func(_ context.Context, _ int, it Item) (int, bool, error) {
			v := it.Value.(int)
			return v, v <= 4, nil
		},
		func(s int) (Item, bool, error) { return Of(s), true, nil })
	if got := values(t, firstOver(counting(100, &pulled))); !reflect.DeepEqual(got, []any{5}) || pulled != 5 {
		t.Fatalf("got %v after pulling %d", got, pulled)
	}
}

func TestStreamsAreRerunnable(t *testing.T) {
	s := Pipe(Distinct(func(_ context.Context, it Item) (string, error) { return "same", nil }), Limit(1))(Values(1, 2, 3))
	for i := 0; i < 2; i++ {
		if got := values(t, s); !reflect.DeepEqual(got, []any{1}) {
			t.Fatalf("run %d: got %v, state leaked between runs", i, got)
		}
	}
}

func TestErrorsStopTheStream(t *testing.T) {
	boom := errors.New("boom")
	var pulled int
	failOn2 := Map(func(_ context.Context, it Item) (Item, error) {
		if it.Value == 2 {
			return it, boom
		}
		return it, nil
	})
	_, err := Collect(context.Background(), failOn2(counting(10, &pulled)))
	if !errors.Is(err, boom) || pulled != 2 {
		t.Fatalf("got err %v after pulling %d", err, pulled)
	}
}

func TestEachKeepsVarsInside(t *testing.T) {
	in := Items(Item{Value: 1, Vars: NewVars(map[string]any{"outer": "kept"})})
	body := Map(func(_ context.Context, it Item) (Item, error) {
		return Item{Value: it.Value, Vars: it.Vars.With("inner", true).With("outer", "changed")}, nil
	})
	items, err := Collect(context.Background(), Each(body)(in))
	if err != nil {
		t.Fatal(err)
	}
	vars := items[0].Vars
	if v, _ := vars.Get("outer"); v != "kept" {
		t.Errorf("outer = %v, want kept", v)
	}
	if _, ok := vars.Get("inner"); ok {
		t.Error("inner var escaped from Each")
	}
}

func TestVarsAreImmutable(t *testing.T) {
	a := NewVars(map[string]any{"x": 1})
	b := a.With("x", 2)
	if v, _ := a.Get("x"); v != 1 {
		t.Fatalf("With changed the original: %v", v)
	}
	if v, _ := b.Get("x"); v != 2 {
		t.Fatalf("With did not bind: %v", v)
	}
}
