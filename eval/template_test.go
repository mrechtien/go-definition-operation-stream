package eval

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/mrechtien/go-defops/stream"
)

func TestTemplates(t *testing.T) {
	ctx := WithDefs(WithCtx(context.Background(), NewContext(map[string]any{"n": 2})), map[string]any{"token": "t0k", "host": "example.com"})
	it := stream.Of(map[string]any{"id": 7, "tags": []any{"a", "b"}})
	cases := map[string]string{
		`"Bearer {{def.token}}"`:                   "Bearer t0k",
		`"https://{{ def.host }}/items/{{it.id}}"`: "https://example.com/items/7",
		`"{{ it["id"] + ctx.n }}"`:                 "9",
		`"tags: {{it.tags}}"`:                      `tags: ["a","b"]`,
		`"{{ {a: 1} }}"`:                           `{"a":1}`,
		`"literal \{{x}}"`:                         "literal {{x}}",
		`"a\"b {{ctx.n}}"`:                         `a"b 2`,
		`'{{not}} a template'`:                     "{{not}} a template",
		`"outer {{ "inner {{ctx.n}}" }}"`:          "outer inner 2",
		`"no template" + " {{ctx.n}}"`:             "no template 2",
		`"tags: {{join(it.tags, \",\")}}"`:         "tags: a,b",
		`"tags: {{join(it.tags, ",")}}"`:           "tags: a,b",
		`"{{ \"x{\" + str(ctx.n) }}"`:              "x{2",
	}
	for src, want := range cases {
		got, err := MustCompile(src).Eval(ctx, it)
		if err != nil || got != want {
			t.Errorf("%s: got %v, %v; want %q", src, got, err, want)
		}
	}
	for src, msg := range map[string]string{
		`"{{ }}"`:         "empty {{ }}",
		`"{{ ctx.n "`:     "{{ without }}",
		`"{{ other }}"`:   `unknown name "other"`,
		`"{{ ctx.n }} }"`: "",
	} {
		_, err := Compile(src)
		if msg == "" {
			if err != nil {
				t.Errorf("%s: %v", src, err)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), msg) {
			t.Errorf("%s: got %v, want %q", src, err, msg)
		}
	}
	if e := MustCompile(`"x {{ctx.n}}"`); e.String() != `"x {{ctx.n}}"` {
		t.Errorf("the source stays as written: %s", e)
	}
}

func TestExprLiteral(t *testing.T) {
	cases := map[string]any{
		`"a"`:              "a",
		`12`:               12,
		`-1.5`:             -1.5,
		`true`:             true,
		`nil`:              nil,
		`[1, "a"]`:         []any{1, "a"},
		`{a: 1, "b": [2]}`: map[string]any{"a": 1, "b": []any{2}},
	}
	for src, want := range cases {
		got, ok := MustCompile(src).Literal()
		if !ok || !reflect.DeepEqual(got, want) {
			t.Errorf("%s: got %#v, %v; want %#v", src, got, ok, want)
		}
	}
	for _, src := range []string{`it`, `def.a`, `"x {{ctx.n}}"`, `[1, it]`, `{a: ctx.b}`, `now()`, `len("ab")`} {
		if v, ok := MustCompile(src).Literal(); ok {
			t.Errorf("%s is not a literal, got %v", src, v)
		}
	}
}
