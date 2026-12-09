package lang

import (
	"strings"

	"github.com/mrechtien/fluent-shell-commands/spec"
)

// Section is the part of a document a line belongs to: the chain, or the
// declarations (defs: and ops:), which an editor can show apart.
type Section int

const (
	// ChainSection holds the operators the document runs.
	ChainSection Section = iota
	// DefsSection holds defs: with its constants and ops: with its body.
	DefsSection
)

func (s Section) String() string {
	if s == DefsSection {
		return "defs"
	}
	return "chain"
}

// SectionsOf tells for each line which section it belongs to. A top-level
// defs: or ops: starts declarations (also commented out), any other
// top-level operator the chain; deeper lines belong to the top-level line
// above them. Comments indented into a body belong to it; other comments
// and blank lines go with the line that follows them, at the end with the
// line before.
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
		decl := !indented && declares(first)
		switch {
		case isNote(first) && indented && top && !decl:
			// a comment in the body of the top-level line above
		case isNote(first) && !decl:
			notes = append(notes, u)
			continue
		case indented && top:
			// in the body of the top-level line above
		default:
			top = true
			cur = ChainSection
			if decl {
				cur = DefsSection
			}
		}
		flush()
		put(u, cur)
	}
	flush()
	return out
}

// declares reports whether line is defs: or ops:, also commented out.
func declares(line string) bool {
	t := strings.TrimLeft(strings.TrimSpace(line), "# ")
	name, _, ok := strings.Cut(t, ":")
	name = strings.TrimSpace(name)
	return ok && (name == spec.KeywordConsts || name == spec.KeywordOperator)
}
