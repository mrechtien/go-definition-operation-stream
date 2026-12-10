package lang

import (
	"strings"

	"github.com/mrechtien/go-definition-operation-stream/spec"
)

// Section is the part of a document a line belongs to: the chain, the
// operation declarations (ops:), the constants (def:) or the includes
// (inc:), which an editor can show apart.
type Section int

const (
	// ChainSection holds the operations the document runs.
	ChainSection Section = iota
	// OpsSection holds each ops: with its body.
	OpsSection
	// ConstsSection holds def: with its constants.
	ConstsSection
	// IncSection holds inc: with the paths of the files it includes.
	IncSection
)

func (s Section) String() string {
	switch s {
	case OpsSection:
		return spec.KeywordOperation + ":"
	case ConstsSection:
		return spec.KeywordConsts + ":"
	case IncSection:
		return spec.KeywordIncludes + ":"
	}
	return "chain"
}

// SectionsOf tells for each line which section it belongs to. A top-level
// def: or ops: starts its section (also commented out), any other
// top-level operation the chain; deeper lines belong to the top-level line
// above them. Comments indented into a body belong to it; comments at the
// start of a line, and blank lines, go with the line that follows them. At
// the end, with no line after them, comments at the start of a line go to
// the chain, the last section (such as the chain's only operation,
// commented out), and blank lines before them with the line before.
func SectionsOf(lines []string) []Section {
	out := make([]Section, len(lines))
	cur := ChainSection
	var notes []Unit
	put := func(u Unit, s Section) {
		for i := u.From; i < u.To; i++ {
			out[i] = s
		}
	}
	flush := func() {
		for _, n := range notes {
			put(n, cur)
		}
		notes = notes[:0]
	}
	top := false // a top-level line was seen
	for _, u := range UnitsOf(lines) {
		first := lines[u.From]
		indented := blanks(first) > 0
		decl := ChainSection
		if !indented {
			decl = declares(first)
		}
		switch {
		case isNote(first) && indented && top && decl == ChainSection:
			// a comment in the body of the top-level line above
		case isNote(first) && decl == ChainSection:
			notes = append(notes, u)
			continue
		case indented && top:
			// in the body of the top-level line above
		default:
			top = true
			cur = decl
		}
		flush()
		put(u, cur)
	}
	for i, n := range notes {
		if strings.TrimSpace(lines[n.From]) != "" {
			// a comment: it and what follows it go to the chain
			for _, rest := range notes[i:] {
				put(rest, ChainSection)
			}
			notes = notes[:i]
			break
		}
	}
	flush()
	return out
}

// declares returns the section a top-level line starts when it is def: or
// ops:, also commented out, and else ChainSection.
func declares(line string) Section {
	t := strings.TrimLeft(strings.TrimSpace(line), "# ")
	name, _, ok := strings.Cut(t, ":")
	switch name = strings.TrimSpace(name); {
	case ok && name == spec.KeywordConsts:
		return ConstsSection
	case ok && name == spec.KeywordOperation:
		return OpsSection
	case ok && name == spec.KeywordIncludes:
		return IncSection
	}
	return ChainSection
}
