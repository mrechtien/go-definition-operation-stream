package lang

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/mrechtien/go-definition-operation-stream/op"
	"github.com/mrechtien/go-definition-operation-stream/ops"
)

func TestShellWord(t *testing.T) {
	cases := []struct {
		text, word string
		command    bool
	}{
		{"", "", true},
		{"ca", "ca", true},
		{"cat ", "", false},
		{"cat ex", "ex", false},
		{"cat a | gr", "gr", true},
		{"cd x && l", "l", true},
		{"cd x; ", "", true},
		{"echo $(da", "da", true},
		{"A=1 B=2 ls", "ls", true},
		{"A=1 ls x", "x", false},
		{"cat > ou", "ou", false},
		{`cat my\ fi`, `my\ fi`, false},
		{`cat "my fi`, `"my fi`, false},
		{`echo "a | b" c`, "c", false},
	}
	for _, c := range cases {
		word, command := shellWord(c.text)
		if word != c.word || command != c.command {
			t.Errorf("shellWord(%q) = %q, %v; want %q, %v", c.text, word, command, c.word, c.command)
		}
	}
}

func TestCompleteShell(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	work := filepath.Join(dir, "work")
	for _, d := range []string{bin, filepath.Join(work, "sub dir"), filepath.Join(work, "src")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	files := map[string]os.FileMode{
		filepath.Join(bin, "mycmd"):             0o755,
		filepath.Join(bin, "mydata"):            0o644, // not executable
		filepath.Join(work, "notes.txt"):        0o644,
		filepath.Join(work, "run.sh"):           0o755,
		filepath.Join(work, ".hidden"):          0o644,
		filepath.Join(work, "sub dir", "a.txt"): 0o644,
	}
	for f, mode := range files {
		if err := os.WriteFile(f, nil, mode); err != nil {
			t.Fatal(err)
		}
	}
	env := op.Env{Dir: work, LookupEnv: func(k string) (string, bool) {
		if k == "PATH" {
			return bin, true
		}
		return "", false
	}}
	s := NewSession(ops.Registry(), env)
	if _, err := s.Add("set: ctx.name = 1"); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		line   string
		prefix string
		want   []string
	}{
		{"exec: myc", "myc", []string{"mycmd "}},
		{"exec: ech", "ech", []string{"echo "}},
		{"exec: cat ", "", []string{"notes.txt ", "run.sh ", "src/", `sub\ dir/`}},
		{"exec: cat s", "s", []string{"src/", `sub\ dir/`}},
		{`exec: cat sub\ dir/`, `sub\ dir/`, []string{`sub\ dir/a.txt `}},
		{`exec: cat "sub dir/`, `"sub dir/`, []string{`"sub dir/a.txt" `}},
		{"exec: cat .h", ".h", []string{".hidden "}},
		{"exec: ./", "./", []string{"./run.sh ", "./src/", `./sub\ dir/`}}, // a command: executables and directories
		{"exec: ls | myc", "myc", []string{"mycmd "}},
		{"exec: echo $ctx_na", "ctx_na", []string{"ctx_name"}},
		{"exec: echo $HOME/x", "$HOME/x", nil},
		{"exec: '''\n    cat no", "no", []string{"notes.txt "}},
		{"    - cat no", "no", []string{"notes.txt "}},
	}
	if _, err := s.Add("exec: echo"); err != nil {
		t.Fatal(err)
	}
	s.MoveTo(1) // below the set, above the exec: "- " lines need an operation above, so test those last
	for _, c := range cases[:len(cases)-1] {
		got := s.Complete(c.line, len(c.line))
		if !got.Shell || got.Prefix != c.prefix || !reflect.DeepEqual(candidateValues(got), c.want) {
			t.Errorf("%q: prefix %q, %v (shell %v); want %q, %v", c.line, got.Prefix, candidateValues(got), got.Shell, c.prefix, c.want)
		}
	}
	s.MoveTo(2)
	last := cases[len(cases)-1]
	if got := s.Complete(last.line, len(last.line)); !reflect.DeepEqual(candidateValues(got), last.want) {
		t.Errorf("%q: %v, want %v", last.line, candidateValues(got), last.want)
	}
	if got := s.Complete("map: it", 7); got.Shell {
		t.Error("an expression is not a shell line")
	}
}

func candidateValues(c Completion) []string {
	var out []string
	for _, cand := range c.Candidates {
		out = append(out, cand.Value)
	}
	return out
}

func TestCompleteRawNotShell(t *testing.T) {
	s := NewSession(ops.Registry(), op.Env{})
	c := s.Complete("fromjson: {\"a", len("fromjson: {\"a"))
	if c.Shell || len(c.Candidates) > 0 || !strings.Contains(c.Hint, "as written") {
		t.Errorf("fromjson's text is not a shell line: %+v", c)
	}
}
