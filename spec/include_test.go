package spec

import (
	"io/fs"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// files reads from a map of absolute paths.
func files(m map[string]string) func(string) ([]byte, error) {
	return func(path string) ([]byte, error) {
		if s, ok := m[filepath.ToSlash(path)]; ok {
			return []byte(s), nil
		}
		return nil, fs.ErrNotExist
	}
}

func TestIncludesParse(t *testing.T) {
	doc, err := Parse("inc:\n    - lib/a.sot\n    # a note\n    - /abs/b.sot\nvalues: 1")
	if err != nil {
		t.Fatal(err)
	}
	if want := []Include{{"lib/a.sot", 2}, {"/abs/b.sot", 4}}; !reflect.DeepEqual(doc.Includes, want) {
		t.Errorf("%+v", doc.Includes)
	}
	for src, msg := range map[string]string{
		"inc: a.sot\nvalues: 1":                     "line 1: inc: stands alone",
		"inc:\n    a.sot\nvalues: 1":                "line 2: inc: one - path per line",
		"inc:\n- a.sot\nvalues: 1":                  "line 2: inc: one - path per line, indented below it",
		"inc:\n    -\nvalues: 1":                    "line 2: inc: the path is missing",
		"inc:\nvalues: 1":                           "line 1: inc: names no files",
		"inc:\n    - a\nvalues: 1\ninc:\n    - b\n": "line 4: inc: is written once, in line 1",
	} {
		if _, err := Parse(src); err == nil || !strings.Contains(err.Error(), msg) {
			t.Errorf("%q: %v, want %q", src, err, msg)
		}
	}
}

func TestResolve(t *testing.T) {
	read := files(map[string]string{
		"/p/lib/a.sot": "inc:\n    - b.sot\ndef:\n    a=1\nops:\n    twice\n        map: it * 2\nvalues: 99\n",
		"/p/lib/b.sot": "def:\n    b=map: 2\n",
		"/p/c.sot":     "inc:\n    - lib/b.sot\nops:\n    half\n        map: it / 2\n",
	})
	doc, err := Parse("inc:\n    - lib/a.sot\n    - c.sot\ndef:\n    n=3\nvalues: 1")
	if err != nil {
		t.Fatal(err)
	}
	r, err := Resolve(doc, "/p", read)
	if err != nil {
		t.Fatal(err)
	}
	var consts, ops []string
	for _, k := range r.Consts {
		consts = append(consts, At(k.File, k.Line)+" "+k.Name)
	}
	for _, o := range r.Operations {
		ops = append(ops, At(o.File, o.Line)+" "+o.Name)
	}
	// b first, as a includes it, once only; then a, c, the document
	if want := []string{"lib/b.sot: line 2 b", "lib/a.sot: line 4 a", "line 5 n"}; !reflect.DeepEqual(consts, want) {
		t.Errorf("consts %q", consts)
	}
	if want := []string{"lib/a.sot: line 6 twice", "c.sot: line 4 half"}; !reflect.DeepEqual(ops, want) {
		t.Errorf("ops %q", ops)
	}
	if r.Consts[0].Chain.File != "lib/b.sot" || r.Operations[0].Steps[0].File != "lib/a.sot" {
		t.Errorf("steps know their file: %+v %+v", r.Consts[0].Chain, r.Operations[0].Steps[0])
	}
	if shape(r.Steps) != "values(1)" {
		t.Errorf("an included chain does not run: %s", shape(r.Steps))
	}
	var got []string
	for _, f := range r.Included {
		got = append(got, f.Path+" by "+At(f.By, f.Line))
	}
	if want := []string{"lib/b.sot by lib/a.sot: line 2", "lib/a.sot by line 2", "c.sot by line 3"}; !reflect.DeepEqual(got, want) {
		t.Errorf("included %q", got)
	}
	if again, err := Resolve(r, "/p", read); err != nil || len(again.Consts) != 3 {
		t.Errorf("resolving twice: %v, %+v", err, again)
	}

	for name, tc := range map[string]struct{ src, msg string }{
		"missing":   {"inc:\n    - nope.sot\nvalues: 1", "line 2: inc: nope.sot: no such file"},
		"cycle":     {"inc:\n    - loop/x.sot\nvalues: 1", "loop/y.sot: line 2: inc: x.sot: includes itself"},
		"clash":     {"inc:\n    - c.sot\nops:\n    half\n        count\nvalues: 1", "line 4: ops: half is declared twice, also in c.sot: line 2"},
		"broken":    {"inc:\n    - bad.sot\nvalues: 1", "line 2: inc: bad.sot: line 1: def: stands alone"},
		"const too": {"inc:\n    - lib/b.sot\ndef:\n    b=1\nvalues: 1", `line 4: def: "b" is declared twice, also in lib/b.sot: line 2`},
	} {
		read := files(map[string]string{
			"/p/c.sot":      "ops:\n    half\n        map: it / 2\n",
			"/p/lib/b.sot":  "def:\n    b=2\n",
			"/p/loop/x.sot": "inc:\n    - y.sot\n",
			"/p/loop/y.sot": "inc:\n    - x.sot\n",
			"/p/bad.sot":    "def: a=1\n",
		})
		doc, err := Parse(tc.src)
		if err != nil {
			t.Fatal(err)
		}
		_, err = Resolve(doc, "/p", read)
		if _, ok := err.(*IncludeError); !ok || !strings.Contains(err.Error(), tc.msg) {
			t.Errorf("%s: %v, want %q", name, err, tc.msg)
		}
	}
}
