package spec

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Include is a file that inc: names, as written, and its line.
type Include struct {
	Path string
	Line int
}

// Included is a file that Resolve brought in.
type Included struct {
	// Path is the file as shown: relative to the document's directory
	// where it is below it, else absolute.
	Path string
	// By is the file whose inc: names it, "" for the document, and Line
	// that inc: line.
	By   string
	Line int
	// Consts and Operations are the names it declares.
	Consts, Operations []string
}

// At writes a place in a document or in an included file.
func At(file string, line int) string {
	if file == "" {
		return fmt.Sprintf("line %d", line)
	}
	return fmt.Sprintf("%s: line %d", file, line)
}

// IncludeError is a file that inc: names but that cannot be included: it
// cannot be read or parsed, it includes itself, or it declares a name that
// is declared elsewhere.
type IncludeError struct{ Err error }

func (e *IncludeError) Error() string { return e.Err.Error() }
func (e *IncludeError) Unwrap() error { return e.Err }

// Resolve returns doc with the constants and operations of the files that
// its inc: names, and that those include, in front of its own: each file
// once, in the order named, a file's own includes before it. Relative
// paths start at the including file's directory; dir is the document's
// ("" is the working directory). An included file's chain does not run.
// A name declared twice, in any of the files, is an error.
func Resolve(doc *Document, dir string, read func(path string) ([]byte, error)) (*Document, error) {
	if len(doc.Includes) == 0 || doc.resolved {
		return doc, nil
	}
	if dir == "" {
		dir = "."
	}
	root, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	r := &resolver{root: root, read: read, seen: map[string]bool{}, active: map[string]bool{}, consts: map[string]string{}, ops: map[string]string{}}
	out := *doc
	out.Consts, out.Operations, out.Included, out.resolved = nil, nil, nil, true
	if err := r.include(&out, doc, "", root); err != nil {
		return nil, &IncludeError{err}
	}
	for _, k := range doc.Consts {
		if err := r.add(&out, k, nil); err != nil {
			return nil, &IncludeError{err}
		}
	}
	for _, o := range doc.Operations {
		if err := r.add(&out, Const{}, &o); err != nil {
			return nil, &IncludeError{err}
		}
	}
	return &out, nil
}

type resolver struct {
	root         string
	read         func(string) ([]byte, error)
	seen, active map[string]bool   // files included; the ones being read
	consts, ops  map[string]string // where each name is declared
}

// include adds to out what the files that doc (read from file, in dir)
// includes declare.
func (r *resolver) include(out, doc *Document, file, dir string) error {
	for _, inc := range doc.Includes {
		where := At(file, inc.Line) + ": inc: " + inc.Path
		abs := expand(inc.Path)
		if !filepath.IsAbs(abs) {
			abs = filepath.Join(dir, abs)
		}
		abs = filepath.Clean(abs)
		if r.active[abs] {
			return fmt.Errorf("%s: includes itself, through the files it includes", where)
		}
		if r.seen[abs] {
			continue // included already
		}
		r.seen[abs] = true
		data, err := r.read(abs)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("%s: no such file", where)
			}
			return fmt.Errorf("%s: %w", where, err)
		}
		lib, pending, err := ParseDraft(string(data))
		if err == nil {
			err = pending.Err()
		}
		if err != nil {
			return fmt.Errorf("%s: %w", where, err)
		}
		shown := r.shown(abs)
		r.active[abs] = true
		if err := r.include(out, lib, shown, filepath.Dir(abs)); err != nil {
			return err
		}
		r.active[abs] = false
		got := Included{Path: shown, By: file, Line: inc.Line}
		for _, k := range lib.Consts {
			k.File = shown
			if k.Chain != nil {
				c := *k.Chain
				setFile([]*Step{&c}, shown)
				k.Chain = &c
			}
			if err := r.add(out, k, nil); err != nil {
				return err
			}
			got.Consts = append(got.Consts, k.Name)
		}
		for _, o := range lib.Operations {
			o.File = shown
			o.Steps = withFile(o.Steps, shown)
			if err := r.add(out, Const{}, &o); err != nil {
				return err
			}
			got.Operations = append(got.Operations, o.Name)
		}
		out.Included = append(out.Included, got)
	}
	return nil
}

// add adds a constant, or o if it is not nil, unless its name is taken.
func (r *resolver) add(out *Document, k Const, o *Operation) error {
	if o != nil {
		if at, dup := r.ops[o.Name]; dup {
			return fmt.Errorf("%s: ops: %s is declared twice, also in %s", At(o.File, o.Line), o.Name, at)
		}
		r.ops[o.Name] = At(o.File, o.Line)
		out.Operations = append(out.Operations, *o)
		return nil
	}
	if at, dup := r.consts[k.Name]; dup {
		return fmt.Errorf("%s: def: %q is declared twice, also in %s", At(k.File, k.Line), k.Name, at)
	}
	r.consts[k.Name] = At(k.File, k.Line)
	out.Consts = append(out.Consts, k)
	return nil
}

// shown is how a file is named in messages: relative to the document's
// directory where it is below it.
func (r *resolver) shown(abs string) string {
	if rel, err := filepath.Rel(r.root, abs); err == nil && !strings.HasPrefix(rel, "..") {
		return rel
	}
	return abs
}

// expand resolves a leading ~/ to the home directory.
func expand(path string) string {
	if rest, ok := strings.CutPrefix(path, "~/"); ok {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, rest)
		}
	}
	return path
}

// withFile returns a copy of steps, with their children, from file.
func withFile(steps []Step, file string) []Step {
	out := make([]Step, len(steps))
	for i, s := range steps {
		s.File = file
		s.Children = withFile(s.Children, file)
		out[i] = s
	}
	return out
}

func setFile(steps []*Step, file string) {
	for _, s := range steps {
		s.File = file
		s.Children = withFile(s.Children, file)
	}
}
