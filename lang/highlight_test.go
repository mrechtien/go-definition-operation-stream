package lang_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/mrechtien/go-defops/lang"
	"github.com/mrechtien/go-defops/ops"
)

var tokenNames = map[lang.Token]string{
	lang.Comment: "comment", lang.Keyword: "kw", lang.Operation: "op", lang.OpsRef: "opsref",
	lang.Param: "param", lang.Const: "const", lang.Punct: "p", lang.String: "str",
	lang.Template: "tpl", lang.Literal: "lit", lang.It: "it", lang.Ctx: "ctx", lang.CtxName: "ctxname",
	lang.Def: "def", lang.DefName: "defname", lang.Function: "fn", lang.ShellVar: "var",
	lang.Key: "key", lang.WordOp: "wordop",
}

// marked renders a line with its spans as [token text].
func marked(line string, spans []lang.Span) string {
	var b strings.Builder
	at := 0
	for _, s := range spans {
		b.WriteString(line[at:s.From])
		fmt.Fprintf(&b, "[%s %s]", tokenNames[s.Token], line[s.From:s.To])
		at = s.To
	}
	b.WriteString(line[at:])
	return b.String()
}

func TestHighlight(t *testing.T) {
	lines := []string{
		"# lists",
		"def:",
		`    api="https://x"`,
		`    url="{{def.api}}/v1"`,
		"    n=exec: date +%Y",
		"    home=$HOME",
		`    port=${PORT:8080}`,
		`    host=${HOST: "localhost"}`,
		"ops:",
		`    get: path; query = {}`,
		"        http: url = def.api + path; query = query",
		"        exec: echo $path $ctx_x $HOME",
		"values: \"a\"; 1; text",
		"map: len(it) > 2 ? true : nil",
		"ops.get: path = \"/x\"",
		"    - query = merge(it, {a: 1})",
		"exec: echo \"$it\" ${def_n} $HOME $path ${ctx_y}",
		"fromJSON: '''",
		"    {\"a\": 1}",
		"    '''",
		"select: .users[].name; .m{(a|\"b c\")}; .l[-1:2]",
		"filter: it.kind in [\"a\"] and not (ctx.m.x > 0) ? {k: it, v: upper(it.s)} : it",
		"map: {",
		"    k: it,",
		"    # note",
		"    l: [1,",
		"        def.x],",
		"}",
		"sum",
		"exec: echo $it_name ${it_x}",
		"sidechain: size",
		"    exec: echo $size $size_k $it",
		"map: [size, it.size]",
	}
	want := []string{
		"[comment # lists]",
		"[kw def:]",
		`    [const api][p =][str "https://x"]`,
		`    [const url][p =][str "][tpl {{][def def][p .][defname api][tpl }}][str /v1"]`,
		"    [const n][p =][op exec][p :] date +%Y",
		"    [const home][p =][var $HOME]",
		"    [const port][p =][var ${PORT][p :][lit 8080][var }]",
		`    [const host][p =][var ${HOST][p :] [str "localhost"][var }]`,
		"[kw ops:]",
		`    [op get][p :] [param path][p ;] [param query] [p =] [p {][p }]`,
		"        [op http][p :] [param url] [p =] [def def][p .][defname api] [p +] [param path][p ;] [param query] [p =] [param query]",
		"        [op exec][p :] echo [param $path] [ctx $ctx_][ctxname x] [var $HOME]",
		"[op values][p :] [str \"a\"][p ;] [lit 1][p ;] [str text]",
		"[op map][p :] [fn len][p (][it it][p )] [p >] [lit 2] [p ?] [lit true] [p :] [lit nil]",
		"[opsref ops.][op get][p :] [param path] [p =] [str \"/x\"]",
		"    [p -] [param query] [p =] [fn merge][p (][it it][p ,] [p {][key a][p :] [lit 1][p }][p )]",
		"[op exec][p :] echo \"[it $it]\" [defname ${def_n}] [var $HOME] [var $path] [ctx ${ctx_][ctxname y}]",
		"[op fromJSON][p :] [p ''']",
		"    [str {\"a\": 1}]",
		"    [p ''']",
		"[op select][p :] [p .][key users][p [][p ]][p .][key name][p ;] [p .][key m][p {][p (][key a][p |][str \"b c\"][p )][p }][p ;] [p .][key l][p [][lit -1][p :][lit 2][p ]]",
		"[op filter][p :] [it it][p .][key kind] [wordop in] [p [][str \"a\"][p ]] [wordop and] [wordop not] [p (][ctx ctx][p .][ctxname m][p .][key x] [p >] [lit 0][p )] [p ?] [p {][key k][p :] [it it][p ,] [key v][p :] [fn upper][p (][it it][p .][key s][p )][p }] [p :] [it it]",
		"[op map][p :] [p {]",
		"    [key k][p :] [it it][p ,]",
		"    [comment # note]",
		"    [key l][p :] [p [][lit 1][p ,]",
		"        [def def][p .][defname x][p ]][p ,]",
		"[p }]",
		"[op sum]",
		"[op exec][p :] echo [it $it_][key name] [it ${it_][key x}]",
		"[op sidechain][p :] [it size]",
		"    [op exec][p :] echo [it $size] [it $size_][key k] [it $it]",
		"[op map][p :] [p [][it size][p ,] [it it][p .][key size][p ]]",
	}
	got := lang.Highlight(ops.Registry(), lines)
	for i, l := range lines {
		if m := marked(l, got[i]); m != want[i] {
			t.Errorf("line %d:\n got %s\nwant %s", i+1, m, want[i])
		}
	}
}

// TestHighlightExecParams checks that the - lines below exec read as its
// params, while its line stays a shell line.
func TestHighlightExecParams(t *testing.T) {
	lines := []string{
		`exec: rsync "$@" $it`,
		`    - ok = [0, 24]`,
		`    - args = [it]`,
	}
	want := []string{
		`[op exec][p :] rsync "$@" [it $it]`,
		`    [p -] [param ok] [p =] [p [][lit 0][p ,] [lit 24][p ]]`,
		`    [p -] [param args] [p =] [p [][it it][p ]]`,
	}
	got := lang.Highlight(ops.Registry(), lines)
	for i, l := range lines {
		if m := marked(l, got[i]); m != want[i] {
			t.Errorf("line %d:\n got %s\nwant %s", i+1, m, want[i])
		}
	}
}

func TestHighlightPeekLine(t *testing.T) {
	lines := []string{
		`peek: exec: rsync "$@" $it`,
		`    - ok = [0, 24]`,
		`peek: exec: '''`,
		`    echo $it`,
		`    '''`,
		`peek: map: it`,
	}
	want := []string{
		`[op peek][p :] [op exec][p :] rsync "$@" [it $it]`,
		`    [p -] [param ok] [p =] [p [][lit 0][p ,] [lit 24][p ]]`,
		`[op peek][p :] [op exec][p :] [p ''']`,
		`    [str echo $it]`,
		`    [p ''']`,
		`[op peek][p :] [op map][p :] [it it]`,
	}
	got := lang.Highlight(ops.Registry(), lines)
	for i, l := range lines {
		if m := marked(l, got[i]); m != want[i] {
			t.Errorf("line %d:\n got %s\nwant %s", i+1, m, want[i])
		}
	}
}

func TestHighlightSwitch(t *testing.T) {
	lines := []string{
		`switch`,
		`    case: it > 1`,
		`        map: "big"`,
		`    default`,
	}
	want := []string{
		`[op switch]`,
		`    [op case][p :] [it it] [p >] [lit 1]`,
		`        [op map][p :] [str "big"]`,
		`    [op default]`,
	}
	got := lang.Highlight(ops.Registry(), lines)
	for i, l := range lines {
		if m := marked(l, got[i]); m != want[i] {
			t.Errorf("line %d:\n got %s\nwant %s", i+1, m, want[i])
		}
	}
}
