package lang_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/mrechtien/fluent-shell-commands/lang"
)

func TestSectionsOf(t *testing.T) {
	const c, d = lang.ChainSection, lang.DefsSection
	for _, tc := range []struct {
		name  string
		lines []string
		want  []lang.Section
	}{
		{"no defs", []string{"# header", "range: 1..3", "    map: it"}, []lang.Section{c, c, c}},
		{"defs first, comments go with what follows",
			[]string{"# header", "", "defs:", "    size=3", "", "# scales", "ops: scale; f", "    map: it * ctx.f", "", "# the chain", "range: 1..ctx.size", "scale: f = 2"},
			[]lang.Section{d, d, d, d, d, d, d, d, c, c, c, c}},
		{"interleaved, trailing comment with the last",
			[]string{"range: 1..3", "ops: twice", "    map: it * 2", "    # done", "twice", "# end"},
			[]lang.Section{c, d, d, d, c, c}},
		{"a def commented out is still a def", []string{"# ops: twice", "#     map: it * 2", "range: 1..3"}, []lang.Section{d, d, c}},
		{"a block in a def body", []string{"ops: hello", "    exec: '''", "echo hi", "'''", "hello"}, []lang.Section{d, d, d, d, c}},
	} {
		if got := lang.SectionsOf(tc.lines); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s:\n%s\ngot  %v\nwant %v", tc.name, strings.Join(tc.lines, "\n"), got, tc.want)
		}
	}
}

func TestCompleteConstants(t *testing.T) {
	s := newSession(t,
		"defs:",
		"    size=3",
		"    name=\"x\"",
		"ops: scale; factor",
		"    map: it * ctx.factor",
		"range: 1..3",
	)
	c := complete(s, "map: it * $")
	if got := candidates(c); !reflect.DeepEqual(got, []string{"defs.size", "defs.name"}) || c.Prefix != "$" {
		t.Errorf("$ lists the constants as defs.<name>: %v (prefix %q)", got, c.Prefix)
	}
	if got := candidates(complete(s, "filter: it < $s")); !reflect.DeepEqual(got, []string{"defs.size"}) {
		t.Errorf("$s filters: %v", got)
	}
	if got := candidates(complete(s, "set: $")); len(got) != 0 {
		t.Errorf("constants are not set: %v", got)
	}
	if got := candidates(complete(s, "set: ctx.x = $")); len(got) != 2 {
		t.Errorf("the value of set: %v", got)
	}
	if got := candidates(complete(s, "ops.scale: factor = $")); len(got) != 2 {
		t.Errorf("def call argument: %v", got)
	}
	if got := candidates(complete(s, `map: "costs $`)); len(got) != 0 {
		t.Errorf("not in a string: %v", got)
	}
	if got := candidates(complete(s, "exec: echo $")); !reflect.DeepEqual(got, []string{"it", "defs_size", "defs_name"}) {
		t.Errorf("shell lines: %v", got)
	}
	s.MoveTo(4)
	if got := candidates(complete(s, "    map: $")); !reflect.DeepEqual(got, []string{"defs.size", "defs.name"}) {
		t.Errorf("in a def body too: %v", got)
	}
	s.MoveTo(0)
	if got := candidates(complete(s, "map: $")); !reflect.DeepEqual(got, []string{"defs.size", "defs.name"}) {
		t.Errorf("also constants declared below: %v", got)
	}
	empty := newSession(t, "range: 1..3")
	if c := complete(empty, "map: $"); len(c.Candidates) != 0 || !strings.Contains(c.Hint, "no constants yet") {
		t.Errorf("no constants: %+v", c)
	}
}
