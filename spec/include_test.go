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
	doc, err := Parse("inc:\n    - lib/a.dos\n    # a note\n    - /abs/b.dos\nvalues: 1")
	if err != nil {
		t.Fatal(err)
	}
	if want := []Include{{"lib/a.dos", 2}, {"/abs/b.dos", 4}}; !reflect.DeepEqual(doc.Includes, want) {
		t.Errorf("%+v", doc.Includes)
	}
	for src, msg := range map[string]string{
		"inc: a.dos\nvalues: 1":                     "line 1: inc: stands alone",
		"inc:\n    a.dos\nvalues: 1":                "line 2: inc: one - path per line",
		"inc:\n- a.dos\nvalues: 1":                  "line 2: inc: one - path per line, indented below it",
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
		"/p/lib/a.dos": "inc:\n    - b.dos\ndef:\n    a=1\nops:\n    twice\n        map: it * 2\nvalues: 99\n",
		"/p/lib/b.dos": "def:\n    b=map: 2\n",
		"/p/c.dos":     "inc:\n    - lib/b.dos\nops:\n    half\n        map: it / 2\n",
	})
	doc, err := Parse("inc:\n    - lib/a.dos\n    - c.dos\ndef:\n    n=3\nvalues: 1")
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
	if want := []string{"lib/b.dos: line 2 b", "lib/a.dos: line 4 a", "line 5 n"}; !reflect.DeepEqual(consts, want) {
		t.Errorf("consts %q", consts)
	}
	if want := []string{"lib/a.dos: line 6 twice", "c.dos: line 4 half"}; !reflect.DeepEqual(ops, want) {
		t.Errorf("ops %q", ops)
	}
	if r.Consts[0].Chain.File != "lib/b.dos" || r.Operations[0].Steps[0].File != "lib/a.dos" {
		t.Errorf("steps know their file: %+v %+v", r.Consts[0].Chain, r.Operations[0].Steps[0])
	}
	if shape(r.Steps) != "values(1)" {
		t.Errorf("an included chain does not run: %s", shape(r.Steps))
	}
	var got []string
	for _, f := range r.Included {
		got = append(got, f.Path+" by "+At(f.By, f.Line))
	}
	if want := []string{"lib/b.dos by lib/a.dos: line 2", "lib/a.dos by line 2", "c.dos by line 3"}; !reflect.DeepEqual(got, want) {
		t.Errorf("included %q", got)
	}
	if again, err := Resolve(r, "/p", read); err != nil || len(again.Consts) != 3 {
		t.Errorf("resolving twice: %v, %+v", err, again)
	}

	for name, tc := range map[string]struct{ src, msg string }{
		"missing":   {"inc:\n    - nope.dos\nvalues: 1", "line 2: inc: nope.dos: no such file"},
		"cycle":     {"inc:\n    - loop/x.dos\nvalues: 1", "loop/y.dos: line 2: inc: x.dos: includes itself"},
		"clash":     {"inc:\n    - c.dos\nops:\n    half\n        count\nvalues: 1", "line 4: ops: half is declared twice, also in c.dos: line 2"},
		"broken":    {"inc:\n    - bad.dos\nvalues: 1", "line 2: inc: bad.dos: line 1: def: stands alone"},
		"const too": {"inc:\n    - lib/b.dos\ndef:\n    b=1\nvalues: 1", `line 4: def: "b" is declared twice, also in lib/b.dos: line 2`},
	} {
		read := files(map[string]string{
			"/p/c.dos":      "ops:\n    half\n        map: it / 2\n",
			"/p/lib/b.dos":  "def:\n    b=2\n",
			"/p/loop/x.dos": "inc:\n    - y.dos\n",
			"/p/loop/y.dos": "inc:\n    - x.dos\n",
			"/p/bad.dos":    "def: a=1\n",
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
