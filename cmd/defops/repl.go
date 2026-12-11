package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/charmbracelet/x/term"

	"github.com/mrechtien/go-defops/eval"
	"github.com/mrechtien/go-defops/lang"
	"github.com/mrechtien/go-defops/op"
	"github.com/mrechtien/go-defops/ops"
	"github.com/mrechtien/go-defops/spec"
	"github.com/mrechtien/go-defops/stream"
)

const replHelp = `Lines read from a pipe go into the document one by one: each is checked
against the document, and the chain is previewed on a sample after each
change. New lines go in at the point (at first: the end). A ''' value
continues until its closing ''' line. In a terminal, defops edit is a
full-screen editor instead (? there lists its keys).

  :<n>  :0  :$        put the point below line n, at the top, at the end
  :e [n]              edit line n (default: the line above the point)
  :d [n[-m]]          delete line n, or lines n to m (default: the line above
                      the point); a ''' value goes as a whole
  :u                  undo the last change (again: the one before)
  :show               the document, with line numbers
  :preview [n]        preview again, optionally with n items
  :effects [ask|on|off]
                      whether previews run operations with effects (exec):
                      ask once per command (default), always, or never
  :run                run the document for real, without sample or cache
  :value [name[=value]]
                      a constant's value for previews and :run, kept for the
                      session, never saved; name alone takes it away,
                      nothing lists them
  :save [file]        write the document to file (default: the loaded one)
  :load <file>        replace the document with a file
  :clear              start over with an empty document (:u brings it back)
  :ops                list the operations
  :help               this help
  :quit               leave (or Ctrl-D)
`

// repl reads a document line by line from input that is not a terminal,
// such as a pipe; in a terminal, defops edit is the full-screen editor (tui).
type repl struct {
	s      *lang.Session
	out    io.Writer
	stderr io.Writer
	// ask asks a yes/no question; nil answers no.
	ask  func(question string) bool
	path string // the file loaded or saved last
	// editing is the unit the next input replaces, if any; while editing,
	// the point is above it, and returnTo is where it was before.
	editing  *lang.Unit
	returnTo int
	// partial collects the lines of a block value typed line by line.
	partial string
}

func newRepl(path string, stdout, stderr io.Writer) (*repl, error) {
	r := &repl{out: stdout, stderr: stderr}
	r.s = r.session(path)
	if path != "" {
		if err := r.load(path); err != nil {
			return nil, err
		}
	}
	return r, nil
}

// session starts a session whose commands and relative paths resolve
// against the directory of path, like defops run does.
func (r *repl) session(path string) *lang.Session {
	dir := ""
	if path != "" {
		dir = filepath.Dir(path)
	}
	return lang.NewSession(ops.Registry(), op.Env{Stdout: r.out, Stderr: r.stderr, Dir: dir})
}

// prompt is the prompt for the next input.
func (r *repl) prompt() string {
	if r.partial != "" {
		return "...> "
	}
	return "defops> "
}

// document writes the numbered lines, marking the point and the lines being
// edited; style shades line numbers and markers.
func (r *repl) document(b *strings.Builder, style func(string) string) {
	lines, point := r.s.Lines(), r.s.Point()
	for i, l := range lines {
		if r.editing == nil && i == point {
			b.WriteString(style("▸       (new lines go in here)") + "\n")
		}
		gutter := "  "
		if r.editing != nil && r.editing.Contains(i) {
			gutter, l = "✎ ", style(l)
		}
		fmt.Fprintf(b, "%s%s  %s\n", gutter, style(fmt.Sprintf("%4d", i+1)), l)
	}
}

func dim(s string) string { return "\x1b[2m" + s + "\x1b[0m" }

// handle handles one input and reports whether the session should end.
// Input is a line, or several lines of one block value.
func (r *repl) handle(input string) (quit bool) {
	text := r.partial + input
	if lang.OpenBlock(text) {
		// a block value typed line by line: wait for its closing line
		r.partial = text + "\n"
		return false
	}
	r.partial = ""
	trimmed := strings.TrimSpace(text)
	if !strings.Contains(trimmed, "\n") {
		switch {
		case trimmed == "":
			return false
		case strings.HasPrefix(trimmed, ":"):
			r.cancelEdit()
			return r.command(trimmed[1:])
		}
	}

	var pending spec.Pending
	var err error
	if u := r.editing; u != nil {
		before := len(r.s.Lines())
		if pending, err = r.s.Replace(*u, text); err == nil {
			// back to where the point was, below or above the edited lines
			back := r.returnTo
			if back >= u.To {
				back += len(r.s.Lines()) - before
			}
			r.s.MoveTo(back)
		}
	} else {
		pending, err = r.s.Add(text)
	}
	if err != nil {
		verb := "not added"
		if r.editing != nil {
			verb = "not changed"
		}
		fmt.Fprintf(r.out, "  %s: %v\n", verb, err)
		return false
	}
	r.editing = nil
	switch {
	case pending.Block > 0:
		// wait for the end of the value
	case len(pending.Defs) > 0:
		fmt.Fprintf(r.out, "  ops.%s: indent its operations below it\n", pending.Defs[0].Name)
	case strings.HasPrefix(trimmed, "#"):
	default:
		r.preview()
	}
	return false
}

func (r *repl) command(cmd string) (quit bool) {
	name, arg, _ := strings.Cut(strings.TrimSpace(cmd), " ")
	arg = strings.TrimSpace(arg)
	if name == "goto" {
		name, arg = arg, ""
	}
	if n, err := strconv.Atoi(name); err == nil || name == "$" {
		if name == "$" {
			n = len(r.s.Lines())
		}
		r.s.MoveTo(n)
		return false
	}
	switch name {
	case "q", "quit", "exit":
		return true
	case "h", "help", "?":
		fmt.Fprint(r.out, replHelp)
	case "show":
		r.show()
	case "e", "edit":
		u, err := r.unit(arg)
		if err != nil {
			fmt.Fprintf(r.out, "  :edit: %v\n", err)
			return false
		}
		r.editing, r.returnTo = &u, r.s.Point()
		r.s.MoveTo(u.From) // complete with what is above the line
		text := strings.Join(r.s.Lines()[u.From:u.To], "\n")
		fmt.Fprintf(r.out, "  editing line %d, the next input replaces it: %s\n", u.From+1, text)
	case "d", "del", "delete":
		u, err := r.unit(arg)
		if err == nil {
			err = r.s.Remove(u)
		}
		if err != nil {
			fmt.Fprintf(r.out, "  :delete: %v\n", err)
			return false
		}
		if u.To-u.From == 1 {
			fmt.Fprintf(r.out, "  deleted line %d (:u brings it back)\n", u.From+1)
		} else {
			fmt.Fprintf(r.out, "  deleted lines %d-%d (:u brings them back)\n", u.From+1, u.To)
		}
		r.preview()
	case "u", "undo":
		if !r.s.Undo() {
			fmt.Fprintln(r.out, "  nothing to undo")
			return false
		}
		fmt.Fprintln(r.out, "  undone")
		r.preview()
	case "preview":
		if arg != "" {
			n, err := strconv.Atoi(arg)
			if err != nil || n <= 0 {
				fmt.Fprintf(r.out, "  :preview expects a positive number, got %q\n", arg)
				return false
			}
			r.s.SampleSize = n
		}
		r.preview()
	case "effects":
		switch arg {
		case "":
		case "ask":
			r.s.Effects = lang.Ask
		case "on":
			r.s.Effects = lang.Allow
		case "off":
			r.s.Effects = lang.Deny
		default:
			fmt.Fprintf(r.out, "  :effects expects ask, on or off, got %q\n", arg)
			return false
		}
		fmt.Fprintf(r.out, "  effects in previews: %s\n", r.s.Effects)
	case "run":
		r.run()
	case "value":
		msg, err := valueCommand(r.s, arg)
		if err != nil {
			fmt.Fprintf(r.out, "  :value: %v\n", err)
			return false
		}
		fmt.Fprintln(r.out, "  "+msg)
		if arg != "" {
			r.preview()
		}
	case "save":
		r.save(arg)
	case "load":
		if arg == "" {
			fmt.Fprintln(r.out, "  :load expects a file")
			return false
		}
		if err := r.load(arg); err != nil {
			fmt.Fprintf(r.out, "  error: %v\n", err)
		}
	case "clear":
		r.s.Clear()
		fmt.Fprintln(r.out, "  the document is empty (:u brings it back)")
	case "ops":
		listOps(ops.Registry(), r.out)
	default:
		fmt.Fprintf(r.out, "  unknown command :%s (:help lists them)\n", name)
	}
	return false
}

// cancelEdit drops a pending edit; the point goes back where it was.
func (r *repl) cancelEdit() {
	if r.editing == nil {
		return
	}
	r.editing = nil
	r.s.MoveTo(r.returnTo)
	fmt.Fprintln(r.out, "  (edit cancelled)")
}

// unit reads the lines a command acts on: "" for the line above the point,
// "n" or "n-m" for lines n to m, widened to whole block values.
func (r *repl) unit(arg string) (lang.Unit, error) {
	if arg == "" {
		u, ok := r.s.Current()
		if !ok {
			return lang.Unit{}, errors.New("there is no line above the point")
		}
		return u, nil
	}
	from, to, isRange := strings.Cut(arg, "-")
	if !isRange {
		to = from
	}
	a, errA := strconv.Atoi(strings.TrimSpace(from))
	b, errB := strconv.Atoi(strings.TrimSpace(to))
	if errA != nil || errB != nil || a < 1 || b < a {
		return lang.Unit{}, fmt.Errorf("expected a line number or a range n-m, got %q", arg)
	}
	first, ok := r.s.UnitAt(a - 1)
	last, ok2 := r.s.UnitAt(b - 1)
	if !ok || !ok2 {
		return lang.Unit{}, fmt.Errorf("the document has %d lines", len(r.s.Lines()))
	}
	return lang.Unit{From: first.From, To: last.To}, nil
}

func (r *repl) show() {
	if len(r.s.Lines()) == 0 {
		fmt.Fprintln(r.out, "  the document is empty")
		return
	}
	var b strings.Builder
	r.document(&b, func(s string) string { return s })
	io.WriteString(r.out, b.String())
}

// preview prints a sample of the document's output. Operations with effects
// are asked for, once per command, unless the policy says otherwise.
func (r *repl) preview() {
	for {
		pv, err := r.s.Preview(context.Background())
		if err != nil {
			fmt.Fprintf(r.out, "  the preview failed: %v\n", err)
			return
		}
		if b := pv.Blocked; b != nil {
			question := fmt.Sprintf("  line %d runs %q, which has effects. Run it in previews? [y/N] ", b.Line, b.Text)
			if r.s.Effects == lang.Ask && r.ask != nil && r.ask(question) {
				r.s.Approve(b)
				continue
			}
			fmt.Fprintf(r.out, "  (the preview stops before line %d: %s has effects; :effects on runs them)\n", b.Line, b.Op)
			return
		}
		io.WriteString(r.out, pv.Printed)
		io.WriteString(r.stderr, pv.Stderr)
		for i, it := range pv.Items {
			r.item(it, pv.Ctx[i])
		}
		if pv.More {
			fmt.Fprintln(r.out, "  ...")
		}
		return
	}
}

// item prints an item of a preview with what the chain put into its ctx.
func (r *repl) item(it stream.Item, ctx map[string]any) {
	text := strings.ReplaceAll(eval.Text(it.Value), "\n", "\n    ")
	if names := namesText(it); names != "" {
		text += "    with " + names
	}
	if len(ctx) == 0 {
		fmt.Fprintf(r.out, "  = %s\n", text)
		return
	}
	parts := make([]string, 0, len(ctx))
	for _, name := range slices.Sorted(maps.Keys(ctx)) {
		parts = append(parts, name+"="+eval.Text(ctx[name]))
	}
	fmt.Fprintf(r.out, "  = %s    (ctx: %s)\n", text, strings.Join(parts, ", "))
}

// namesText shows the names a sidechain bound to an item, "" if it has
// none: name=value, ...
func namesText(it stream.Item) string {
	m := it.Names.Map()
	parts := make([]string, 0, len(m))
	for _, name := range slices.Sorted(maps.Keys(m)) {
		parts = append(parts, name+"="+strings.ReplaceAll(eval.Text(m[name]), "\n", " ⏎ "))
	}
	return strings.Join(parts, ", ")
}

func (r *repl) run() {
	out, err := r.s.Run()
	if err != nil {
		fmt.Fprintf(r.out, "  error: %v\n", err)
		return
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	err = out(ctx, func(it stream.Item) bool {
		if it.Value != nil {
			fmt.Fprintln(r.out, eval.Text(it.Value))
		}
		return true
	})
	if err != nil {
		fmt.Fprintf(r.out, "  error: %v\n", err)
	}
}

func (r *repl) save(path string) {
	if path == "" {
		path = r.path
	}
	if path == "" {
		fmt.Fprintln(r.out, "  :save expects a file")
		return
	}
	if err := os.WriteFile(path, []byte(r.s.Text()), 0o644); err != nil {
		fmt.Fprintf(r.out, "  error: %v\n", err)
		return
	}
	r.path = path
	fmt.Fprintf(r.out, "  saved %s\n", path)
}

func (r *repl) load(path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	s := r.session(path)
	s.Effects, s.SampleSize = r.s.Effects, r.s.SampleSize
	if err := s.Load(string(data)); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	r.s, r.path = s, path
	r.show()
	r.preview()
	return nil
}

func editCmd(args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	path := ""
	if len(args) > 0 && !strings.Contains(args[0], "=") {
		path, args = args[0], args[1:]
	}
	// name=value after the file: values for previews, as for a run
	var values map[string]string
	for _, a := range args {
		if !strings.Contains(a, "=") {
			return errors.New("expected at most one file, then name=value for previews\n" + usage)
		}
		name, text, err := eval.ParseOverride(a)
		if err != nil {
			return fmt.Errorf("%s: %w", a, err)
		}
		if values == nil {
			values = map[string]string{}
		}
		values[name] = text
	}
	if f, ok := stdin.(*os.File); ok && isTerminal(f) {
		return runTUI(path, values)
	}
	r, err := newRepl(path, stdout, stderr)
	if err != nil {
		return err
	}
	r.s.Values = values
	return scripted(r, stdin)
}

// valueCommand runs :value with arg: name=value gives a constant a value
// for previews and runs, name alone takes it away, nothing lists them.
// It returns what to tell.
func valueCommand(s *lang.Session, arg string) (string, error) {
	if arg == "" {
		if len(s.Values) == 0 {
			return "no values for previews: :value name=value gives a constant one (v on its line in def:, in the editor)", nil
		}
		var parts []string
		for _, name := range slices.Sorted(maps.Keys(s.Values)) {
			parts = append(parts, name+"="+s.Values[name])
		}
		return "values for previews: " + strings.Join(parts, ", "), nil
	}
	name, text, set := strings.Cut(arg, "=")
	name = strings.TrimSpace(name)
	if !set {
		if err := eval.CheckName(name); err != nil {
			return "", err
		}
		s.ClearValue(name)
		return name + ": no value for previews", nil
	}
	if err := s.SetValue(name, text); err != nil {
		return "", err
	}
	return fmt.Sprintf("%s=%s in previews and runs, for this session (never saved)", name, text), nil
}

// scripted reads the lines from input that is not a terminal, e.g. a pipe.
// Previews do not ask; they stop before operations with effects unless
// `:effects on` says otherwise.
func scripted(r *repl, in io.Reader) error {
	sc := bufio.NewScanner(in)
	for sc.Scan() {
		if r.handle(sc.Text()) {
			return nil
		}
	}
	return sc.Err()
}

// Errors the arrow keys end an input with, to move the point.
// ctxRef matches text ending in a reference to ctx or defs, whose names "."
// completes.
var ctxRef = regexp.MustCompile(`(^|[^A-Za-z0-9_.])(ctx|def)\??$`)

// palette reports whether "." typed after before opens the operation
// palette: where an operation starts, also after the start of its name.
func palette(before string) bool {
	if strings.Contains(before, "\n") {
		return false // the later lines of a ''' value are free text
	}
	word := strings.TrimLeft(before, " \t")
	return word == "" || spec.ValidWord(word)
}

func isTerminal(f *os.File) bool { return term.IsTerminal(f.Fd()) }
