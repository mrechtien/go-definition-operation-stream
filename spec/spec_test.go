package spec

import (
	"reflect"
	"strings"
	"testing"
)

// shape renders steps as op(inline|values...)[children] for compact
// comparison.
func shape(steps []Step) string {
	var parts []string
	for _, s := range steps {
		p := s.Op
		if s.Inline != "" || len(s.Values) > 0 {
			p += "(" + strings.Join(append([]string{s.Inline}, s.Values...), "|") + ")"
		}
		if len(s.Children) > 0 {
			p += "[" + shape(s.Children) + "]"
		}
		parts = append(parts, p)
	}
	return strings.Join(parts, " ")
}

func TestTopLevelIsOneChain(t *testing.T) {
	doc, err := Parse("range: 1..3\nmap: it * 2\ncount\n")
	if err != nil {
		t.Fatal(err)
	}
	if got := shape(doc.Steps); got != "range(1..3) map(it * 2) count" {
		t.Fatalf("got %s", got)
	}
}

func TestTextIsKeptAsWritten(t *testing.T) {
	doc, err := Parse(`
exec: for i in 1 2; do echo "$i"; done
values: a; b
    - c; not split
    -
    - d
`)
	if err != nil {
		t.Fatal(err)
	}
	want := `exec(for i in 1 2; do echo "$i"; done) values(a; b|c; not split|d)`
	if got := shape(doc.Steps); got != want {
		t.Fatalf("got %s", got)
	}
}

func TestIndentationNests(t *testing.T) {
	doc, err := Parse(`
# comment
a
    b: 1
        c
    d
	e
f
`)
	if err != nil {
		t.Fatal(err)
	}
	if got := shape(doc.Steps); got != "a[b(1)[c] d e] f" {
		t.Fatalf("got %s", got)
	}
	if doc.Steps[0].Line != 3 || doc.Steps[0].Children[0].Children[0].Line != 5 {
		t.Fatal("lines must be tracked")
	}
}

func TestSplitValues(t *testing.T) {
	got, err := SplitValues(` "a; b"; "say \"hi;\""; c ;; `)
	want := []string{`"a; b"`, `"say \"hi;\""`, "c"}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q, %v; want %q", got, err, want)
	}
	if _, err := SplitValues(`"open; c`); err == nil {
		t.Fatal("an unclosed quote must fail")
	}
}

func TestBlockValues(t *testing.T) {
	doc, err := Parse(`
exec: '''
    for i in 1 2; do
      echo "$i"
    done
    # not a comment
    - not a value
    '''
values:
    - one
    - '''
      two
        lines
      '''
    - three
`)
	if err != nil {
		t.Fatal(err)
	}
	script := "for i in 1 2; do\n  echo \"$i\"\ndone\n# not a comment\n- not a value"
	if got := doc.Steps[0].Values; doc.Steps[0].Inline != "" || !reflect.DeepEqual(got, []string{script}) {
		t.Fatalf("exec: got %q", got)
	}
	if got := doc.Steps[1].Values; !reflect.DeepEqual(got, []string{"one", "two\n  lines", "three"}) {
		t.Fatalf("values: got %q", got)
	}
	if _, err := Parse("exec: '''\n    echo\n"); err == nil {
		t.Fatal(`an unclosed ''' must fail`)
	}
	// double quotes, also three of them, are content
	doc, err = Parse("fromJSON: '''\n    {\"a\": \"\"}\n    \"\"\"\n    '''\n")
	if err != nil || !reflect.DeepEqual(doc.Steps[0].Values, []string{"{\"a\": \"\"}\n\"\"\""}) {
		t.Fatalf("got %v, %v", doc, err)
	}
}

func TestOperationLineBlock(t *testing.T) {
	// an operation line after the colon opens a block for that line
	doc, err := Parse("peek: exec: '''\n    echo \"$1\"\n    '''\n    - args = [1]\n    map: it\ncount\n")
	if err != nil {
		t.Fatal(err)
	}
	s := doc.Steps[0]
	if s.Op != "peek" || s.Inline != "exec: '''" || !s.Block || !reflect.DeepEqual(s.Values, []string{"echo \"$1\"", "args = [1]"}) || len(s.Children) != 1 || doc.Steps[1].Op != "count" {
		t.Fatalf("got %+v", doc.Steps)
	}
	// text that only looks like it does not
	for _, src := range []string{"print: a ''' b", "exec: echo '''x'''", "map: \"a: '''\""} {
		doc, err := Parse(src)
		if err != nil || doc.Steps[0].Block {
			t.Errorf("%s: got %+v, %v", src, doc, err)
		}
	}
	if _, err := Parse("peek: exec: '''\n    echo\n"); err == nil {
		t.Fatal(`an unclosed ''' must fail`)
	}
}

func TestDeclarations(t *testing.T) {
	doc, err := Parse(`
def:
    name="value"
    num=123
    # a comment
    envVar=$ENV_VAR_NAME
    flag=true
ops:
    twice: factor; offset
        map: it * 2
    plain
        count
range: 1..3
`)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, c := range doc.Consts {
		got = append(got, c.Name+"="+c.Value)
	}
	want := []string{`name="value"`, "num=123", "envVar=$ENV_VAR_NAME", "flag=true"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("def: got %q", got)
	}
	o := doc.Operations[0]
	if o.Name != "twice" || !reflect.DeepEqual(o.Params, []string{"factor", "offset"}) || shape(o.Steps) != "map(it * 2)" || o.Line != 9 {
		t.Fatalf("ops: got %+v", o)
	}
	if o := doc.Operations[1]; o.Name != "plain" || len(o.Params) != 0 || shape(o.Steps) != "count" {
		t.Fatalf("ops: got %+v", o)
	}
	if shape(doc.Steps) != "range(1..3)" {
		t.Fatalf("declarations must not be steps: %s", shape(doc.Steps))
	}
}

func TestInvalidDocuments(t *testing.T) {
	cases := map[string]string{
		"no steps":          "# nothing\n",
		"only declarations": "def:\n    a=1\n",
		"orphan argument":   "- a\nrange: 1..2\n",
		"bad quote in defs": "def:\n    a=\"x\ncount\n",
		"not a command":     "range 1..3\n",
		"bad command name":  "1st: x\n",
		"bad indentation":   "a\n    b\n  c\n",
		"bad const":         "def:\n    a b\ncount\n",
		"bad const name":    "def:\n    1a=1\ncount\n",
		"duplicate const":   "def:\n    a=1\n    a=2\ncount\n",
		"def twice":         "def:\n    a=1\ndef:\n    b=2\ncount\n",
		"ops without body":  "ops:\n    x\ncount\n",
		"ops declares none": "ops:\ncount\n",
		"ops bad name":      "ops:\n    1x\n        count\ncount\n",
		"ops bad param":     "ops:\n    x: 1p\n        count\ncount\n",
		"ops dup param":     "ops:\n    x: p; p\n        count\ncount\n",
		"ops named keyword": "ops:\n    def\n        count\ncount\n",
		"old block":         "exec: \"\"\"\n    echo\n    \"\"\"\n",
		"old value block":   "values:\n    - \"\"\"\n      a\n      \"\"\"\n",
	}
	for name, src := range cases {
		if _, err := Parse(src); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

func TestBlockSpans(t *testing.T) {
	src := "exec: '''\n    a\n    '''\nvalues:\n    - x\n    - '''\n      # content\n      '''\nmap: it\n"
	doc, _, err := ParseDraft(src)
	if err != nil {
		t.Fatal(err)
	}
	if want := []Span{{1, 3}, {6, 8}}; !reflect.DeepEqual(doc.Blocks, want) {
		t.Errorf("blocks %v, want %v", doc.Blocks, want)
	}
	doc, pending, err := ParseDraft("values: 1\nexec: '''\n    echo\n")
	if err != nil || pending.Block != 2 {
		t.Fatalf("pending %+v, %v", pending, err)
	}
	if want := []Span{{2, 3}}; !reflect.DeepEqual(doc.Blocks, want) {
		t.Errorf("open block %v, want %v", doc.Blocks, want)
	}
}

func TestConstValues(t *testing.T) {
	doc, err := Parse("def:\n    n=123\n    f=1234.5\n    neg=-0.5\n    s=\"a b\"\n    yes=true\n    no=false\n    l=[1, 2]\n    home=$HOME\n\n    now=exec: date +%Y\nvalues: 1")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"n": "123", "f": "1234.5", "neg": "-0.5", "s": `"a b"`, "yes": "true", "no": "false", "l": "[1, 2]", "home": "$HOME"}
	for _, k := range doc.Consts {
		if k.Name == "now" {
			if k.Chain == nil || k.Chain.Op != "exec" || k.Chain.Inline != "date +%Y" || k.Line != 11 {
				t.Errorf("now: %+v, chain %+v", k, k.Chain)
			}
			continue
		}
		if k.Value != want[k.Name] || k.Chain != nil {
			t.Errorf("%s: %+v", k.Name, k)
		}
	}
	if doc.Consts[1].Line != 3 {
		t.Errorf("each constant has its own line: %d", doc.Consts[1].Line)
	}
	for src, msg := range map[string]string{
		"def:\n    s=\"open":    `"open is not a valid "string"`,
		"def:\n    n=1,23":      "is not a value",
		"def:\n    n=hello you": "is not a value",
		"def:\n    n=":          "the value is missing",
		"def:\n    l=[1,":       "not valid JSON",
		"def:\n    x=exec: '''": "''' is not closed",
		"def: x=exec: '''":      "def: stands alone",
	} {
		if _, err := Parse(src); err == nil || !strings.Contains(err.Error(), msg) {
			t.Errorf("%q: %v, want %q", src, err, msg)
		}
	}
	if ValidWord("true") || ValidWord("false") {
		t.Error("true and false are values, never operations")
	}
}

func TestConstBlocks(t *testing.T) {
	src := "def:\n    a=1\n    cfg=fromYAML: '''\n        k: v\n        l:\n          - 1\n        '''\n    b=2\nvalues: 1"
	doc, err := Parse(src)
	if err != nil {
		t.Fatal(err)
	}
	if len(doc.Consts) != 3 || doc.Consts[2].Name != "b" || doc.Consts[2].Line != 8 {
		t.Fatalf("consts: %+v", doc.Consts)
	}
	c := doc.Consts[1].Chain
	if c == nil || c.Op != "fromYAML" || !c.Block || len(c.Values) != 1 || c.Values[0] != "k: v\nl:\n  - 1" {
		t.Errorf("cfg: %+v", c)
	}
}

func TestOpsBlock(t *testing.T) {
	for src, msg := range map[string]string{
		"ops: twice\n    map: it * 2\ncount":                            "line 1: ops: stands alone: declare each operation indented below it",
		"ops:\n    a\n        count\nops:\n    b\n        count\ncount": "line 4: ops: is written once, in line 1",
		"ops:\n    a\n        count\n    b\ncount":                      "line 4: ops: b has no operations indented below it",
		"ops:\ncount": "line 1: ops: declares no operations",
		"def:\n    a=1\nrange: 1..2\ndef:\n    b=2":  "line 4: def: is written once, in line 1",
		"def: a=1; b=2\ncount":                       "line 1: def: stands alone: declare each constant on its own line",
		"def:\n    - a=1\ncount":                     "line 2: def: one name=value per line, without -",
		"def:\n- a=1\ncount":                         "line 2: def: one name=value per line, indented below it, without -",
		"def:\ncount":                                "line 1: def: declares no constants",
		"def: '''\n    a=1\n    '''\ncount":          "line 1: def: stands alone",
		"ops: '''\n    a\n    '''\ncount":            "line 1: ops: stands alone",
		"ops:\n    a\n    - p\n        count\ncount": "line 2: ops: a: its params go on its line",
	} {
		if _, err := Parse(src); err == nil || !strings.Contains(err.Error(), msg) {
			t.Errorf("%q: %v, want %q", src, err, msg)
		}
	}

	// a draft tells where the next line goes
	doc, pending, err := ParseDraft("ops:\n")
	if err != nil || !doc.EndsInOps || doc.DefIndent != -1 || pending.EmptyOps != 1 {
		t.Fatalf("%+v %+v %v", doc, pending, err)
	}
	doc, pending, err = ParseDraft("ops:\n    twice: n\n")
	if err != nil || !doc.EndsInOps || doc.EndsInDef != "twice" || doc.DefIndent != 4 || len(pending.Defs) != 1 {
		t.Fatalf("%+v %+v %v", doc, pending, err)
	}
	doc, _, err = ParseDraft("ops:\n    twice: n\n        map: it\nrange: 1..2\n")
	if err != nil || doc.EndsInOps || doc.EndsInDef != "" || len(doc.Operations) != 1 {
		t.Fatalf("%+v %v", doc, err)
	}
}

func TestOpsDeclaredTwice(t *testing.T) {
	// also while the second has no body yet
	if _, _, err := ParseDraft("ops:\n    x\n        count\n    x\n"); err == nil || err.Error() != "line 4: ops: x is declared twice, also in line 2" {
		t.Errorf("%v", err)
	}
}

func TestListValues(t *testing.T) {
	doc, err := Parse(`
def:
    hosts=[
        "a",
        # "b",

        "c",
    ]
map: {
        n: it,
        "k": [1,
              2],
    }
values:
    - {
          "a" : 1,
      }; text
    - [
        "]", "{",
      ]
exec: awk '{print $1}'
`)
	if err != nil {
		t.Fatal(err)
	}
	if got := doc.Consts[0].Value; got != "[\n    \"a\",\n    \"c\",\n]" {
		t.Errorf("constant %q: comment and blank lines are left out", got)
	}
	if got := doc.Steps[0].Inline; got != "{\n    n: it,\n    \"k\": [1,\n          2],\n}" {
		t.Errorf("map: %q", got)
	}
	want := []string{"{\n    \"a\" : 1,\n}; text", "[\n  \"]\", \"{\",\n]"}
	if got := doc.Steps[1].Values; !reflect.DeepEqual(got, want) {
		t.Errorf("values: %q", got)
	}
	if got := doc.Steps[2].Inline; got != `awk '{print $1}'` {
		t.Errorf("a closed { on one line opens nothing: %q", got)
	}
	if want := []Span{{3, 8}, {9, 13}, {15, 17}, {18, 20}}; !reflect.DeepEqual(doc.Blocks, want) {
		t.Errorf("spans %v, want %v", doc.Blocks, want)
	}

	_, pending, err := ParseDraft("range: 1..2\nmap: [\n    it,\n")
	if err != nil || pending.Block != 2 || pending.Open != "[" {
		t.Fatalf("pending %+v, %v", pending, err)
	}
	if _, err := Parse("map: {\n    a: [1,\n"); err == nil || !strings.Contains(err.Error(), "line 1: the { is not closed: close it with }") {
		t.Errorf("unclosed: %v", err)
	}
}

func TestBrackets(t *testing.T) {
	for line, want := range map[string]bool{
		"map: [":            true,
		"- x = {":           true,
		"hosts=[1, [":       true,
		`map: "[`:           false,
		`map: "a" + "[" [`:  true,
		"map: [1]":          false,
		"map: [1, 2] + [":   true,
		"map: ]+[":          true,
		"# map: [":          false,
		"exec: echo '{'":    false,
		"map: [1,":          false,
		`print: "{{ it }}"`: false,
	} {
		if got := OpensBrackets(line); got != want {
			t.Errorf("%q: %v, want %v", line, got, want)
		}
	}
}

func TestEnvRefs(t *testing.T) {
	good := map[string]EnvRef{
		"$HOME":                {Name: "HOME"},
		"${HOME}":              {Name: "HOME"},
		"${PORT:8080}":         {Name: "PORT", Default: "8080", HasDefault: true},
		`${HOST: "localhost"}`: {Name: "HOST", Default: `"localhost"`, HasDefault: true},
		`${TAGS:["a", "b",]}`:  {Name: "TAGS", Default: `["a", "b",]`, HasDefault: true},
		"${DEBUG:false}":       {Name: "DEBUG", Default: "false", HasDefault: true},
		"${OFFSET: -1}":        {Name: "OFFSET", Default: "-1", HasDefault: true},
		`${EMPTY:""}`:          {Name: "EMPTY", Default: `""`, HasDefault: true},
	}
	for src, want := range good {
		if got, err := ParseEnvRef(src); err != nil || got != want {
			t.Errorf("%s: %+v, %v", src, got, err)
		}
	}
	bad := map[string]string{
		"${PORT:-8080}":   `the shell's -: ${PORT:8080}`,
		"${HOST:local}":   `${HOST:"local"}`,
		"${HOST:def.x}":   "is not a value",
		`${HOST:"{{x}}"}`: "is not a value",
		"${HOST":          "the } is missing",
		"${1X}":           "is not the name of an environment variable",
		"$X-Y":            "is not an environment variable",
	}
	for src, want := range bad {
		if _, err := ParseEnvRef(src); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", src, err, want)
		}
	}
	if _, err := Parse("def:\n    p=${PORT:x}\nvalues: 1"); err == nil || !strings.Contains(err.Error(), "line 2: def: p:") {
		t.Errorf("a constant says where: %v", err)
	}
}

func TestRequiredConsts(t *testing.T) {
	doc, err := Parse("# about the file\ndef:\n    # the folder\n    # to back up\n    src\n\n    # not about dest\n\n    dest\n    # how many\n    keep=3\nvalues: 1\n")
	if err != nil {
		t.Fatal(err)
	}
	want := []Const{
		{Name: "src", Required: true, Doc: "the folder to back up", Line: 5},
		{Name: "dest", Required: true, Line: 9},
		{Name: "keep", Value: "3", Doc: "how many", Line: 11},
	}
	if !reflect.DeepEqual(doc.Consts, want) {
		t.Errorf("got %+v", doc.Consts)
	}
	for src, want := range map[string]string{
		"def:\n    a b\nvalues: 1":          "expected name=value, or a name alone",
		"def:\n    src\n    src\nvalues: 1": `"src" is declared twice`,
		"def:\n    it\nvalues: 1":           "it",
	} {
		if _, err := Parse(src); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: got %v, want %q", src, err, want)
		}
	}
}

func TestStepDocs(t *testing.T) {
	doc, err := Parse("ops:\n    # copy\n    # a file\n    copy: f\n        # run it\n        exec: cp\n# the numbers\nvalues: 1\n\n# far\n\nmap: it\n# a list\nmap: [\n    # inside\n    1,\n]\n")
	if err != nil {
		t.Fatal(err)
	}
	if got := doc.Operations[0].Doc; !reflect.DeepEqual(got, []string{"copy", "a file"}) {
		t.Errorf("operation: %q", got)
	}
	if got := doc.Operations[0].Steps[0].Doc; !reflect.DeepEqual(got, []string{"run it"}) {
		t.Errorf("its step: %q", got)
	}
	want := [][]string{{"the numbers"}, nil, {"a list"}}
	for i, s := range doc.Steps {
		if !reflect.DeepEqual(s.Doc, want[i]) {
			t.Errorf("step %d (%s): %q, want %q", i, s.Op, s.Doc, want[i])
		}
	}
}
