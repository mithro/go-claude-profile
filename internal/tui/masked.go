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

// maskedMax is how many characters a masked line holds: more than a
// line typed elsewhere (maxLine), so that a long code is never cut.
const maskedMax = 1000

// maskedLine is a line typed with what it holds hidden: the line editor's
// keys, and shown as mask shows it.
type maskedLine struct {
	ed lineEditor
}

func newMaskedLine() maskedLine { return maskedLine{ed: lineEditor{limit: maskedMax}} }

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
// place the line starts is saved (DECSC) when its first key comes. A long
// line wraps, and the rows it wraps onto must not scroll the saved place
// away: before a line is drawn that may need more rows below its start
// than were made, they are made (IND, which scrolls at the bottom, then
// back up) and the place is saved again. Each drawing goes back there
// (DECRC), erases to the end of the screen, writes the line, then goes
// back and writes again what is before the cursor, so that the cursor is
// where it is in the line, however the line wrapped. The width is the
// terminal's when the line was read from: a terminal made narrower
// meanwhile may leave a long line drawn out of place.
type maskedEcho struct {
	w        io.Writer
	width    int
	anchored bool
	rows     int    // rows made below the line's start
	last     string // the line as last drawn
}

func (e *maskedEcho) draw(before, after string) {
	var b strings.Builder
	cols := e.width
	if cols <= 0 {
		cols = 80
	}
	if e.anchored {
		b.WriteString("\x1b8")
	}
	// The line starts at most at the row's last column.
	if rows := (cols - 1 + term.Width(before+after)) / cols; rows > e.rows || !e.anchored {
		if rows > 0 {
			b.WriteString(strings.Repeat("\x1bD", rows)) // IND: down, scrolling at the bottom
			fmt.Fprintf(&b, "\x1b[%dA", rows)
		}
		b.WriteString("\x1b7")
		e.anchored, e.rows = true, max(rows, e.rows)
	}
	b.WriteString("\x1b8\x1b[J" + before + after + "\x1b8" + before)
	e.last = before + after
	_, _ = io.WriteString(e.w, b.String())
}

// endRow ends the rows a line is drawn on, after its end (the cursor may
// be anywhere in it): what is written next starts on a row of its own.
func (e *maskedEcho) endRow() {
	if e.anchored {
		_, _ = io.WriteString(e.w, "\x1b8"+e.last+"\r\n")
	}
	e.anchored, e.rows, e.last = false, 0, ""
}

// leaveRow ends the row the cursor is on, if a line is drawn, where the
// cursor is: the program may have written after the line since (its
// "Login successful"), and going back to the line would draw over that.
// What is written next starts on a row of its own, if after a blank one.
func (e *maskedEcho) leaveRow() {
	if e.anchored {
		_, _ = io.WriteString(e.w, "\r\n")
	}
	e.anchored, e.rows, e.last = false, 0, ""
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
	m := newMaskedLine()
	echo := maskedEcho{w: kb, width: kb.Width()}
	for {
		select {
		case <-stop:
			echo.leaveRow()
			return MaskedStopped
		case ks, ok := <-kb.Keys():
			if !ok {
				echo.leaveRow()
				return MaskedGone
			}
			// Drawn once for what arrived together: a paste is not shown
			// a character at a time, with its end moving along it.
			redraw := false
			for _, k := range ks {
				switch k.Type {
				case term.KeyCtrlC:
					// Where the cursor is, as when the login ends.
					_, _ = io.WriteString(kb, "\r\n")
					return MaskedInterrupted
				case term.KeyEsc:
					continue // the line editor's cancel: nothing here
				}
				if done, _ := m.ed.key(k); done {
					// The whole line, with the cursor at its end, which
					// the row then ends after.
					echo.draw(m.shown())
					echo.endRow()
					line := m.ed.String() + "\n"
					m, redraw = newMaskedLine(), false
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
