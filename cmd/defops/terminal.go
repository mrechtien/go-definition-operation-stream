package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
)

// terminal asks the prompts of defops cli on the controlling terminal,
// /dev/tty, so that a run's stdin and stdout stay free for data:
// defops cli file > out.txt still asks.
type terminal struct {
	mu  sync.Mutex
	tty *os.File
	in  *bufio.Reader
}

func openTerminal() (*terminal, error) {
	tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return nil, fmt.Errorf("defops cli asks on a terminal, and there is none (defops run takes the defaults instead): %w", err)
	}
	return &terminal{tty: tty, in: bufio.NewReader(tty)}, nil
}

func (t *terminal) close() { t.tty.Close() }

// ask shows text and returns the line typed. One question is asked at a
// time, also from parallel lanes.
func (t *terminal) ask(ctx context.Context, text string) (string, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if _, err := io.WriteString(t.tty, text); err != nil {
		return "", err
	}
	type answer struct {
		line string
		err  error
	}
	read := make(chan answer, 1)
	go func() {
		line, err := t.in.ReadString('\n')
		read <- answer{line, err}
	}()
	select {
	case <-ctx.Done():
		io.WriteString(t.tty, "\n")
		return "", ctx.Err()
	case a := <-read:
		if a.err != nil && (!errors.Is(a.err, io.EOF) || a.line == "") {
			if errors.Is(a.err, io.EOF) {
				return "", errors.New("no answer: the terminal input ended")
			}
			return "", a.err
		}
		return strings.TrimRight(a.line, "\r\n"), nil
	}
}
