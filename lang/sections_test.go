package lang_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/mrechtien/go-definition-operation-stream/lang"
)

func TestSectionsOf(t *testing.T) {
	const c, o, d = lang.ChainSection, lang.OpsSection, lang.ConstsSection
	for _, tc := range []struct {
		name  string
		lines []string
		want  []lang.Section
	}{
		{"no defs", []string{"# header", "range: 1..3", "    map: it"}, []lang.Section{c, c, c}},
		{"defs first, comments go with what follows",
			[]string{"# header", "", "def:", "    size=3", "", "# scales", "ops:", "    scale: f", "        map: it * ctx.f", "", "# the chain", "range: 1..ctx.size", "scale: f = 2"},
			[]lang.Section{d, d, d, d, o, o, o, o, o, c, c, c, c}},
		{"interleaved, trailing comment with the last",
			[]string{"range: 1..3", "ops:", "    twice", "        map: it * 2", "    # done", "twice", "# end"},
			[]lang.Section{c, o, o, o, o, c, c}},
		{"a comment after a section goes to the next one",
			[]string{"def:", "    a=1", "# note", "ops:", "    x", "        count", "# a note", "    y", "        # in y", "        count", "# range: 1..3", "map: it"},
			[]lang.Section{d, d, o, o, o, o, o, o, o, o, c, c}},
		{"at the end, to the chain: the chain's only operation commented out",
			[]string{"ops:", "    twice", "        map: it * 2", "", "# range: 1..3", "#     map: it", ""},
			[]lang.Section{o, o, o, o, c, c, c}},
		{"an indented comment at the end stays in its body",
			[]string{"ops:", "    twice", "        map: it * 2", "        # later", ""},
			[]lang.Section{o, o, o, o, o}},
		{"a declaration commented out is still one", []string{"# ops:", "#     twice", "#         map: it * 2", "# def: n=1", "range: 1..3"}, []lang.Section{o, o, o, d, c}},
		{"a block in an ops body", []string{"ops:", "    hello", "        exec: '''", "echo hi", "'''", "hello"}, []lang.Section{o, o, o, o, o, c}},
		{"a block in a constant", []string{"def:", "    y=fromyaml: '''", "        a: 1", "        '''", "ops:", "    x", "        map: it"}, []lang.Section{d, d, d, d, o, o, o}},
	} {
		if got := lang.SectionsOf(tc.lines); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s:\n%s\ngot  %v\nwant %v", tc.name, strings.Join(tc.lines, "\n"), got, tc.want)
		}
	}
}

func TestCompleteConstants(t *testing.T) {
	s := newSession(t,
		"def:",
		"    size=3",
		"    name=\"x\"",
		"ops:",
		"    scale: factor",
		"        map: it * ctx.factor",
		"range: 1..3",
	)
	c := complete(s, "map: it * $")
	if got := candidates(c); !reflect.DeepEqual(got, []string{"def.size", "def.name"}) || c.Prefix != "$" {
		t.Errorf("$ lists the constants as def.<name>: %v (prefix %q)", got, c.Prefix)
	}
	if got := candidates(complete(s, "filter: it < $s")); !reflect.DeepEqual(got, []string{"def.size"}) {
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
	if got := candidates(complete(s, "exec: echo $")); !reflect.DeepEqual(got, []string{"it", "def_size", "def_name"}) {
		t.Errorf("shell lines: %v", got)
	}
	s.MoveTo(5)
	if got := candidates(complete(s, "        map: $")); !reflect.DeepEqual(got, []string{"def.size", "def.name"}) {
		t.Errorf("in a def body too: %v", got)
	}
	s.MoveTo(0)
	if got := candidates(complete(s, "map: $")); !reflect.DeepEqual(got, []string{"def.size", "def.name"}) {
		t.Errorf("also constants declared below: %v", got)
	}
	empty := newSession(t, "range: 1..3")
	if c := complete(empty, "map: $"); len(c.Candidates) != 0 || !strings.Contains(c.Hint, "no constants yet") {
		t.Errorf("no constants: %+v", c)
	}
}
