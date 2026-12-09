package tui

import (
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/mithro/go-claude-profile/internal/term"
)

// shownAtEnd is how many characters at the end of a masked line are shown
// as they are: the rest are each a *, as Claude Code shows the login code
// itself when it reads it from a terminal.
const shownAtEnd = 5

// Keyboard is a terminal that is read key by key while another program
// writes to it: the login's code is typed on it (ReadMasked). Keys gives
// what is typed, and is closed when the terminal can no longer be read.
// Write echoes on it. Width is its width in columns, 0 when unknown.
// Close stops the reading at once and puts the terminal back as it was;
// it may be called more than once.
type Keyboard interface {
	io.Writer
	Keys() <-chan []term.Key
	Width() int
	Close() error
}

// ttyKeyboard is a Keyboard on a real terminal.
type ttyKeyboard struct {
	in   *os.File
	out  io.Writer
	keys chan []term.Key
	old  *term.State
	stop atomic.Bool
	quit chan struct{}
	done chan struct{}
	once sync.Once
	err  error // the reader's, read only once keys is closed: unused
}

// OpenKeyboard reads keys from in, a terminal, which it puts in the mode
// of term.MakeKeys (what another program writes to it meanwhile is shown
// as before), and echoes on out. It asks the terminal for bracketed paste,
// so that a paste arrives whole and marked as such. Close takes all of
// that back.
func OpenKeyboard(in *os.File, out io.Writer) (Keyboard, error) {
	fd := int(in.Fd())
	old, err := term.MakeKeys(fd)
	if err != nil {
		return nil, err
	}
	k := &ttyKeyboard{in: in, out: out, keys: make(chan []term.Key), old: old,
		quit: make(chan struct{}), done: make(chan struct{})}
	_, _ = io.WriteString(out, term.PasteOn)
	// No fresh start is ever asked for: there is no pipe to wake it with.
	fresh := freshStart{fd: fd, wakeR: -1, ask: make(chan struct{}), done: make(chan struct{}, 1)}
	go readKeys(fd, k.keys, &k.err, &k.stop, k.quit, k.done, fresh)
	return k, nil
}

func (k *ttyKeyboard) Write(b []byte) (int, error) { return k.out.Write(b) }
func (k *ttyKeyboard) Keys() <-chan []term.Key     { return k.keys }

func (k *ttyKeyboard) Width() int {
	cols, _, err := term.Size(int(k.in.Fd()))
	if err != nil {
		return 0
	}
	return cols
}

// Close ends the reader (within the tenth of a second it waits for input
// at a time: nothing typed after that is taken from whoever reads the
// terminal next) and puts the terminal back.
func (k *ttyKeyboard) Close() error {
	var err error
	k.once.Do(func() {
		k.stop.Store(true)
		close(k.quit)
		<-k.done
		_, _ = io.WriteString(k.out, term.PasteOff)
		err = term.Restore(int(k.in.Fd()), k.old)
	})
	return err
}

// MaskedEnd is why ReadMasked returned.
type MaskedEnd int

const (
	// MaskedStopped: stop was closed (the program the lines are for has
	// ended).
	MaskedStopped MaskedEnd = iota
	// MaskedInterrupted: Ctrl-C was typed.
	MaskedInterrupted
	// MaskedGone: the terminal can no longer be read, or the lines can no
	// longer be written.
	MaskedGone
)

// maskedLine is a line typed with what it holds hidden: the line editor's
// keys, and shown as mask shows it.
type maskedLine struct {
	ed lineEditor
}

// mask is how a hidden line is shown: a * for every character but the
// last shownAtEnd, which are shown.
func mask(rs []rune) []rune {
	out := make([]rune, len(rs))
	for i, r := range rs {
		if i < len(rs)-shownAtEnd {
			r = '*'
		}
		out[i] = r
	}
	return out
}

// shown is the line as it is drawn, before and after the cursor.
func (m *maskedLine) shown() (before, after string) {
	cur := max(0, min(m.ed.cur, len(m.ed.text)))
	masked := mask(m.ed.text)
	return string(masked[:cur]), string(masked[cur:])
}

// maskedEcho draws a masked line on the terminal, after whatever is on
// its row already (the prompt of the program that asked for it). The
// place the line starts is saved (DECSC) when its first key comes, after
// enough rows are made below it for the longest line (a long line wraps,
// and the rows it takes must not scroll the saved place away). Each
// drawing goes back there (DECRC), erases to the end of the screen, writes
// the line, then goes back and writes again what is before the cursor, so
// that the cursor is where it is in the line, however the line wrapped.
type maskedEcho struct {
	w        io.Writer
	width    int
	anchored bool
}

func (e *maskedEcho) draw(before, after string) {
	var b strings.Builder
	if !e.anchored {
		cols := e.width
		if cols <= 0 {
			cols = 80
		}
		// The line starts somewhere on this row and takes at most
		// maxLine characters, of which the last few may be two columns.
		rows := 1 + (maxLine+2*shownAtEnd)/cols
		b.WriteString(strings.Repeat("\x1bD", rows)) // IND: down, scrolling at the bottom
		fmt.Fprintf(&b, "\x1b[%dA\x1b7", rows)
		e.anchored = true
	}
	b.WriteString("\x1b8\x1b[J" + before + after + "\x1b8" + before)
	_, _ = io.WriteString(e.w, b.String())
}

// ReadMasked reads lines typed on kb and writes each, with "\n", to
// lines, until stop is closed, Ctrl-C is typed, or kb or lines fail. What
// is typed is echoed as mask shows it, after what the terminal shows on
// the row already, and the keys of editing a line work as everywhere a
// line is typed (lineEditor); what is pasted is taken whole (control
// characters are dropped). Enter sends the line, ends the row, and
// starts another line, for the program that may ask again. Nothing of a
// line is ever written anywhere but to lines and, masked, to kb.
//
// Closing kb is the caller's: ReadMasked neither opens nor closes it.
func ReadMasked(kb Keyboard, lines io.Writer, stop <-chan struct{}) MaskedEnd {
	var m maskedLine
	echo := maskedEcho{w: kb, width: kb.Width()}
	for {
		select {
		case <-stop:
			return MaskedStopped
		case ks, ok := <-kb.Keys():
			if !ok {
				return MaskedGone
			}
			// Drawn once for what arrived together: a paste is not shown
			// a character at a time, with its end moving along it.
			redraw := false
			for _, k := range ks {
				switch k.Type {
				case term.KeyCtrlC:
					_, _ = io.WriteString(kb, "\r\n")
					return MaskedInterrupted
				case term.KeyEsc:
					continue // the line editor's cancel: nothing here
				}
				if done, _ := m.ed.key(k); done {
					// The whole line, with the cursor at its end, which
					// the row then ends after.
					before, after := m.shown()
					echo.draw(before+after, "")
					_, _ = io.WriteString(kb, "\r\n")
					line := m.ed.String() + "\n"
					m, echo.anchored, redraw = maskedLine{}, false, false
					if _, err := io.WriteString(lines, line); err != nil {
						return MaskedGone
					}
					continue
				}
				redraw = true
			}
			if redraw {
				echo.draw(m.shown())
			}
		}
	}
}
