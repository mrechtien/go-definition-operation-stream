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
	doc, err = Parse("fromjson: '''\n    {\"a\": \"\"}\n    \"\"\"\n    '''\n")
	if err != nil || !reflect.DeepEqual(doc.Steps[0].Values, []string{"{\"a\": \"\"}\n\"\"\""}) {
		t.Fatalf("got %v, %v", doc, err)
	}
	if _, err := Parse("exec: \"\"\"\n"); err == nil || !strings.Contains(err.Error(), "no longer used") {
		t.Errorf("the old form says what changed: %v", err)
	}
}

func TestDeclarations(t *testing.T) {
	doc, err := Parse(`
defs:
    name="value"
    num=123
    # a comment
    envVar=$ENV_VAR_NAME
    - flag=true
defs: short=1; other="a; b"
ops: twice; factor; offset
    map: it * 2
range: 1..3
`)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, c := range doc.Consts {
		got = append(got, c.Name+"="+c.Value)
	}
	want := []string{`name="value"`, "num=123", "envVar=$ENV_VAR_NAME", "flag=true", "short=1", `other="a; b"`}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("defs: got %q", got)
	}
	o := doc.Operators[0]
	if o.Name != "twice" || !reflect.DeepEqual(o.Params, []string{"factor", "offset"}) || shape(o.Steps) != "map(it * 2)" {
		t.Fatalf("ops: got %+v", o)
	}
	if shape(doc.Steps) != "range(1..3)" {
		t.Fatalf("declarations must not be steps: %s", shape(doc.Steps))
	}
}

func TestInvalidDocuments(t *testing.T) {
	cases := map[string]string{
		"no steps":          "# nothing\n",
		"only declarations": "defs: a=1\n",
		"orphan argument":   "- a\nrange: 1..2\n",
		"bad quote in defs": "defs: a=\"x\ncount\n",
		"not a command":     "range 1..3\n",
		"bad command name":  "1st: x\n",
		"bad indentation":   "a\n    b\n  c\n",
		"bad const":         "defs: a\ncount\n",
		"bad const name":    "defs:\n    1a=1\ncount\n",
		"duplicate const":   "defs: a=1\ndefs: a=2\ncount\n",
		"def without name":  "ops:\n    count\ncount\n",
		"def without body":  "ops: x\ncount\n",
		"def bad param":     "ops: x; 1p\n    count\ncount\n",
		"def dup param":     "ops: x; p; p\n    count\ncount\n",
		"def named keyword": "ops: defs\n    count\ncount\n",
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

func TestOldOperatorKeyword(t *testing.T) {
	for src, want := range map[string]string{
		"def: twice\n    map: it * 2": "line 1: def: is written ops: now",
		"values: 1\ndef.twice":        "line 2: def.twice is written ops.twice now",
	} {
		if _, err := Parse(src); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v", src, err)
		}
	}
}
