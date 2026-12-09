package lang

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

var assignName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// Groups of shell candidates.
const (
	GroupCommands = "commands"
	GroupBuiltins = "shell builtins"
	GroupFiles    = "files"
)

// builtins are the commands of a POSIX shell that are not files on $PATH.
var builtins = []string{
	"alias", "break", "cd", "command", "continue", "echo", "eval", "exec",
	"exit", "export", "false", "getopts", "kill", "printf", "pwd", "read",
	"readonly", "return", "set", "shift", "test", "times", "trap", "true",
	"type", "ulimit", "umask", "unalias", "unset", "wait",
}

// shellWord returns the word being typed at the end of a shell line, as
// written (quotes and escapes included), and whether it is in command
// position: the first word of a command, after |, ;, &, ( or `, or after
// variable assignments such as A=1.
func shellWord(text string) (word string, command bool) {
	expect := true // the next word starts a command
	start, inWord := 0, false
	var quote byte
	begin := func(i int) {
		if !inWord {
			start, inWord, command = i, true, expect
		}
	}
	end := func(i int) {
		if inWord {
			inWord = false
			// an assignment before a command keeps the command position
			name, _, isAssign := strings.Cut(text[start:i], "=")
			expect = command && isAssign && assignName.MatchString(name)
		}
	}
	for i := 0; i < len(text); i++ {
		ch := text[i]
		if quote != 0 {
			if ch == quote {
				quote = 0
			} else if ch == '\\' && quote == '"' {
				i++
			}
			continue
		}
		switch {
		case ch == '\\':
			begin(i)
			i++
		case ch == '\'' || ch == '"':
			begin(i)
			quote = ch
		case ch == ' ' || ch == '\t' || ch == '\n':
			end(i)
		case strings.IndexByte("|;&()`", ch) >= 0:
			end(i)
			inWord, expect = false, true
		case ch == '<' || ch == '>':
			end(i)
			inWord, expect = false, false
		default:
			begin(i)
		}
	}
	if !inWord {
		return "", expect
	}
	return text[start:], command
}

// shellPaths completes a word as a path: directories end in /, other
// entries in a space. Only directories and executables are offered for
// commands.
func (s *Session) shellPaths(word string, commands bool) []Candidate {
	text, quote := unescape(word)
	typedDir, base := "", text
	if i := strings.LastIndex(text, "/"); i >= 0 {
		typedDir, base = text[:i+1], text[i+1:]
	}
	dir := typedDir
	if rest, ok := strings.CutPrefix(dir, "~/"); ok {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil
		}
		dir = filepath.Join(home, rest)
	}
	if dir == "" {
		dir = "."
	}
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(s.dir(), dir)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []Candidate
	for _, e := range entries {
		name := e.Name()
		if !strings.HasPrefix(name, base) || (strings.HasPrefix(name, ".") && !strings.HasPrefix(base, ".")) {
			continue
		}
		info, err := os.Stat(filepath.Join(dir, name)) // follows links
		if err != nil {
			continue
		}
		isDir := info.IsDir()
		if commands && !isDir && info.Mode()&0o111 == 0 {
			continue
		}
		value := escape(typedDir+name, quote)
		if isDir {
			value += "/"
		} else {
			if quote != 0 {
				value += string(quote)
			}
			value += " "
		}
		out = append(out, Candidate{Value: value, Group: GroupFiles})
	}
	return out
}

// shellCommands completes a command name: shell builtins and the
// executables on $PATH.
func (s *Session) shellCommands(prefix string) []Candidate {
	var out []Candidate
	for _, b := range builtins {
		if strings.HasPrefix(b, prefix) {
			out = append(out, Candidate{Value: b + " ", Group: GroupBuiltins})
		}
	}
	for _, c := range s.pathCommands() {
		if strings.HasPrefix(c, prefix) && !slices.Contains(builtins, c) {
			out = append(out, Candidate{Value: c + " ", Group: GroupCommands})
		}
	}
	return out
}

// pathCommands lists the executables on $PATH, once per session.
func (s *Session) pathCommands() []string {
	if s.commands != nil {
		return s.commands
	}
	path := os.Getenv("PATH")
	if s.env.LookupEnv != nil {
		path, _ = s.env.LookupEnv("PATH")
	}
	seen := map[string]bool{}
	for _, dir := range filepath.SplitList(path) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if seen[e.Name()] {
				continue
			}
			info, err := os.Stat(filepath.Join(dir, e.Name()))
			if err == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
				seen[e.Name()] = true
			}
		}
	}
	s.commands = make([]string, 0, len(seen))
	for name := range seen {
		s.commands = append(s.commands, name)
	}
	slices.Sort(s.commands)
	return s.commands
}

// dir is where relative paths of shell lines start.
func (s *Session) dir() string {
	if s.env.Dir != "" {
		return s.env.Dir
	}
	wd, _ := os.Getwd()
	return wd
}

// unescape reads a shell word as typed: an opening quote is dropped and
// returned, backslash escapes outside quotes are resolved.
func unescape(word string) (string, byte) {
	if word != "" && (word[0] == '\'' || word[0] == '"') {
		return word[1:], word[0]
	}
	var b strings.Builder
	for i := 0; i < len(word); i++ {
		if word[i] == '\\' && i+1 < len(word) {
			i++
		}
		b.WriteByte(word[i])
	}
	return b.String(), 0
}

// escape writes a path the way it is typed: inside an open quote as it is,
// otherwise with a backslash before characters the shell would take.
func escape(path string, quote byte) string {
	if quote != 0 {
		return string(quote) + path
	}
	var b strings.Builder
	for i := 0; i < len(path); i++ {
		if strings.IndexByte(" \t'\"\\$&|;()<>*?[]{}!#`", path[i]) >= 0 {
			b.WriteByte('\\')
		}
		b.WriteByte(path[i])
	}
	return b.String()
}
