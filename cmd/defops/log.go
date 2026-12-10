package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/mrechtien/go-defops/engine"
)

// logEnv names the environment variable that sets the log level when no
// flag does: warn (the default), info or debug.
const logEnv = "DEFOPS_LOG"

// logFlags adds -v and -debug to fs. The function it returns, called once
// fs is parsed, gives the logger they ask for, writing to w.
func logFlags(fs *flag.FlagSet, w io.Writer) func() (*slog.Logger, error) {
	verbose := fs.Bool("v", false, "log the phases of loading and running to stderr")
	debug := fs.Bool("debug", false, "log -v and the details of each step, and every item it emits")
	return func() (*slog.Logger, error) {
		level := slog.LevelWarn
		switch {
		case *debug:
			level = slog.LevelDebug
		case *verbose:
			level = slog.LevelInfo
		default:
			l, err := envLevel(os.Getenv(logEnv))
			if err != nil {
				return nil, err
			}
			level = l
		}
		return slog.New(newLineHandler(w, level)), nil
	}
}

// envLevel reads the level DEFOPS_LOG names; "" is warn.
func envLevel(name string) (slog.Level, error) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "", "warn":
		return slog.LevelWarn, nil
	case "info":
		return slog.LevelInfo, nil
	case "debug":
		return slog.LevelDebug, nil
	}
	return 0, fmt.Errorf("%s=%s: the level is warn, info or debug", logEnv, name)
}

// logNotes writes p's notes as warnings.
func logNotes(log *slog.Logger, path string, notes []engine.Note) {
	for _, n := range notes {
		file := path
		if n.File != "" {
			file = n.File
		}
		log.Warn("note", "file", file, "line", n.Line, "text", n.Text)
	}
}

// lineHandler writes a record as one line: its level, its message and its
// attributes as key=value, values with blanks in quotes. At debug level a
// line starts with the time since the handler was made.
type lineHandler struct {
	w     io.Writer
	mu    *sync.Mutex
	level slog.Level
	start time.Time
	attrs []slog.Attr
}

func newLineHandler(w io.Writer, level slog.Level) *lineHandler {
	return &lineHandler{w: w, mu: &sync.Mutex{}, level: level, start: time.Now()}
}

func (h *lineHandler) Enabled(_ context.Context, l slog.Level) bool { return l >= h.level }

func (h *lineHandler) Handle(_ context.Context, r slog.Record) error {
	var b strings.Builder
	if h.level <= slog.LevelDebug {
		fmt.Fprintf(&b, "%9s ", r.Time.Sub(h.start).Round(time.Microsecond))
	}
	fmt.Fprintf(&b, "%-5s %s", strings.ToLower(r.Level.String()), r.Message)
	write := func(a slog.Attr) bool {
		if !a.Equal(slog.Attr{}) {
			fmt.Fprintf(&b, " %s=%s", a.Key, logValue(a.Value.Resolve().String()))
		}
		return true
	}
	for _, a := range h.attrs {
		write(a)
	}
	r.Attrs(write)
	b.WriteByte('\n')
	h.mu.Lock()
	defer h.mu.Unlock()
	_, err := io.WriteString(h.w, b.String())
	return err
}

func (h *lineHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	c := *h
	c.attrs = append(c.attrs[:len(c.attrs):len(c.attrs)], attrs...)
	return &c
}

// WithGroup is not used by defops: groups are left out.
func (h *lineHandler) WithGroup(string) slog.Handler { return h }

// logValue quotes s if it is empty or has blanks or characters that do not
// print, such as a line break.
func logValue(s string) string {
	if s == "" || strings.IndexFunc(s, func(r rune) bool { return unicode.IsSpace(r) || !unicode.IsPrint(r) }) >= 0 {
		return strconv.Quote(s)
	}
	return s
}
