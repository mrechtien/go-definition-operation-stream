package lang

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/mrechtien/go-definition-operation-stream/spec"
)

// incHint says what an inc: line takes.
const incHint = "inc: - a path, relative to this file or absolute, of a .sot file whose def: and ops: to use; ⇥ lists the files"

// includePaths completes the path of an inc: line: directories, which end
// in /, and .sot files, each described by what it declares. Relative paths
// start at the document's directory.
func (s *Session) includePaths(text string) Completion {
	typedDir, base := "", text
	if i := strings.LastIndex(text, "/"); i >= 0 {
		typedDir, base = text[:i+1], text[i+1:]
	}
	dir := typedDir
	if rest, ok := strings.CutPrefix(dir, "~/"); ok {
		home, err := os.UserHomeDir()
		if err != nil {
			return Completion{Hint: incHint}
		}
		dir = filepath.Join(home, rest)
	}
	if dir == "" {
		dir = "."
	}
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(s.dir(), dir)
	}
	out := Completion{Prefix: text, Hint: incHint}
	self, _ := filepath.Abs(s.Path)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return out
	}
	for _, e := range entries {
		name := e.Name()
		if !strings.HasPrefix(name, base) || (strings.HasPrefix(name, ".") && !strings.HasPrefix(base, ".")) {
			continue
		}
		path := filepath.Join(dir, name)
		info, err := os.Stat(path) // follows links
		abs, _ := filepath.Abs(path)
		switch {
		case err != nil || (s.Path != "" && abs == self):
			continue
		case info.IsDir():
			out.Candidates = append(out.Candidates, Candidate{Value: typedDir + name + "/", Description: "directory", Group: GroupFiles})
		case strings.HasSuffix(name, ".sot"):
			out.Candidates = append(out.Candidates, Candidate{Value: typedDir + name, Description: fileSummary(path), Group: GroupFiles})
		}
	}
	return out
}

// fileSummary describes what the .sot file at path declares.
func fileSummary(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return "cannot be read"
	}
	doc, pending, err := spec.ParseDraft(string(data))
	if err == nil {
		err = pending.Err()
	}
	if err != nil {
		return "has an error: " + err.Error()
	}
	var parts []string
	if names := constNames(doc.Consts); len(names) > 0 {
		parts = append(parts, "def: "+strings.Join(names, ", "))
	}
	if names := opNames(doc.Operations); len(names) > 0 {
		parts = append(parts, "ops: "+strings.Join(names, ", "))
	}
	if len(doc.Includes) > 0 {
		parts = append(parts, fmt.Sprintf("inc: %d more", len(doc.Includes)))
	}
	if len(parts) == 0 {
		return "declares nothing to include"
	}
	return strings.Join(parts, " · ")
}

func constNames(ks []spec.Const) []string {
	out := make([]string, len(ks))
	for i, k := range ks {
		out[i] = k.Name
	}
	return out
}

func opNames(os []spec.Operation) []string {
	out := make([]string, len(os))
	for i, o := range os {
		out[i] = o.Name
	}
	return out
}
