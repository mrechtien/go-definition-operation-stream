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
exec: """
    for i in 1 2; do
      echo "$i"
    done
    # not a comment
    - not a value
    """
values:
    - one
    - """
      two
        lines
      """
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
	if _, err := Parse("exec: \"\"\"\n    echo\n"); err == nil {
		t.Fatal(`an unclosed """ must fail`)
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
def: twice; factor; offset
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
		t.Fatalf("def: got %+v", o)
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
		"def without name":  "def:\n    count\ncount\n",
		"def without body":  "def: x\ncount\n",
		"def bad param":     "def: x; 1p\n    count\ncount\n",
		"def dup param":     "def: x; p; p\n    count\ncount\n",
		"def named keyword": "def: defs\n    count\ncount\n",
	}
	for name, src := range cases {
		if _, err := Parse(src); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}
