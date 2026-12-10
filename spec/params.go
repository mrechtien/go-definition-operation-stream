package spec

import (
	"regexp"
	"strings"
)

// paramName is how a param is named: a name ctx can hold.
var paramName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// CutParam reads `name = value`, the way a param is given. ok is false if
// s does not start with a name and a single =.
func CutParam(s string) (name, value string, ok bool) {
	name, value, ok = strings.Cut(s, "=")
	name = strings.TrimSpace(name)
	if !ok || strings.HasPrefix(value, "=") || !paramName.MatchString(name) {
		return "", "", false
	}
	return name, strings.TrimSpace(value), true
}

// SplitParams splits the params written after a colon, name = value; ...
// at the semicolons that start a new param: a part that does not start
// with name = (or, in a declaration, is not a bare name) belongs to the
// value before it, so the ; of a value such as read: path = "a"; lines = true stays in it.
func SplitParams(s string) ([]string, error) {
	parts, err := SplitValues(s)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, p := range parts {
		_, _, named := CutParam(p)
		if len(out) > 0 && !named && !paramName.MatchString(p) {
			out[len(out)-1] += "; " + p
			continue
		}
		out = append(out, p)
	}
	return out, nil
}

// OperationValue reads a value written as an operation line: word: ... or
// ops.<name> ... . ok is false for any other value, a literal or an
// expression. opensBlock is set if the line ends in three single quotes.
func OperationValue(text string, line int) (s Step, opensBlock, ok bool, err error) {
	text = strings.TrimSpace(text)
	name, _, hasColon := strings.Cut(text, ":")
	name = strings.TrimSpace(name)
	if _, called := CalledDef(name); !called && !(hasColon && ValidWord(name)) {
		return Step{}, false, false, nil
	}
	s, opensBlock, err = parseOperation(text, line)
	return s, opensBlock, true, err
}
