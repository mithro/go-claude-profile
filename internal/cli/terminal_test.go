package cli

import (
	"bytes"
	"fmt"
	"io"
	"maps"
	"os"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

// The picker's own escape sequences for taking and giving back the screen
// (internal/tui): what the tests wait for before they type.
const (
	pickerUp   = "\x1b[?1049h"
	pickerGone = "\x1b[?1049l"
	// What migrate's picker writes once a question is drawn and what was
	// typed before is dropped: the keys typed from here on answer it.
	pickerOpen = "\x1b[?25l"
)

// terminal is a pseudo-terminal: the program gets the terminal's side, and
// the test types on and reads from the other.
type terminal struct {
	t      *testing.T
	master *os.File
	tty    *os.File
	mu     sync.Mutex
	out    bytes.Buffer
	read   int // how much of out asked has read
}

func ptyIoctl(fd uintptr, req uintptr, arg unsafe.Pointer) error {
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, fd, req, uintptr(arg)); e != 0 {
		return e
	}
	return nil
}

// openTerminal makes a pseudo-terminal of 100 columns by 30 rows. The test
// is skipped where there is none to be had: only a test that cannot do
// without one may call it (see tryTerminal).
func openTerminal(t *testing.T) *terminal {
	t.Helper()
	p, err := tryTerminal(t)
	if err != nil {
		t.Skipf("%v", err)
	}
	return p
}

// tryTerminal is openTerminal for a test that has something to check
// without a pseudo-terminal too: where there is none it says why, and the
// test goes on.
func tryTerminal(t *testing.T) (*terminal, error) {
	t.Helper()
	// The master is opened non-blocking and never asked for its
	// descriptor again (os.File.Fd would make it blocking): closing it
	// then interrupts the read below and closes it at once, which hangs
	// the terminal up. A blocking read would keep it open.
	mfd, err := syscall.Open("/dev/ptmx", syscall.O_RDWR|syscall.O_NOCTTY|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("no pseudo-terminal here: %v", err)
	}
	master := os.NewFile(uintptr(mfd), "/dev/ptmx")
	var unlock, n int32
	if err := ptyIoctl(uintptr(mfd), syscall.TIOCSPTLCK, unsafe.Pointer(&unlock)); err != nil {
		master.Close()
		return nil, fmt.Errorf("cannot unlock the pseudo-terminal: %v", err)
	}
	if err := ptyIoctl(uintptr(mfd), syscall.TIOCGPTN, unsafe.Pointer(&n)); err != nil {
		master.Close()
		return nil, fmt.Errorf("cannot name the pseudo-terminal: %v", err)
	}
	tty, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		master.Close()
		return nil, fmt.Errorf("cannot open the pseudo-terminal: %v", err)
	}
	size := struct{ Row, Col, Xpixel, Ypixel uint16 }{Row: 30, Col: 100}
	if err := ptyIoctl(uintptr(mfd), syscall.TIOCSWINSZ, unsafe.Pointer(&size)); err != nil {
		tty.Close()
		master.Close()
		return nil, fmt.Errorf("cannot size the pseudo-terminal: %v", err)
	}
	p := &terminal{t: t, master: master, tty: tty}
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := master.Read(buf)
			p.mu.Lock()
			p.out.Write(buf[:n])
			p.mu.Unlock()
			if err != nil {
				return
			}
		}
	}()
	t.Cleanup(func() { tty.Close(); master.Close() })
	return p, nil
}

// shown waits until the terminal has been sent want, and reports whether
// it was. It gives up when stop is closed.
func (p *terminal) shown(want string, stop <-chan struct{}) bool {
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		if strings.Contains(p.screen(), want) {
			return true
		}
		select {
		case <-stop:
			return strings.Contains(p.screen(), want)
		default:
		}
	}
	return false
}

// How long asked waits for a question that does not come. The picker
// draws a question and opens it for input within the same turn of its
// loop as the key that brought it up, so a terminal that has been sent
// nothing for askQuiet is not about to be sent the mark; askLimit is for
// a picker that keeps drawing without ever opening.
const (
	askQuiet = 3 * time.Second
	askLimit = 20 * time.Second
)

// asked waits until migrate's picker has drawn the question and then said
// that its answer may be typed (pickerOpen), and reports whether it did.
// Keys typed before that are dropped by the picker, so a test types a
// question's answer only after this. It reads on from the mark the call
// before it stopped at: a question that was on the screen once already is
// waited for again. It gives up when stop is closed.
//
// When the question is not asked, the test's log says what the picker
// showed instead. That is known at once where there is something to see:
// the next mark opens another screen (keys typed ahead were taken), or
// the picker has left. Only a picker that neither opens nor leaves is
// waited for, and then for askQuiet of silence, not for a fixed time: a
// loaded machine that is still drawing is not failed for being slow.
func (p *terminal) asked(question string, stop <-chan struct{}) bool {
	p.t.Helper()
	why := p.awaitAsked(question, stop)
	if why != "" {
		p.t.Logf("waiting to be asked %q: %s", question, why)
	}
	return why == ""
}

func (p *terminal) awaitAsked(question string, stop <-chan struct{}) (why string) {
	start := time.Now()
	last, size := start, -1
	for ; ; time.Sleep(2 * time.Millisecond) {
		p.mu.Lock()
		all := p.out.String()
		p.mu.Unlock()
		if len(all) != size {
			last, size = time.Now(), len(all)
		}
		out := all[p.read:]
		for {
			drawn, rest, ok := strings.Cut(out, pickerOpen)
			if !ok {
				break
			}
			p.read += len(out) - len(rest)
			out = rest
			if strings.HasSuffix(drawn, pickerUp) {
				continue // taking the screen hides the cursor too: not the mark
			}
			if strings.Contains(sgrRE.ReplaceAllString(drawn, ""), question) {
				return ""
			}
			return "it opened this for input instead:\n" + lastFrame(drawn)
		}
		select {
		case <-stop:
			return "the program ended first, having shown:\n" + lastFrame(out)
		default:
		}
		switch {
		case strings.Contains(out, pickerGone):
			return "the picker left first, having shown:\n" + lastFrame(out)
		case time.Since(last) > askQuiet:
			return fmt.Sprintf("nothing was opened for input, and the terminal was sent nothing more for %v. It shows:\n%s", askQuiet, lastFrame(out))
		case time.Since(start) > askLimit:
			return fmt.Sprintf("nothing was opened for input in %v. It shows:\n%s", askLimit, lastFrame(out))
		}
	}
}

var csiRE = regexp.MustCompile(`\x1b\[[0-9;?]*[A-Za-z]`)

// lastFrame is the text of the last frame in what the terminal was sent,
// without its escape sequences and its empty lines: what a person would
// see there.
func lastFrame(out string) string {
	if i := strings.LastIndex(out, "\x1b[H"); i >= 0 {
		out = out[i:]
	}
	var lines []string
	for _, l := range strings.Split(csiRE.ReplaceAllString(out, ""), "\r\n") {
		if l = strings.TrimRight(l, " "); l != "" {
			lines = append(lines, "\t"+l)
		}
	}
	if len(lines) == 0 {
		return "\t(nothing)"
	}
	return strings.Join(lines, "\n")
}

// screen is everything the terminal has been sent.
func (p *terminal) screen() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.out.String()
}

// open is Deps.OpenTTY for this terminal: each call opens it again, as
// opening /dev/tty does, because the program closes what it is given.
func (p *terminal) open() (io.ReadCloser, error) {
	fd, err := syscall.Dup(int(p.tty.Fd()))
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), p.tty.Name()), nil
}

// pickerRun runs the program on a terminal of its own, with stdin a
// terminal too, and types keys on it once the full-screen picker is up.
// What the terminal was sent is in the terminal returned.
//
// The picker's loaders may outlive the run, so the run gets a copy of the
// environment: the test may go on changing f.d.Env.
func (f *fixture) pickerRun(keys, argv0 string, args ...string) (int, *terminal) {
	f.t.Helper()
	p := openTerminal(f.t)
	d := f.pickerDeps(p)
	ended, typed := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(typed)
		if keys == "" {
			return
		}
		if !p.shown(pickerUp, ended) {
			select {
			case <-ended: // the program ended without its picker
			default:
				// Hanging up ends whatever is reading the terminal.
				f.t.Errorf("the terminal was never sent %q: %q was not typed", pickerUp, keys)
				p.master.Close()
			}
			return
		}
		if _, err := p.master.WriteString(keys); err != nil {
			f.t.Errorf("typing %q: %v", keys, err)
		}
	}()
	f.out.Reset()
	f.errb.Reset()
	code := RunMultiCall(argv0, args, d)
	close(ended)
	<-typed
	return code, p
}

// pickerDeps is what the program is run with for its picker to come up on
// p.
func (f *fixture) pickerDeps(p *terminal) Deps {
	// Set for the runs after this one too: a test may compare what this
	// one starts with what they start.
	if _, ok := f.d.Env["TERM"]; !ok {
		f.d.Env["TERM"] = "xterm-256color"
	}
	if _, ok := f.d.Env["TMUX_TMPDIR"]; !ok {
		f.d.Env["TMUX_TMPDIR"] = f.root // no tmux server of the machine the tests run on
	}
	d := f.d
	d.Env = maps.Clone(f.d.Env)
	// Someone at a terminal: its output is the terminal too (the tests
	// read it from the fixture's buffers all the same).
	d.StdinTTY = func() bool { return true }
	d.StdoutTTY = func() bool { return true }
	d.StderrTTY = func() bool { return true }
	d.OpenTTY = p.open
	return d
}

// pickerRunThen runs the program on p as pickerRun does, and calls whenUp
// once the full-screen picker is up, for what happens to the picker other
// than keys. It fails the test, and hangs the terminal up to end the
// picker, if the picker does not come up.
func (f *fixture) pickerRunThen(p *terminal, whenUp func(), argv0 string, args ...string) int {
	f.t.Helper()
	d := f.pickerDeps(p)
	ended, did := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(did)
		if p.shown(pickerUp, ended) {
			whenUp()
			return
		}
		select {
		case <-ended: // the program ended without its picker
		default:
			f.t.Errorf("the terminal was never sent %q", pickerUp)
			p.master.Close()
		}
	}()
	f.out.Reset()
	f.errb.Reset()
	code := RunMultiCall(argv0, args, d)
	close(ended)
	<-did
	return code
}

// pickerSteps runs migrate on p as pickerRun runs a program, and types each
// step's keys once the picker has asked the step's question (asked), as a
// person does: a question is answered only by what is typed after it is
// drawn, and keys typed before that are dropped. A step that is never
// asked fails the test and hangs the terminal up, which ends the picker.
func (f *fixture) pickerSteps(p *terminal, steps [][2]string, argv0 string, args ...string) int {
	f.t.Helper()
	return f.pickerRunThen(p, func() {
		for _, s := range steps {
			if !p.asked(s[0], nil) {
				f.t.Errorf("the picker never asked %q: %q was not typed", s[0], s[1])
				p.master.Close()
				return
			}
			if _, err := p.master.WriteString(s[1]); err != nil {
				f.t.Errorf("typing %q: %v", s[1], err)
				return
			}
		}
	}, argv0, args...)
}

// pickerShown reports whether the full-screen picker was put on p.
func (p *terminal) pickerShown() bool { return strings.Contains(p.screen(), pickerUp) }
