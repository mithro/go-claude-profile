package tui

import (
	"os"
	"os/signal"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"github.com/mithro/go-claude-profile/internal/term"
)

// partWait is how long the first bytes of a key wait for the rest.
const partWait = 50 * time.Millisecond

// hangupTries is how many reads in a row may fail with EIO, a millisecond
// apart, before EIO is taken for an error and not for a terminal that is
// hanging up. A hang-up was seen to take at most two.
const hangupTries = 100

// endWait is how long a SIGINT or SIGQUIT given back to the process is
// waited for to end it.
const endWait = 5 * time.Second

const (
	enterScreen = "\x1b[?1049h\x1b[?25l\x1b[2J" // alternate screen, no cursor
	leaveScreen = "\x1b[?25h\x1b[?1049l"
)

// Run shows the picker on tty until the user asks for something that ends
// it, and returns that action. msgs is data arriving from the caller's
// loaders; stay is called for an action the picker goes on after
// (ActSetChrome, ActRefresh), and may send more on msgs.
//
// The terminal is put back as it was before Run returns (also when Update
// or View panics, and on SIGTERM and SIGHUP, which end the picker as q
// does), and nothing is left reading it: the caller may hand it to another program straight away.
// On SIGINT and SIGQUIT the terminal is put back and the signal then does
// what it does to a program that does not handle it, which ends the
// process: Run does not return. Should the process still be there
// endWait later (the signal is blocked, or was set to be ignored
// meanwhile), Run returns a quit, as for SIGTERM.
//
// A SIGINT or SIGHUP that the process was started ignoring (under nohup,
// by a script's &) stays ignored, and the picker goes on. The other two
// cannot be inherited as ignored: Go's runtime handles SIGTERM and SIGQUIT
// whatever they were set to when the process started.
func Run(tty *os.File, m *Model, msgs <-chan any, stay func(Action)) (Action, error) {
	return RunScreen(tty, m, msgs, stay, "", "")
}

// RunMigrate shows migrate's picker on tty as Run shows the profile
// picker, with the same care of the terminal and of signals, until
// everything is chosen (ActMigrate: see Migrate.Chosen) or it is left
// (ActQuit). msgs is what the caller reads of the sessions (MsgDescribed).
func RunMigrate(tty *os.File, m *Migrate, msgs <-chan any) (Action, error) {
	return RunScreen(tty, m, msgs, nil, "", "")
}

// Screen is what RunScreen shows: the picker's Model, the monitor's, the
// list of colours (Colours), or migrate's.
// Update takes a term.Key, a MsgResize or whatever arrives on msgs; View is
// as many lines as the terminal has rows, each as wide as it.
type Screen interface {
	Update(msg any) Action
	View() []string
}

// RunScreen is Run for any Screen. enter is written to the terminal after
// it is put on the alternate screen and leave before it is taken off: what
// a screen asks of the terminal beyond that (to report focus, say), and
// the taking back of it.
func RunScreen(tty *os.File, m Screen, msgs <-chan any, stay func(Action), enter, leave string) (Action, error) {
	fd := int(tty.Fd())
	old, err := term.MakeRaw(fd)
	if err != nil {
		return Action{}, err
	}
	var stop atomic.Bool
	keys := make(chan []term.Key)
	readerDone := make(chan struct{})
	quit := make(chan struct{})
	var once sync.Once
	restore := func() {
		once.Do(func() {
			stop.Store(true)
			close(quit)
			<-readerDone
			_, _ = tty.WriteString(leave + leaveScreen)
			_ = term.Restore(fd, old)
		})
	}
	var readErr error // set before keys is closed for a read that failed
	go readKeys(fd, keys, &readErr, &stop, quit, readerDone)
	// Also on a panic in Update or View: the terminal is put back before
	// the panic's message is printed, so that it can be read.
	defer restore()

	// A signal that would end the process ends the picker instead, so that
	// the terminal is not left raw on the alternate screen. One that would
	// not, because the process was started ignoring it, is left alone:
	// Notify would make it one that does.
	ending := make(chan os.Signal, 1)
	for _, sig := range []os.Signal{syscall.SIGTERM, syscall.SIGHUP, syscall.SIGINT, syscall.SIGQUIT} {
		if !signal.Ignored(sig) {
			signal.Notify(ending, sig)
		}
	}
	defer signal.Stop(ending)

	winch := make(chan os.Signal, 1)
	signal.Notify(winch, syscall.SIGWINCH)
	defer signal.Stop(winch)

	if w, h, err := term.Size(fd); err == nil {
		m.Update(MsgResize{w, h})
	}
	if _, err := tty.WriteString(enterScreen + enter); err != nil {
		restore()
		return Action{}, err
	}
	draw := func() { _, _ = tty.WriteString(frame(m.View())) }
	draw()
	for {
		var act Action
		select {
		case ks, ok := <-keys:
			if !ok {
				restore()
				if readErr != nil {
					return Action{}, readErr
				}
				// The terminal has gone away: nobody is left to tell.
				return Action{Kind: ActQuit}, nil
			}
			for _, k := range ks {
				if k.Type == term.KeyCtrlL {
					_, _ = tty.WriteString("\x1b[2J")
				}
				if act = m.Update(k); !act.Stays() {
					break
				}
				// The picker goes on: so do the keys typed after this
				// one, which arrived in the same read.
				if act.Kind != ActNone && stay != nil {
					stay(act)
				}
				act = Action{}
			}
		case msg := <-msgs:
			act = m.Update(msg)
			// Take what else has already arrived before drawing once.
		drain:
			for act.Kind == ActNone {
				select {
				case more := <-msgs:
					act = m.Update(more)
				default:
					break drain
				}
			}
		case sig := <-ending:
			restore()
			if sig == syscall.SIGINT || sig == syscall.SIGQUIT {
				// Not Ctrl-C or Ctrl-\, which are keys here: another
				// process sent it. It is given back to the process to end
				// it the usual way (SIGQUIT with Go's dump of every
				// goroutine, which can now be read), and is waited for,
				// so that the caller does not report a quit first.
				signal.Reset(sig)
				if syscall.Kill(syscall.Getpid(), sig.(syscall.Signal)) == nil {
					time.Sleep(endWait)
				}
			}
			return Action{Kind: ActQuit}, nil
		case <-winch:
			if w, h, err := term.Size(fd); err == nil {
				m.Update(MsgResize{w, h})
			}
		}
		if act.Stays() {
			if act.Kind != ActNone && stay != nil {
				stay(act)
			}
			draw()
			continue
		}
		restore()
		return act, nil
	}
}

// frame is what is written to the terminal to draw View's lines over the
// frame before. There are as many lines as rows, and each is the
// terminal's width by this program's measure (term.Width). The terminal's
// own measure may be smaller (a sequence of emoji joined by U+200D is one
// character of two columns to some), so each row is erased before its
// text is written, and such a row keeps nothing of the frame before.
// Before, not after: there the cursor is on the first column, whereas
// after a line that fills its row it is on the last one with the wrap
// pending, where an erase may take that column's character. Nothing is
// erased below the last line: there is no row there.
func frame(lines []string) string {
	var b strings.Builder
	b.WriteString("\x1b[H")
	for i, l := range lines {
		if i > 0 {
			b.WriteString("\r\n")
		}
		b.WriteString("\x1b[K")
		b.WriteString(l)
	}
	return b.String()
}

// readKeys sends what is typed on fd until stop is set. It waits for input
// a tenth of a second at a time, so that it ends soon after stop is set
// rather than taking the next key press from whoever reads the terminal
// after the picker. The start of a key's sequence waits partWait for its
// rest before it is taken for what it is alone (an ESC for Escape).
//
// It closes keys when the terminal can no longer be read. The terminal
// having gone away (hung up: its other side was closed) leaves *failed
// nil; that is a read of no bytes, or EIO from a read followed within
// hangupTries reads by one of no bytes (a read that meets the hang-up
// half done fails with EIO). Any other error from read or select is put
// in *failed first, as is EIO that stays.
func readKeys(fd int, keys chan<- []term.Key, failed *error, stop *atomic.Bool, quit <-chan struct{}, done chan<- struct{}) {
	defer close(done)
	buf := make([]byte, 256)
	var dec term.Decoder
	send := func(ks []term.Key) bool {
		if len(ks) == 0 {
			return true
		}
		select {
		case keys <- ks:
			return true
		case <-quit:
			return false
		}
	}
	eio := 0 // reads in a row that failed with EIO
	for !stop.Load() {
		// The words of an FdSet and the fields of a Timeval are 32 bits
		// wide on a 32-bit machine: neither is written with a fixed size.
		var set syscall.FdSet
		word := int(unsafe.Sizeof(set.Bits[0])) * 8
		set.Bits[fd/word] |= 1 << (uint(fd) % uint(word))
		wait := 100 * time.Millisecond
		if dec.Pending() {
			wait = partWait
		}
		tv := syscall.NsecToTimeval(wait.Nanoseconds())
		n, err := syscall.Select(fd+1, &set, nil, nil, &tv)
		if err == syscall.EINTR {
			continue
		}
		if err == nil && n == 0 {
			if !send(dec.Flush()) {
				return
			}
			continue
		}
		if err != nil {
			*failed = &os.PathError{Op: "wait for", Path: "the terminal", Err: err}
			close(keys)
			return
		}
		n, err = syscall.Read(fd, buf)
		if err == syscall.EINTR || err == syscall.EAGAIN {
			continue
		}
		if err == syscall.EIO && eio < hangupTries {
			eio++
			time.Sleep(time.Millisecond)
			continue
		}
		if err != nil {
			*failed = &os.PathError{Op: "read", Path: "the terminal", Err: err}
		}
		if err != nil || n == 0 {
			close(keys)
			return
		}
		eio = 0
		if !send(dec.Feed(buf[:n])) {
			return
		}
	}
}
