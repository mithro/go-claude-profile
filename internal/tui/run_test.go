package tui

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/mithro/go-claude-profile/internal/sessions"
	"github.com/mithro/go-claude-profile/internal/term"
)

// pty is a pseudo-terminal: Run gets the terminal's side, and the test
// types on and reads from the other.
type pty struct {
	t      *testing.T
	master *os.File
	tty    *os.File
	mu     sync.Mutex
	out    bytes.Buffer
	read   int // how much of out asked has read
}

func ioctl(fd uintptr, req uintptr, arg unsafe.Pointer) error {
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, fd, req, uintptr(arg)); e != 0 {
		return e
	}
	return nil
}

func openPty(t *testing.T) *pty {
	t.Helper()
	// The master is opened non-blocking and never asked for its
	// descriptor again (os.File.Fd would make it blocking): closing it
	// then interrupts the read below and closes it at once, which hangs
	// the terminal up. A blocking read would keep it open.
	mfd, err := syscall.Open("/dev/ptmx", syscall.O_RDWR|syscall.O_NOCTTY|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		t.Skipf("no pseudo-terminal here: %v", err)
	}
	master := os.NewFile(uintptr(mfd), "/dev/ptmx")
	var unlock, n int32
	if err := ioctl(uintptr(mfd), syscall.TIOCSPTLCK, unsafe.Pointer(&unlock)); err != nil {
		t.Skipf("cannot unlock the pseudo-terminal: %v", err)
	}
	if err := ioctl(uintptr(mfd), syscall.TIOCGPTN, unsafe.Pointer(&n)); err != nil {
		t.Skipf("cannot name the pseudo-terminal: %v", err)
	}
	tty, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Skipf("cannot open the pseudo-terminal: %v", err)
	}
	p := &pty{t: t, master: master, tty: tty}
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
	return p
}

func (p *pty) termios() syscall.Termios {
	p.t.Helper()
	var tio syscall.Termios
	if err := ioctl(p.tty.Fd(), syscall.TCGETS, unsafe.Pointer(&tio)); err != nil {
		p.t.Fatal(err)
	}
	return tio
}

func (p *pty) typed(s string) {
	p.t.Helper()
	if _, err := p.master.WriteString(s); err != nil {
		p.t.Fatal(err)
	}
}

// shown waits until the terminal has been sent want.
func (p *pty) shown(want string) {
	p.t.Helper()
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		p.mu.Lock()
		ok := strings.Contains(p.out.String(), want)
		p.mu.Unlock()
		if ok {
			return
		}
	}
	p.t.Fatalf("the terminal was never sent %q", want)
}

type ran struct {
	act Action
	err error
}

func runOn(p *pty, m *Model, stay func(Action)) <-chan ran {
	done := make(chan ran, 1)
	go func() {
		act, err := Run(p.tty, m, make(chan any), stay)
		done <- ran{act, err}
	}()
	p.shown(enterScreen)
	return done
}

func (p *pty) ended(done <-chan ran) ran {
	p.t.Helper()
	select {
	case r := <-done:
		return r
	case <-time.After(10 * time.Second):
		p.t.Fatal("Run did not return")
		return ran{}
	}
}

// Keys that arrive in one read after a key the picker stays open for are
// acted on, not dropped; and the terminal is as it was when Run returns.
func TestRunTakesTheKeysAfterAnActionItStaysOpenFor(t *testing.T) {
	p := openPty(t)
	before := p.termios()
	var stayed []ActionKind
	done := runOn(p, testModel("default"), func(a Action) { stayed = append(stayed, a.Kind) })
	if raw := p.termios(); raw.Lflag&syscall.ICANON != 0 || raw.Lflag&syscall.ECHO != 0 {
		t.Error("the terminal is not raw while the picker runs")
	}
	p.typed("\x12q") // Ctrl-R, then q, at once
	r := p.ended(done)
	if r.err != nil || r.act.Kind != ActQuit {
		t.Errorf("Run = %+v, %v; want quit", r.act, r.err)
	}
	if len(stayed) != 1 || stayed[0] != ActRefresh {
		t.Errorf("stay was called for %v, want one refresh", stayed)
	}
	if after := p.termios(); after != before {
		t.Error("the terminal was not put back as it was")
	}
	p.shown(leaveScreen)
}

// An Escape that nothing follows is the Escape key, once the wait for the
// rest of a sequence is over.
func TestRunTakesALoneEscapeForTheKey(t *testing.T) {
	p := openPty(t)
	done := runOn(p, testModel("default"), nil)
	p.typed("\x1b")
	if r := p.ended(done); r.err != nil || r.act.Kind != ActQuit {
		t.Errorf("Run = %+v, %v; want quit", r.act, r.err)
	}
}

// A panic while drawing must not leave the terminal raw on the alternate
// screen with no cursor: the message could not be read.
func TestRunPutsTheTerminalBackWhenDrawingPanics(t *testing.T) {
	p := openPty(t)
	before := p.termios()
	m := testModel("default")
	m.Update(MsgSessions{Profile: "default", List: []sessions.Session{sess("default", "id-a", sessions.Running, "busy", "x", time.Minute)}})
	m.Now = func() time.Time { panic("drawing failed") }
	paniced := make(chan any, 1)
	go func() {
		defer func() { paniced <- recover() }()
		_, _ = Run(p.tty, m, make(chan any), nil)
	}()
	select {
	case v := <-paniced:
		if v == nil {
			t.Fatal("the model did not panic: the test checks nothing")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not end")
	}
	if after := p.termios(); after != before {
		t.Error("the terminal was left raw after a panic")
	}
	p.shown(leaveScreen)
}

// SIGTERM and SIGHUP end the picker as q does, with the terminal put back,
// instead of killing the process with the terminal raw.
func TestRunEndsOnASignalWithTheTerminalPutBack(t *testing.T) {
	for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGHUP} {
		p := openPty(t)
		before := p.termios()
		done := runOn(p, testModel("default"), nil)
		if err := syscall.Kill(os.Getpid(), sig); err != nil {
			t.Fatal(err)
		}
		if r := p.ended(done); r.err != nil || r.act.Kind != ActQuit || r.act.Signal != nil {
			t.Errorf("%v: Run = %+v, %v; want quit", sig, r.act, r.err)
		}
		if after := p.termios(); after != before {
			t.Errorf("%v: the terminal was not put back", sig)
		}
	}
}

// The terminal going away (its other side closed: the window shut, the
// connection lost) ends the picker as q does: there is nobody to tell.
func TestRunEndsAsQuitWhenTheTerminalHangsUp(t *testing.T) {
	p := openPty(t)
	done := runOn(p, testModel("default"), nil)
	if err := p.master.Close(); err != nil {
		t.Fatal(err)
	}
	if r := p.ended(done); r.err != nil || r.act.Kind != ActQuit {
		t.Errorf("Run = %+v, %v; want quit and no error", r.act, r.err)
	}
}

// A read of the terminal that fails for another reason is an error, which
// the caller reports: it is not taken for the user quitting. Here the
// terminal was opened for writing only, so the read of the key fails with
// EBADF.
func TestRunReturnsAFailedReadAsAnError(t *testing.T) {
	p := openPty(t)
	writeOnly, err := os.OpenFile(p.tty.Name(), os.O_WRONLY|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { writeOnly.Close() })
	before := p.termios()
	p.tty = writeOnly
	done := runOn(p, testModel("default"), nil)
	p.typed("j")
	r := p.ended(done)
	if !errors.Is(r.err, syscall.EBADF) || r.act.Kind != ActNone {
		t.Errorf("Run = %+v, %v; want no action and an error that is EBADF", r.act, r.err)
	}
	if r.err != nil && !strings.Contains(r.err.Error(), "the terminal") {
		t.Errorf("the error does not say what failed: %v", r.err)
	}
	if after := p.termios(); after != before {
		t.Error("the terminal was not put back")
	}
	p.shown(leaveScreen)
}

// A row is erased before its text is written, with the cursor on the first
// column, and never after it: a line fills its row by this program's
// measure, and with the cursor on the last column and the wrap pending, an
// erase to the end of the line or of the screen may take that column's
// character with it.
func TestRunErasesARowBeforeItsTextNeverAfter(t *testing.T) {
	p := openPty(t)
	m := testModel("default")
	load(m)
	done := runOn(p, m, nil)
	p.shown("\x1b[H")
	p.typed("\x12") // Ctrl-R: drawn once more
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		p.mu.Lock()
		frames := strings.Count(p.out.String(), "\x1b[H")
		p.mu.Unlock()
		if frames >= 2 {
			break
		}
	}
	p.typed("q")
	if r := p.ended(done); r.err != nil || r.act.Kind != ActQuit {
		t.Fatalf("Run = %+v, %v; want quit", r.act, r.err)
	}
	p.shown(leaveScreen)
	p.mu.Lock()
	out := p.out.String()
	p.mu.Unlock()
	if !strings.Contains(out, "claude-profile") {
		t.Fatalf("nothing was drawn: %q", out)
	}
	for _, erase := range []string{"\x1b[0K", "\x1b[J", "\x1b[0J"} {
		if strings.Contains(out, erase) {
			t.Errorf("%q is written", erase)
		}
	}
	// What is left after the rows' own starts must hold no erase.
	starts := strings.Count(out, "\x1b[H\x1b[K") + strings.Count(out, "\r\n\x1b[K")
	if all := strings.Count(out, "\x1b[K"); all != starts {
		t.Errorf("%d of %d erases are not at the start of a row: after a line's text", all-starts, all)
	}
	if rows := strings.Count(out, "\x1b[H") + strings.Count(out, "\r\n"); starts != rows || rows < 2*m.H {
		t.Errorf("%d of %d rows are erased before their text (two frames of %d rows were expected)", starts, rows, m.H)
	}
}

// TestRunInAnotherProcess is not a test: it is the picker run by
// TestRunPutsTheTerminalBackBeforeASignalsOwnEnd, in a process that a
// signal may end.
func TestRunInAnotherProcess(t *testing.T) {
	path := os.Getenv("TUI_TEST_RUN_ON")
	if path == "" {
		return
	}
	tty, err := os.OpenFile(path, os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(9)
	}
	_, _ = Run(tty, testModel("default"), make(chan any), nil)
	os.Exit(7) // Run returned, as it does for q
}

// picker is the picker in a process of its own, on p.
type picker struct {
	cmd    *exec.Cmd
	stderr bytes.Buffer
	waited chan error
}

// startPicker starts TestRunInAnotherProcess on p, with the signals named
// in ignored (as a shell's trap names them: INT, HUP, QUIT) set to be
// ignored before the test binary starts, as nohup and a shell's & in a
// script do, and returns once the picker is drawn and reads the keys.
func startPicker(t *testing.T, p *pty, ignored string) *picker {
	t.Helper()
	k := &picker{waited: make(chan error, 1)}
	k.cmd = exec.Command(os.Args[0], "-test.run=^TestRunInAnotherProcess$")
	if ignored != "" {
		if _, err := exec.LookPath("sh"); err != nil {
			t.Skipf("no sh here: %v", err)
		}
		k.cmd = exec.Command("sh", "-c", `trap "" `+ignored+`; exec "$0" "$@"`, os.Args[0], "-test.run=^TestRunInAnotherProcess$")
	}
	k.cmd.Env = append(os.Environ(), "TUI_TEST_RUN_ON="+p.tty.Name())
	k.cmd.Stderr = &k.stderr
	if err := k.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() { k.waited <- k.cmd.Wait() }()
	t.Cleanup(func() {
		if k.cmd.ProcessState == nil {
			_ = k.cmd.Process.Kill()
			<-k.waited
		}
	})
	p.shown(enterScreen)
	if raw := p.termios(); raw.Lflag&syscall.ICANON != 0 {
		t.Fatal("the terminal is not raw while the picker runs: the test checks nothing")
	}
	return k
}

// end waits for the picker's process to end, and reports whether it did.
func (k *picker) end(wait time.Duration) bool {
	select {
	case <-k.waited:
		return true
	case <-time.After(wait):
		return false
	}
}

// takes reports whether the picker's process has a handler for sig, and
// whether it ignores it, as the kernel says.
func (k *picker) takes(t *testing.T, sig syscall.Signal) (caught, ignored bool) {
	t.Helper()
	status, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", k.cmd.Process.Pid))
	if err != nil {
		t.Fatal(err)
	}
	mask := func(key string) bool {
		for _, l := range strings.Split(string(status), "\n") {
			if v, ok := strings.CutPrefix(l, key+":"); ok {
				var m uint64
				if _, err := fmt.Sscanf(strings.TrimSpace(v), "%x", &m); err != nil {
					t.Fatalf("%s: %v", l, err)
				}
				return m&(1<<(uint(sig)-1)) != 0
			}
		}
		t.Fatalf("no %s in /proc/%d/status", key, k.cmd.Process.Pid)
		return false
	}
	return mask("SigCgt"), mask("SigIgn")
}

// SIGINT and SIGQUIT from another process (in raw mode Ctrl-C and Ctrl-\
// are keys, not signals) do what they do to any program, a death by SIGINT
// and Go's dump of every goroutine with exit status 2, but only after the
// terminal is put back: the dump can be read, and the shell that follows
// is not left raw on the alternate screen. SIGQUIT does so also when it
// was ignored as the process started, and SIGTERM then still ends the
// picker as q does: Go does not keep to that for these two, with or
// without the picker.
func TestRunPutsTheTerminalBackBeforeASignalsOwnEnd(t *testing.T) {
	for _, c := range []struct {
		sig     syscall.Signal
		ignored string
	}{{syscall.SIGINT, ""}, {syscall.SIGQUIT, ""}, {syscall.SIGQUIT, "QUIT"}, {syscall.SIGTERM, "TERM"}} {
		sig := c.sig
		p := openPty(t)
		before := p.termios()
		k := startPicker(t, p, c.ignored)
		if err := k.cmd.Process.Signal(sig); err != nil {
			t.Fatal(err)
		}
		if !k.end(10 * time.Second) {
			t.Fatalf("%v (ignored at the start: %q): the picker's process did not end: %s", sig, c.ignored, &k.stderr)
		}
		ws := k.cmd.ProcessState.Sys().(syscall.WaitStatus)
		switch sig {
		case syscall.SIGINT:
			if !ws.Signaled() || ws.Signal() != syscall.SIGINT {
				t.Errorf("SIGINT: the process ended with %v, not by the signal: %s", k.cmd.ProcessState, &k.stderr)
			}
		case syscall.SIGQUIT:
			if ws.ExitStatus() != 2 || !strings.Contains(k.stderr.String(), "SIGQUIT") || !strings.Contains(k.stderr.String(), "goroutine ") {
				t.Errorf("SIGQUIT (ignored at the start: %q): the process ended with %v and no dump of its goroutines: %s", c.ignored, k.cmd.ProcessState, &k.stderr)
			}
		case syscall.SIGTERM:
			if ws.Signaled() || ws.ExitStatus() != 7 {
				t.Errorf("SIGTERM (ignored at the start): the process ended with %v, want Run returning a quit (status 7): %s", k.cmd.ProcessState, &k.stderr)
			}
		}
		if after := p.termios(); after != before {
			t.Errorf("%v: the terminal was not put back", sig)
		}
		p.mu.Lock()
		left := strings.Contains(p.out.String(), leaveScreen)
		p.mu.Unlock()
		if !left {
			t.Errorf("%v: the alternate screen was not left", sig)
		}
	}
}

// A process started with SIGINT or SIGHUP ignored (under nohup, by a
// parent that ignores it, by a script's &) goes on ignoring it while the
// picker is shown, and the picker goes on: it draws what the next key asks
// for, and ends when it is told to.
func TestRunLeavesASignalIgnoredAtTheStartIgnored(t *testing.T) {
	for _, c := range []struct {
		sig  syscall.Signal
		trap string
	}{{syscall.SIGINT, "INT"}, {syscall.SIGHUP, "HUP"}} {
		p := openPty(t)
		before := p.termios()
		k := startPicker(t, p, c.trap)
		if caught, ignored := k.takes(t, c.sig); caught || !ignored {
			t.Errorf("%v: while the picker is shown the signal is caught: %v, ignored: %v; want ignored only", c.sig, caught, ignored)
		}
		if err := k.cmd.Process.Signal(c.sig); err != nil {
			t.Fatal(err)
		}
		p.typed("?")
		const help = "load everything again"
		for end := time.Now().Add(10 * time.Second); ; time.Sleep(5 * time.Millisecond) {
			p.mu.Lock()
			out := p.out.String()
			p.mu.Unlock()
			if strings.Contains(out, help) {
				break
			}
			if strings.Contains(out, leaveScreen) || time.Now().After(end) {
				t.Errorf("%v: the picker did not go on after the signal: the help was not drawn", c.sig)
				break
			}
		}
		if raw := p.termios(); raw == before {
			t.Errorf("%v: the terminal was put back while the picker should still be shown", c.sig)
		}
		p.typed("\x03") // Ctrl-C, a key here: quit
		if !k.end(10 * time.Second) {
			t.Fatalf("%v: the picker's process did not end when told to quit: %s", c.sig, &k.stderr)
		}
		if ws := k.cmd.ProcessState.Sys().(syscall.WaitStatus); ws.Signaled() || ws.ExitStatus() != 7 {
			t.Errorf("%v: the process ended with %v, want Run returning for the quit (status 7): %s", c.sig, k.cmd.ProcessState, &k.stderr)
		}
		if after := p.termios(); after != before {
			t.Errorf("%v: the terminal was not put back", c.sig)
		}
	}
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

// asked waits until the terminal has been sent the question and, after
// it, the mark that the answer may be typed (inputOpen). It reads on from
// the mark the call before it stopped at, so a question that was on the
// screen once already is waited for again.
//
// A picker that does not ask fails the test, with what it showed
// instead. That is known at once where there is something to see: the
// next mark opens another screen (keys typed ahead were taken), or the
// picker has left. Only a picker that neither opens nor leaves is waited
// for, and then for askQuiet of silence, not for a fixed time: a loaded
// machine that is still drawing is not failed for being slow.
func (p *pty) asked(question string) {
	p.t.Helper()
	if why := p.awaitAsked(question); why != "" {
		p.t.Fatalf("the terminal was never asked %q: %s", question, why)
	}
}

func (p *pty) awaitAsked(question string) (why string) {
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
			drawn, rest, ok := strings.Cut(out, inputOpen)
			if !ok {
				break
			}
			p.read += len(out) - len(rest)
			out = rest
			if strings.HasSuffix(drawn, "\x1b[?1049h") {
				continue // enterScreen hides the cursor too: not the mark
			}
			if strings.Contains(drawn, question) {
				return ""
			}
			return "it opened this for input instead:\n" + lastFrame(drawn)
		}
		switch {
		case strings.Contains(out, leaveScreen):
			return "the picker left first, having shown:\n" + lastFrame(out)
		case time.Since(last) > askQuiet:
			return fmt.Sprintf("nothing was opened for input, and the terminal was sent nothing more for %v. It shows:\n%s", askQuiet, lastFrame(out))
		case time.Since(start) > askLimit:
			return fmt.Sprintf("nothing was opened for input in %v. It shows:\n%s", askLimit, lastFrame(out))
		}
	}
}

// lastFrame is the text of the last frame in what the terminal was sent,
// without its escape sequences and its empty lines: what a person would
// see there.
func lastFrame(out string) string {
	if i := strings.LastIndex(out, "\x1b[H"); i >= 0 {
		out = out[i:]
	}
	var lines []string
	for _, l := range strings.Split(ansiRE.ReplaceAllString(out, ""), "\r\n") {
		if l = strings.TrimRight(l, " "); l != "" {
			lines = append(lines, "\t"+l)
		}
	}
	if len(lines) == 0 {
		return "\t(nothing)"
	}
	return strings.Join(lines, "\n")
}

func runMigrateOn(p *pty, m *Migrate) <-chan ran {
	done := make(chan ran, 1)
	go func() {
		act, err := RunMigrate(p.tty, m, make(chan any))
		done <- ran{act, err}
	}()
	return done
}

// A question of migrate's picker is answered only by keys typed after it
// was drawn: what was typed before the picker came up is discarded, and of
// keys that arrive together those after the one that brings the next
// question up are discarded too. Keys that arrive together and stay
// within a question all count.
func TestRunMigrateAnswersAQuestionOnlyWithWhatIsTypedAfterItIsDrawn(t *testing.T) {
	p := openPty(t)
	before := p.termios()
	m := migrateModel("", "", false, false, false)
	// Typed ahead, before the program reads anything: enough Enters and a
	// way to Yes for every question there is.
	p.typed("\r\r\r\r\x1b[B\r")
	done := runMigrateOn(p, m)
	p.asked("Migrate a session from which profile?")
	// Down and Enter together choose work; the rest answers nothing.
	p.typed("\x1b[B\r" + "\r\r\r\x1b[B\r")
	p.asked("Which session of work?")
	p.typed("1\n1\n1\nm\ny\n")
	p.asked("Migrate it to which profile?")
	p.typed("some text\rmore\rand more\rfour\rfly away\r")
	p.asked("Copy it there, or move it?")
	// Back, and whatever came with it is dropped as well.
	p.typed("\x1b[D" + "\r\r\x1b[B\r")
	p.asked("Migrate it to which profile?")
	p.typed("q")
	r := p.ended(done)
	if r.err != nil || r.act.Kind != ActQuit {
		t.Errorf("RunMigrate = %+v, %v; want a quit", r.act, r.err)
	}
	if m.step != stepTo || m.From != "work" || m.session != "id-new" {
		t.Errorf("the picker was left at question %d, from %q, session %q", m.step, m.From, m.session)
	}
	if after := p.termios(); after != before {
		t.Error("the terminal was not put back as it was")
	}
	// Pastes are asked for marked, and no longer once the picker has gone.
	p.shown(enterScreen + term.PasteOn)
	p.shown(term.PasteOff + leaveScreen)
}

// At the go-ahead nothing typed ahead, typed as text or pasted says yes:
// only Enter on Yes does, typed after the go-ahead is drawn.
func TestRunMigrateTakesAYesOnlyFromEnterOnYes(t *testing.T) {
	toGoAhead := func(t *testing.T) (*pty, *Migrate, <-chan ran) {
		p := openPty(t)
		m := migrateModel("work", "other", true, false, false)
		done := runMigrateOn(p, m)
		p.asked("Which session of work?")
		p.typed("\r" + "\x1b[B\r") // the way to Yes, too early
		p.asked("Move this session?")
		return p, m, done
	}
	for name, typed := range map[string]string{
		"y":                  "y\r",
		"prose":              "fly away\r",
		"j":                  "j\r",
		"a paste of the way": "\x1b[200~\x1b[B\r\x1b[201~\r",
		"a paste of y":       "\x1b[200~y\ry\x1b[201~y\r",
	} {
		t.Run(name, func(t *testing.T) {
			p, _, done := toGoAhead(t)
			p.typed(typed)
			if r := p.ended(done); r.err != nil || r.act.Kind != ActQuit {
				t.Errorf("RunMigrate = %+v, %v; want a quit", r.act, r.err)
			}
		})
	}
	for name, typed := range map[string][]string{
		"down and Enter together": {"\x1b[B\r"},
		"down, then Enter":        {"\x1b[B", "\r"},
		"around a paste":          {"\x1b[B", "\x1b[200~n\rq\x03\x1b[201~", "\r"},
	} {
		t.Run(name, func(t *testing.T) {
			p, m, done := toGoAhead(t)
			for _, s := range typed {
				p.typed(s)
				time.Sleep(20 * time.Millisecond) // a read each, mostly: either way it is a yes
			}
			if r := p.ended(done); r.err != nil || r.act.Kind != ActMigrate {
				t.Fatalf("RunMigrate = %+v, %v; want the migration", r.act, r.err)
			}
			if from, s, to, move := m.Chosen(); from != "work" || s.ID != "id-new" || to != "other" || !move {
				t.Errorf("chosen: %s %s %s move=%v", from, s.ID, to, move)
			}
		})
	}
}

// The profile picker is as it was: keys typed before it came up are taken
// (Enter, Enter repeats the last choice). It asks for marked pastes, as
// every screen that may ask a question does, and no longer once it has gone.
func TestRunLeavesTheProfilePickersInputAlone(t *testing.T) {
	p := openPty(t)
	p.typed("q") // before the picker is up
	done := make(chan ran, 1)
	go func() {
		act, err := Run(p.tty, testModel("default"), make(chan any), nil)
		done <- ran{act, err}
	}()
	if r := p.ended(done); r.err != nil || r.act.Kind != ActQuit {
		t.Errorf("Run = %+v, %v; want quit", r.act, r.err)
	}
	p.shown(enterScreen + term.PasteOn)
	p.shown(term.PasteOff + leaveScreen)
}

// unread is what the terminal holds that nothing has read: what the next
// program to read it (the shell) would be given.
func (p *pty) unread() string {
	p.t.Helper()
	fd := int(p.tty.Fd())
	var set syscall.FdSet
	word := int(unsafe.Sizeof(set.Bits[0])) * 8
	set.Bits[fd/word] |= 1 << (uint(fd) % uint(word))
	var tv syscall.Timeval
	n, err := syscall.Select(fd+1, &set, nil, nil, &tv)
	if err != nil {
		p.t.Fatalf("select: %v", err)
	}
	if n == 0 {
		return ""
	}
	buf := make([]byte, 8192)
	n, err = syscall.Read(fd, buf)
	if err != nil {
		p.t.Fatalf("reading what was left: %v", err)
	}
	return string(buf[:n])
}

// What is typed into migrate's picker and not taken by it is nobody
// else's either: when the picker leaves, what the terminal still holds
// unread is discarded. A paste on a terminal that does not mark pastes
// arrives as typing; with a q in it the picker leaves, and the lines
// after the q would otherwise be the shell's next commands.
func TestRunMigrateLeavesNothingUnreadOnTheTerminal(t *testing.T) {
	for name, last := range map[string]string{
		"left with q":          "q",
		"left at the go-ahead": "\r",
	} {
		t.Run(name, func(t *testing.T) {
			p := openPty(t)
			before := p.termios()
			m := migrateModel("work", "other", true, false, false)
			done := runMigrateOn(p, m)
			p.asked("Which session of work?")
			p.typed("\r")
			p.asked("Move this session?")
			// Far more than the picker reads at once after the key that
			// ends it: the rest is still in the terminal when it leaves.
			p.typed(last + strings.Repeat("rm -rf ./everything\r", 60))
			if r := p.ended(done); r.err != nil || r.act.Kind != ActQuit {
				t.Fatalf("RunMigrate = %+v, %v; want a quit", r.act, r.err)
			}
			if after := p.termios(); after != before {
				t.Error("the terminal was not put back as it was")
			}
			if left := p.unread(); left != "" {
				t.Errorf("the terminal was left holding %d bytes for the next program to read: %.60q…", len(left), left)
			}
		})
	}
}

// The profile picker asks for marked pastes and reads the terminal
// through the same decoder as migrate's picker: a paste arrives marked,
// and then its line ends and control keys are no keys (before migrate's
// picker, the marks were two unknown sequences and what was between them
// was typed, an Enter that launches included). Its printing characters
// are no keys either outside a text input: a pasted zq neither suspends
// nor quits, and a q typed after it quits.
func TestRunProfilePickerTakesNoKeyFromAMarkedPastesLineEnds(t *testing.T) {
	p := openPty(t)
	stayed := make(chan ActionKind, 8)
	done := runOn(p, testModel("default"), func(a Action) { stayed <- a.Kind })
	// Enter, Ctrl-C, Ctrl-D, Escape and an arrow, pasted; then Ctrl-R
	// typed, which the picker stays open for and says so.
	p.typed("\x1b[200~\r\n\x03\x04\x1b\x1b[B\x1b[201~" + "\x12")
	select {
	case kind := <-stayed:
		if kind != ActRefresh {
			t.Errorf("after the paste the picker did %v, want the refresh typed after it", kind)
		}
	case r := <-done:
		t.Fatalf("a marked paste ended the picker: %+v, %v", r.act, r.err)
	case <-time.After(10 * time.Second):
		t.Fatal("the key typed after the paste was never taken")
	}
	p.typed("\x1b[200~zq\x1b[201~")
	select {
	case kind := <-stayed:
		t.Errorf("a pasted zq did %v", kind)
	case r := <-done:
		t.Fatalf("a pasted zq ended the picker: %+v, %v", r.act, r.err)
	case <-time.After(300 * time.Millisecond):
	}
	p.typed("q")
	if r := p.ended(done); r.err != nil || r.act.Kind != ActQuit {
		t.Errorf("Run = %+v, %v; want the quit of a typed q", r.act, r.err)
	}
}

// Nothing typed into the profile picker is discarded, when it comes up
// (see the test above) or when it leaves: what it did not read is left on
// the terminal, as it always was. Only migrate's picker flushes.
func TestRunProfilePickerLeavesWhatItDidNotReadOnTheTerminal(t *testing.T) {
	p := openPty(t)
	done := runOn(p, testModel("default"), nil)
	p.typed("q" + strings.Repeat("echo next\r", 120))
	if r := p.ended(done); r.err != nil || r.act.Kind != ActQuit {
		t.Fatalf("Run = %+v, %v; want quit", r.act, r.err)
	}
	if left := p.unread(); !strings.Contains(left, "echo next") {
		t.Errorf("the profile picker discarded what was typed after its q: %q is left", left)
	}
}

// asker is a screen with one question: a brings it up (ActAsk), q leaves.
// It keeps every key it takes.
type asker struct {
	mu   sync.Mutex
	took string
	asks int
}

func (a *asker) Update(msg any) Action {
	k, ok := msg.(term.Key)
	if !ok || k.Type != term.KeyRune {
		return Action{}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.took += string(k.Rune)
	switch k.Rune {
	case 'a':
		a.asks++
		return Action{Kind: ActAsk}
	case 'q':
		return Action{Kind: ActQuit}
	}
	return Action{}
}

func (a *asker) View() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.asks == 0 {
		return []string{"No question"}
	}
	return []string{fmt.Sprintf("Question %d", a.asks)}
}

// RunScreen (the picker's and the monitor's loop) discards what was typed
// ahead only at a question: keys typed before the screen came up and keys
// typed together with no question among them are all taken; of keys that
// arrive with the one that brings a question up, those after it are not
// its answer. Nothing is discarded on leaving either.
func TestRunScreenDiscardsOnlyAtAQuestion(t *testing.T) {
	p := openPty(t)
	before := p.termios()
	s := &asker{}
	p.typed("xy") // before the screen is up
	done := make(chan ran, 1)
	go func() {
		act, err := RunScreen(p.tty, s, make(chan any), nil, "", "")
		done <- ran{act, err}
	}()
	p.shown(enterScreen + term.PasteOn)
	p.typed("a" + "bcd")
	p.asked("Question 1")
	p.typed("ef" + "a" + "gh")
	p.asked("Question 2")
	p.typed("q" + strings.Repeat("echo next\r", 120)) // more than one read
	if r := p.ended(done); r.err != nil || r.act.Kind != ActQuit {
		t.Fatalf("RunScreen = %+v, %v; want quit", r.act, r.err)
	}
	s.mu.Lock()
	took := s.took
	s.mu.Unlock()
	if took != "xyaefaq" {
		t.Errorf("the screen took %q, want %q", took, "xyaefaq")
	}
	if after := p.termios(); after != before {
		t.Error("the terminal was not put back as it was")
	}
	p.shown(term.PasteOff + leaveScreen)
	if left := p.unread(); !strings.Contains(left, "echo next") {
		t.Errorf("what was typed after q was discarded: %q is left", left)
	}
}

// A screen with an action running is ended by SIGINT and SIGQUIT from
// another process as by SIGTERM: Run returns a quit, so that its caller
// can wait for the action (a move cut off would be half done), and the
// signal is not given back to end the process. The quit carries the signal,
// known while the action runs, for the caller to end as once it is done.
func TestRunBusyIsNotKilledByASignal(t *testing.T) {
	for _, sig := range []syscall.Signal{syscall.SIGINT, syscall.SIGQUIT, syscall.SIGTERM, syscall.SIGHUP} {
		p := openPty(t)
		m := testModel("default")
		m.running = "move on x"
		done := runOn(p, m, nil)
		if err := syscall.Kill(os.Getpid(), sig); err != nil {
			t.Fatal(err)
		}
		if r := p.ended(done); r.err != nil || r.act.Kind != ActQuit || r.act.Signal != sig {
			t.Errorf("%v: Run = %+v, %v; want quit with the signal", sig, r.act, r.err)
		}
	}
}
