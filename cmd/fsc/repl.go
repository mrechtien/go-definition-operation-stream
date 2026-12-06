package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/reeflective/readline"

	"github.com/mrechtien/fluent-shell-commands/eval"
	"github.com/mrechtien/fluent-shell-commands/lang"
	"github.com/mrechtien/fluent-shell-commands/op"
	"github.com/mrechtien/fluent-shell-commands/ops"
	"github.com/mrechtien/fluent-shell-commands/stream"
)

const replHelp = `Type a chain line by line: every line is checked against the lines above,
and the chain is previewed on a sample after each one. Tab completes
operators and ctx names, and describes what an operator expects.

  :show               the document, with line numbers
  :undo               remove the last line
  :preview [n]        preview again, optionally with n items
  :effects [ask|on|off]
                      whether previews run operators with effects (exec):
                      ask once per line (default), always, or never
  :run                run the document for real, without sample or cache
  :save [file]        write the document to file (default: the loaded one)
  :load <file>        replace the document with a file
  :clear              start over with an empty document
  :ops                list the operators
  :help               this help
  :quit               leave (or Ctrl-D)
`

// repl handles the lines of an interactive session. It knows nothing about
// the terminal, so it can be driven by readline or by plain input.
type repl struct {
	s      *lang.Session
	out    io.Writer
	stderr io.Writer
	// ask asks a yes/no question; nil answers no.
	ask  func(question string) bool
	path string // the file loaded or saved last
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
// against the directory of path, like fsc run does.
func (r *repl) session(path string) *lang.Session {
	dir := ""
	if path != "" {
		dir = filepath.Dir(path)
	}
	return lang.NewSession(ops.Registry(), op.Env{Stdout: r.out, Stderr: r.stderr, Dir: dir})
}

// prompt is the prompt for the next line.
func (r *repl) prompt() string {
	if r.s.Pending().Block > 0 {
		return "...> "
	}
	return "fsc> "
}

// handle handles one line and reports whether the session should end.
func (r *repl) handle(line string) (quit bool) {
	inBlock := r.s.Pending().Block > 0
	trimmed := strings.TrimSpace(line)
	switch {
	case inBlock:
		// inside a """ value every line is content, even ":..." and blanks
	case trimmed == "":
		return false
	case strings.HasPrefix(trimmed, ":"):
		return r.command(trimmed[1:])
	}

	pending, err := r.s.Add(line)
	if err != nil {
		fmt.Fprintf(r.out, "  error: %v\n", err)
		return false
	}
	switch {
	case pending.Block > 0:
		// wait for the end of the block
	case len(pending.Defs) > 0:
		fmt.Fprintf(r.out, "  def %s: indent its operators below it\n", pending.Defs[0].Name)
	case strings.HasPrefix(trimmed, "#"):
	default:
		r.preview()
	}
	return false
}

func (r *repl) command(cmd string) (quit bool) {
	name, arg, _ := strings.Cut(strings.TrimSpace(cmd), " ")
	arg = strings.TrimSpace(arg)
	switch name {
	case "q", "quit", "exit":
		return true
	case "h", "help", "?":
		fmt.Fprint(r.out, replHelp)
	case "show":
		r.show()
	case "undo":
		if l, ok := r.s.Undo(); ok {
			fmt.Fprintf(r.out, "  removed: %s\n", l)
		} else {
			fmt.Fprintln(r.out, "  the document is empty")
		}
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
		r.s.Reset()
		fmt.Fprintln(r.out, "  the document is empty")
	case "ops":
		listOps(ops.Registry(), r.out)
	default:
		fmt.Fprintf(r.out, "  unknown command :%s (:help lists them)\n", name)
	}
	return false
}

func (r *repl) show() {
	lines := r.s.Lines()
	if len(lines) == 0 {
		fmt.Fprintln(r.out, "  the document is empty")
		return
	}
	for i, l := range lines {
		fmt.Fprintf(r.out, "%4d  %s\n", i+1, l)
	}
}

// preview prints a sample of the document's output. Operators with effects
// are asked for, once per line, unless the policy says otherwise.
func (r *repl) preview() {
	for {
		pv, err := r.s.Preview(context.Background())
		if err != nil {
			fmt.Fprintf(r.out, "  error: %v\n", err)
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
		for _, it := range pv.Items {
			r.item(it)
		}
		if pv.More {
			fmt.Fprintln(r.out, "  ...")
		}
		return
	}
}

// item prints an item of a preview with what the chain put into its ctx.
func (r *repl) item(it stream.Item) {
	text := strings.ReplaceAll(eval.Text(it.Value), "\n", "\n    ")
	if it.Vars.Len() == 0 {
		fmt.Fprintf(r.out, "  = %s\n", text)
		return
	}
	vars := it.Vars.Map()
	parts := make([]string, 0, len(vars))
	for _, name := range it.Vars.Names() {
		parts = append(parts, name+"="+eval.Text(vars[name]))
	}
	fmt.Fprintf(r.out, "  = %s    (ctx: %s)\n", text, strings.Join(parts, ", "))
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

func replCmd(args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	if len(args) > 1 {
		return errors.New("expected at most one file\n" + usage)
	}
	path := ""
	if len(args) == 1 {
		path = args[0]
	}
	r, err := newRepl(path, stdout, stderr)
	if err != nil {
		return err
	}
	if f, ok := stdin.(*os.File); ok && isTerminal(f) {
		return interactive(r)
	}
	return scripted(r, stdin)
}

// scripted reads the lines from input that is not a terminal, e.g. a pipe.
// Previews do not ask; they stop before operators with effects unless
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

// interactive reads the lines with a line editor that completes and hints.
func interactive(r *repl) error {
	sh := readline.NewShell()
	asking := ""
	sh.Prompt.Primary(func() string {
		if asking != "" {
			return asking
		}
		return r.prompt()
	})
	sh.Completer = func(line []rune, cursor int) readline.Completions {
		if asking != "" {
			return readline.Completions{}
		}
		return completions(r.s, string(line[:cursor]))
	}
	r.ask = func(question string) bool {
		asking = question
		defer func() { asking = "" }()
		answer, err := sh.Readline()
		return err == nil && strings.EqualFold(strings.TrimSpace(answer), "y")
	}
	fmt.Fprintln(r.out, "fsc: type a chain line by line; Tab completes, :help lists the commands")
	for {
		line, err := sh.Readline()
		switch {
		case errors.Is(err, io.EOF):
			return nil
		case errors.Is(err, readline.ErrInterrupt):
			continue
		case err != nil:
			return err
		}
		if r.handle(line) {
			return nil
		}
	}
}

// completions adapts lang completions to readline, which replaces the
// blank-separated word before the cursor: candidates are widened to that
// word. Values are inserted as they are (readline adds no space; its
// NoSpace would remove a candidate's last character on the next key).
func completions(s *lang.Session, before string) readline.Completions {
	c := s.Complete(before, len(before))
	word := before[strings.LastIndexAny(before, " \t")+1:]
	lead := ""
	if strings.HasSuffix(word, c.Prefix) {
		lead = word[:len(word)-len(c.Prefix)]
	}
	values := make([]readline.Completion, 0, len(c.Candidates))
	for _, cand := range c.Candidates {
		values = append(values, readline.Completion{
			Value:       lead + cand.Value,
			Display:     cand.Value,
			Description: cand.Description,
			Tag:         cand.Group,
		})
	}
	comps := readline.CompleteRaw(values)
	comps.PREFIX = word
	if c.Hint != "" {
		comps = comps.Usage("%s", c.Hint)
	}
	return comps
}

func isTerminal(f *os.File) bool {
	st, err := f.Stat()
	return err == nil && st.Mode()&os.ModeCharDevice != 0
}
