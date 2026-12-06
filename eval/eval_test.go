package eval

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/mrechtien/fluent-shell-commands/stream"
)

func TestExprSeesItAndCtx(t *testing.T) {
	ctx := WithScope(context.Background(), stream.NewVars(map[string]any{"a": 1, "b": 10}))
	it := stream.Item{Value: 100, Vars: stream.NewVars(map[string]any{"b": 2})} // shadows scope b
	got, err := MustCompile("it + ctx.a + ctx.b").Eval(ctx, it)
	if err != nil || got != 103 {
		t.Fatalf("got %v, %v; want 103", got, err)
	}
}

func TestOnlyItAndCtxAreNames(t *testing.T) {
	_, err := Compile("it + other")
	if err == nil || !strings.Contains(err.Error(), `unknown name "other"`) {
		t.Fatalf("got %v", err)
	}
}

func TestMissingCtxEntryIsAnError(t *testing.T) {
	_, err := MustCompile("ctx.missing").Eval(context.Background(), stream.Of(1))
	if err == nil || !strings.Contains(err.Error(), `ctx has no "missing"`) {
		t.Fatalf("got %v", err)
	}
	got, err := MustCompile("ctx?.missing ?? 'default'").Eval(context.Background(), stream.Of(1))
	if err != nil || got != "default" {
		t.Fatalf("optional access: got %v, %v", got, err)
	}
}

func TestFunctionsAndLetAreNotNames(t *testing.T) {
	got, err := MustCompile(`let x = upper(it); str(len(x)) + x`).Eval(context.Background(), stream.Of("ab"))
	if err != nil || got != "2AB" {
		t.Fatalf("got %v, %v", got, err)
	}
}

func TestWithScopeReplaces(t *testing.T) {
	outer := WithScope(context.Background(), stream.NewVars(map[string]any{"a": 1}))
	inner := WithScope(outer, stream.NewVars(map[string]any{"b": 2}))
	if _, ok := Scope(inner).Get("a"); ok {
		t.Fatal("inner scope must not see outer vars")
	}
}

func TestText(t *testing.T) {
	cases := map[string]any{"": nil, "a": "a", "7": 7.0, "1.5": 1.5, "true": true, `["a",1]`: []any{"a", 1}}
	for want, in := range cases {
		if got := Text(in); got != want {
			t.Errorf("Text(%#v) = %q, want %q", in, got, want)
		}
	}
	if got := Unquote(`"a\tb"`); got != "a\tb" {
		t.Errorf("Unquote: got %q", got)
	}
	if got := Unquote(`a "b"`); got != `a "b"` {
		t.Errorf("Unquote must keep unquoted text: got %q", got)
	}
}

func TestLiteral(t *testing.T) {
	cases := map[string]any{
		"42": 42, "-1": -1, "1.5": 1.5, "true": true, "false": false,
		`"a; \"b\"\n"`: "a; \"b\"\n", `"7"`: "7", `"open`: `"open`,
		"abc": "abc", "inf": "inf", "1..3": "1..3", " padded ": "padded",
		`[1,"a"]`: []any{1.0, "a"}, `{"k":1}`: map[string]any{"k": 1.0}, "{not json": "{not json",
	}
	for in, want := range cases {
		if got := Literal(in); !reflect.DeepEqual(got, want) {
			t.Errorf("Literal(%q) = %#v, want %#v", in, got, want)
		}
	}
}

func TestParseBinding(t *testing.T) {
	b, err := ParseBinding(" total = it == 1 ")
	if err != nil || b.Name != "total" || b.Expr.String() != "it == 1" {
		t.Fatalf("got %+v, %v", b, err)
	}
	for _, bad := range []string{"no equals", "a == b", "1x = 2", "x = "} {
		if _, err := ParseBinding(bad); err == nil {
			t.Errorf("%q: expected an error", bad)
		}
	}
}
