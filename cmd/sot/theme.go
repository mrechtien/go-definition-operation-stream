package main

import (
	"strings"

	"github.com/mrechtien/go-definition-operation-stream/lang"
)

// theme styles the tokens of the language (lang.Highlight), as SGR
// parameters in 256 colors. The idea: what a line does stands out (the
// operation in bold), what a reader names is colored by where it lives
// (it, ctx, def, ops each their own hue, the same at the declaration and
// where it is read, in a shell line too), data is muted (strings light
// gray, numbers tan)
// and syntax recedes (punctuation and comments gray).
var theme = map[lang.Token]string{
	lang.Comment:   "3;38;5;244", // italic gray
	lang.Keyword:   "1;38;5;183", // bold light purple: def: ops: inc:
	lang.Operation: "1",          // bold, in the terminal's own color
	lang.OpsRef:    "38;5;73",    // teal: ops. of a declared operation
	lang.Param:     "38;5;114",   // green
	lang.Const:     "38;5;176",   // pink, as def.<name>
	lang.Punct:     "38;5;245",   // gray
	lang.String:    "38;5;250",   // light gray
	lang.Template:  "1;38;5;214", // bold orange: {{ }}
	lang.Literal:   "38;5;180",   // tan: numbers, true, false, nil
	lang.It:        "1;38;5;222", // bold yellow
	lang.Ctx:       "1;38;5;75",  // bold blue
	lang.CtxName:   "38;5;75",    // blue
	lang.Def:       "38;5;176",   // pink
	lang.DefName:   "38;5;176",   // pink
	lang.ShellVar:  "38;5;110",   // steel blue: other $vars of a shell line, from the environment
	lang.Function:  "38;5;152",   // pale cyan: upper(it)
	lang.Key:       "38;5;150",   // pale green, near the params: keys, fields, selector names
	lang.WordOp:    "38;5;183",   // light purple, as the keywords: in, and, not, ...
}

// sgrLine is the background of the focused lines: a dark blue band, apart
// from the reversed status line, on which the colors of the text stay
// readable.
const sgrLine = "\x1b[48;5;24m"

// paint styles line by its spans. base is the style to return to after
// each part, such as the focused lines' background.
func paint(line string, spans []lang.Span, base string) string {
	var b strings.Builder
	b.WriteString(base)
	at := 0
	for _, s := range spans {
		if s.From < at || s.To > len(line) {
			continue
		}
		b.WriteString(line[at:s.From])
		style, ok := theme[s.Token]
		if !ok {
			b.WriteString(line[s.From:s.To])
		} else {
			b.WriteString("\x1b[" + style + "m" + line[s.From:s.To] + sgrReset + base)
		}
		at = s.To
	}
	b.WriteString(line[at:])
	if base != "" {
		b.WriteString(sgrReset)
	}
	return b.String()
}
