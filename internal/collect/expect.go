package collect

import (
	"context"
	"errors"
	"io"
	"regexp"
	"strings"
	"sync"
	"time"
)

// terminal reads a device's interactive shell into a buffer and lets the
// session wait for patterns at its end.
type terminal struct {
	w io.Writer
	// pages counts pager prompts answered over the session.
	pages int

	mu      sync.Mutex
	buf     strings.Builder
	mark    int // start of the text not yet consumed
	changed chan struct{}
	readErr error
}

func newTerminal(r io.Reader, w io.Writer) *terminal {
	t := &terminal{w: w, changed: make(chan struct{}, 1)}
	go t.pump(r)
	return t
}

func (t *terminal) pump(r io.Reader) {
	b := make([]byte, 32*1024)
	for {
		n, err := r.Read(b)
		t.mu.Lock()
		if n > 0 {
			t.buf.Write(b[:n])
		}
		if err != nil {
			t.readErr = err
		}
		t.mu.Unlock()
		select {
		case t.changed <- struct{}{}:
		default:
		}
		if err != nil {
			return
		}
	}
}

// errClosed means the device closed the session.
var errClosed = errors.New("the device closed the connection")

// pagerRE matches "press a key for more" prompts left on by a template that
// forgot to disable paging.
var pagerRE = regexp.MustCompile(`(?i)(--\s*more\s*--|<--- more --->|press any key to continue)\s*$`)

// ansiRE matches terminal escape sequences, such as the colors RouterOS
// and Linux shells put in their prompts.
var ansiRE = regexp.MustCompile(`\x1b(?:\[[0-9;?]*[ -/]*[@-~]|[()][A-Za-z0-9]|[=>78])`)

// waitFor reads until the last line of the unconsumed text matches re or
// any of also. It returns the consumed text and which pattern matched
// (0 for re, i+1 for also[i]).
func (t *terminal) waitFor(ctx context.Context, timeout time.Duration, re *regexp.Regexp, also ...*regexp.Regexp) (string, int, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	pages := 0
	for {
		t.mu.Lock()
		text := t.buf.String()[t.mark:]
		readErr := t.readErr
		t.mu.Unlock()

		last := lastLine(text)
		if re.MatchString(last) {
			t.consume(len(text))
			return text, 0, nil
		}
		for i, a := range also {
			if a != nil && a.MatchString(last) {
				t.consume(len(text))
				return text, i + 1, nil
			}
		}
		if pagerRE.MatchString(last) && pages < 100000 {
			pages++
			t.pages++
			t.mu.Lock()
			// Drop the pager prompt itself from the output.
			s := t.buf.String()
			t.buf.Reset()
			t.buf.WriteString(strings.TrimRight(s[:len(s)-len(last)], " "))
			t.mu.Unlock()
			if _, err := io.WriteString(t.w, " "); err != nil {
				return text, -1, err
			}
			continue
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				return text, -1, errClosed
			}
			return text, -1, readErr
		}
		select {
		case <-t.changed:
		case <-ctx.Done():
			return text, -1, ctx.Err()
		}
	}
}

func (t *terminal) consume(n int) {
	t.mu.Lock()
	t.mark += n
	t.mu.Unlock()
}

func (t *terminal) send(line string) error {
	_, err := io.WriteString(t.w, line+"\n")
	return err
}

// lastLine returns the text after the final newline, without trailing
// carriage returns or the spaces some devices print after a prompt.
func lastLine(s string) string {
	s = strings.TrimRight(ansiRE.ReplaceAllString(s, ""), "\r")
	if i := strings.LastIndexByte(s, '\n'); i >= 0 {
		s = s[i+1:]
	}
	if i := strings.LastIndexByte(s, '\r'); i >= 0 && i < len(s)-1 {
		s = s[i+1:]
	}
	return s
}

// commandOutput strips the echoed command (first line) and the prompt (last
// line) from the text a command produced.
func commandOutput(text string) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	if i := strings.IndexByte(text, '\n'); i >= 0 {
		text = text[i+1:]
	} else {
		return ""
	}
	if i := strings.LastIndexByte(text, '\n'); i >= 0 {
		text = text[:i+1]
	} else {
		text = ""
	}
	return text
}
