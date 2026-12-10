package spec

import "strings"

// Brackets follows the brackets of a line of a value, outside of quotes:
// given those open before the line, it returns those open after it.
// Strings do not go on over lines, so quotes start fresh on each line.
func Brackets(open []byte, line string) []byte {
	open = append([]byte(nil), open...)
	for i := 0; i < len(line); i++ {
		switch c := line[i]; c {
		case '"', '\'', '`':
			for i++; i < len(line) && line[i] != c; i++ {
				if line[i] == '\\' && c != '`' {
					i++
				}
			}
		case '[', '{', '(':
			open = append(open, c)
		case ']', '}', ')':
			if len(open) > 0 {
				open = open[:len(open)-1]
			}
		}
	}
	return open
}

// OpensBrackets reports whether a line ends with a [ or { that it leaves
// open: its value goes on over the lines below, up to the one that closes
// it. A comment never opens one.
func OpensBrackets(line string) bool {
	t := strings.TrimSpace(line)
	if t == "" || t[0] == '#' {
		return false
	}
	last := t[len(t)-1]
	return (last == '[' || last == '{') && len(Brackets(nil, t)) > 0
}
