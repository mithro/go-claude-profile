package tui

import (
	"os"
	"os/signal"
	"slices"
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

// pasteWait is how long a paste may stand still before it is taken to be
// over without the mark that ends it.
const pasteWait = time.Second

const (
	enterScreen = "\x1b[?1049h\x1b[?25l\x1b[2J" // alternate screen, no cursor
	leaveScreen = "\x1b[?25h\x1b[?1049l"
	// inputOpen is written once a question is drawn and what was typed
	// before that is dropped: the keys typed from here on are its answer.
	// It changes nothing on the screen (the cursor is hidden already). It
	// is there for whatever drives the terminal instead of a person (a
	// test), which has no other way to know that the screen it has just
	// read is the one its keys will meet.
	inputOpen = "\x1b[?25l"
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
//
// Unlike Run it ends in something that cannot be taken back (a move), so
// a question is answered only by keys typed after it was drawn:
//
//   - The key that brings another question up (Update returns ActAsk) is
//     the last one taken of what was read with it. The new question is
//     drawn, then everything typed and not yet applied is discarded: the
//     rest of that read, what the reader holds, and what the terminal
//     holds unread (term.FlushInput). Only then are keys read again. One
//     read answers at most one question, and the first question is
//     treated the same way: what was typed before the picker came up is
//     discarded.
//   - The terminal is asked for bracketed paste: what is pasted arrives
//     marked as such (term.Key.Paste) and Migrate takes none of it for a
//     key.
//   - When the picker leaves, for whatever reason, what the terminal still
//     holds unread is discarded too, before the terminal is put back: the
//     rest of a paste that was not marked, with a q in it, is not left
//     for the shell to run.
func RunMigrate(tty *os.File, m *Migrate, msgs <-chan any) (Action, error) {
	return runScreen(tty, m, msgs, nil, term.PasteOn, term.PasteOff, guardAll)
}

// guard is how much of what is typed ahead runScreen discards.
type guard int

const (
	// guardNone: nothing typed is ever discarded, ActAsk is an action
	// like any other that stays, and there is no pipe to wake the reader
	// with.
	guardNone guard = iota
	// guardAsk: the profile picker's, the monitor's and the list of
	// colours'. Only when Update returns ActAsk (a question came up) is
	// what was typed before it was drawn discarded, as RunMigrate does;
	// nothing is discarded when the screen comes up or leaves, so a
	// screen that asks nothing discards nothing. Pastes are asked for
	// marked, so that a pasted line end answers no question.
	guardAsk
	// guardAll: RunMigrate's. As guardAsk, and also what was typed before
	// the screen came up (its first question) and what the terminal
	// holds unread when it leaves.
	guardAll
)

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
//
// A question the screen asks (Update returns ActAsk) is answered only by
// keys typed after it was drawn, as in RunMigrate; at any other time every
// key typed is taken, those typed before the screen came up included, and
// what is left unread when it leaves stays on the terminal (guardAsk).
func RunScreen(tty *os.File, m Screen, msgs <-chan any, stay func(Action), enter, leave string) (Action, error) {
	return runScreen(tty, m, msgs, stay, term.PasteOn+enter, leave+term.PasteOff, guardAsk)
}

// runScreen is the one loop behind RunScreen and RunMigrate. g is how much
// care it takes that a question is answered only by what is typed after it
// is drawn (see guard).
func runScreen(tty *os.File, m Screen, msgs <-chan any, stay func(Action), enter, leave string, g guard) (Action, error) {
	fd := int(tty.Fd())
	// What wakes the reader for a fresh start; the reader never blocks on
	// it. Only a guarded screen has one, and only it sends on fresh.ask.
	wake := [2]int{-1, -1}
	closeWake := func() {}
	if g != guardNone {
		if err := syscall.Pipe2(wake[:], syscall.O_CLOEXEC|syscall.O_NONBLOCK); err != nil {
			return Action{}, err
		}
		closeWake = func() {
			syscall.Close(wake[0])
			syscall.Close(wake[1])
		}
	}
	old, err := term.MakeRaw(fd)
	if err != nil {
		closeWake()
		return Action{}, err
	}
	var stop atomic.Bool
	keys := make(chan []term.Key)
	readerDone := make(chan struct{})
	quit := make(chan struct{})
	fresh := freshStart{fd: fd, wakeR: wake[0], ask: make(chan struct{}), done: make(chan struct{}, 1)}
	var once sync.Once
	restore := func() {
		once.Do(func() {
			stop.Store(true)
			close(quit)
			<-readerDone
			closeWake()
			_, _ = tty.WriteString(leave + leaveScreen)
			if g == guardAll {
				// What was typed for this picker and not taken by it is
				// not the next program's either: see RunMigrate. Nothing
				// can be done about an error (the terminal has gone).
				_ = term.FlushInput(fd)
			}
			_ = term.Restore(fd, old)
		})
	}
	var readErr error // set before keys is closed for a read that failed
	go readKeys(fd, keys, &readErr, &stop, quit, readerDone, fresh)
	// open is called once a question is drawn: what was typed up to now is
	// discarded, and the keys from here on are the question's answer.
	open := func() {
		// The byte first: the reader takes it when it takes the request.
		if _, err := syscall.Write(wake[1], []byte{0}); err != nil {
			return // cannot happen; nothing is discarded, and nothing hangs
		}
		select {
		case fresh.ask <- struct{}{}:
			select {
			case <-fresh.done:
			case <-readerDone:
			}
		case <-readerDone: // the terminal has gone: the loop will see it
		}
		_, _ = tty.WriteString(inputOpen)
	}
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
	// A screen with a title of its own (the monitor's figures) has it in
	// the terminal's title bar, written when it changes.
	title := ""
	draw := func() {
		if t, ok := m.(interface{ Title() string }); ok {
			if now := t.Title(); now != title {
				title = now
				_, _ = tty.WriteString("\x1b]2;" + term.Printable(now) + "\x07")
			}
		}
		_, _ = tty.WriteString(frameOf(m))
	}
	draw()
	if g == guardAll {
		open()
	}
	for {
		var act Action
		asked := false // another question came up: see RunMigrate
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
				if g != guardNone && act.Kind == ActAsk {
					// The keys after this one were typed before the new
					// question is drawn: they are not its answer.
					asked, act = true, Action{}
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
			// A screen with an action running in the background (a move) is
			// not ended by the signal: it returns a quit, and its caller
			// waits for the action, which cut off would be left half done.
			busy := false
			if b, ok := m.(interface{ Busy() bool }); ok {
				busy = b.Busy()
			}
			if (sig == syscall.SIGINT || sig == syscall.SIGQUIT) && !busy {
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
			if busy {
				// Said now, while it is known: the action may be over
				// before the caller looks.
				return Action{Kind: ActQuit, Signal: sig}, nil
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
			if asked {
				open()
			}
			continue
		}
		restore()
		return act, nil
	}
}

// frameOf is the frame that draws m as it is now.
func frameOf(m Screen) string {
	lines := m.View()
	if j, ok := m.(interface{ Joined() []int }); ok {
		return frame(lines, j.Joined()...)
	}
	return frame(lines)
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
//
// The rows joined go on from the row before: they are written straight
// after it, which fills its row, so that the terminal wraps it itself and
// knows the two for one line when they are copied. Such a row is not erased
// first, since the wrap is pending until its first character is written: its
// own text fills it.
func frame(lines []string, joined ...int) string {
	var b strings.Builder
	b.WriteString("\x1b[H")
	for i, l := range lines {
		if slices.Contains(joined, i) {
			b.WriteString(l)
			continue
		}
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
//
// A fresh start (see freshStart) is asked for by the loop and made here,
// because only here is it known what has been read and not yet handed on.
func readKeys(fd int, keys chan<- []term.Key, failed *error, stop *atomic.Bool, quit <-chan struct{}, done chan<- struct{}, fresh freshStart) {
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
		case <-fresh.ask:
			// These were read before the question was drawn.
			fresh.discard(&dec)
			return true
		case <-quit:
			return false
		}
	}
	eio := 0                  // reads in a row that failed with EIO
	var pasting time.Duration // how long a paste has stood still
	for !stop.Load() {
		// The words of an FdSet and the fields of a Timeval are 32 bits
		// wide on a 32-bit machine: neither is written with a fixed size.
		var set syscall.FdSet
		word := int(unsafe.Sizeof(set.Bits[0])) * 8
		in := func(fd int) bool { return set.Bits[fd/word]&(1<<(uint(fd)%uint(word))) != 0 }
		set.Bits[fd/word] |= 1 << (uint(fd) % uint(word))
		if fresh.wakeR >= 0 {
			set.Bits[fresh.wakeR/word] |= 1 << (uint(fresh.wakeR) % uint(word))
		}
		wait := 100 * time.Millisecond
		if dec.Pending() {
			wait = partWait
		}
		tv := syscall.NsecToTimeval(wait.Nanoseconds())
		n, err := syscall.Select(max(fd, fresh.wakeR)+1, &set, nil, nil, &tv)
		if err == syscall.EINTR {
			continue
		}
		if err == nil && n == 0 {
			if !send(dec.Flush()) {
				return
			}
			if pasting += wait; dec.Pasting() && pasting >= pasteWait {
				dec.EndPaste()
			}
			continue
		}
		if err != nil {
			*failed = &os.PathError{Op: "wait for", Path: "the terminal", Err: err}
			close(keys)
			return
		}
		pasting = 0
		if fresh.wakeR >= 0 && in(fresh.wakeR) {
			// Before anything more is read: the terminal may hold nothing
			// once this is done, and a read would then wait for a key
			// with nobody watching stop.
			select {
			case <-fresh.ask:
				fresh.discard(&dec)
			case <-quit:
				return
			}
			continue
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

// freshStart is how the loop has the reader discard everything typed so
// far: it writes a byte to the pipe wakeR is the reading end of (which
// wakes the reader out of its wait for the terminal), sends on ask, and
// waits for done. The reader takes the request wherever it is, waiting for
// the terminal or for the loop to take keys it has read. A screen that is
// not guarded has no pipe (wakeR is -1) and never asks.
type freshStart struct {
	fd, wakeR int
	ask       chan struct{}
	done      chan struct{} // buffered: the reader never waits for the loop
}

// discard is the reader's part: the byte that woke it, what the terminal
// holds unread, and what the decoder kept back all go.
func (f freshStart) discard(dec *term.Decoder) {
	var b [1]byte
	_, _ = syscall.Read(f.wakeR, b[:])
	_ = term.FlushInput(f.fd)
	*dec = term.Decoder{}
	f.done <- struct{}{}
}
