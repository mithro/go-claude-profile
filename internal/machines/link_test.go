package machines

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mithro/go-claude-profile/internal/monitor"
	"github.com/mithro/go-claude-profile/internal/sessions"
)

// remote is one run of the fake remote side: what the link started.
type remote struct {
	argv   []string
	stdin  *bufio.Reader // what the link writes
	out    io.WriteCloser
	errw   io.WriteCloser
	ended  chan error
	killed chan struct{}
	once   sync.Once
}

func (r *remote) say(t *testing.T, line string) {
	t.Helper()
	if _, err := io.WriteString(r.out, line+"\n"); err != nil {
		t.Fatalf("the link does not read: %v", err)
	}
}

func (r *remote) hello(t *testing.T, host string) {
	r.say(t, fmt.Sprintf(`{"claude_profile_report":1,"version":"1.0.post9","host":%q}`, host))
}

func reading(label string, full bool) string {
	snap := monitor.Snapshot{TakenAt: time.Unix(1000, 0).UTC(), Profiles: []monitor.Slice{{Profile: "work", Account: "w@example.com", Present: true, Sessions: 1}},
		Sessions: []monitor.Session{{Session: sessions.Session{Profile: "work", ID: "one", Label: label, Status: "busy", State: sessions.Running}}}, Chromes: []monitor.Chrome{}}
	data, _ := json.Marshal(monitor.Reading{Reading: &monitor.Report{Snapshot: snap}, Full: full})
	return string(data)
}

// asked waits for the link to ask for a reading.
func (r *remote) asked(t *testing.T) {
	t.Helper()
	got := make(chan string, 1)
	go func() { line, _ := r.stdin.ReadString('\n'); got <- line }()
	select {
	case line := <-got:
		if line != "read\n" {
			t.Fatalf("the link wrote %q, want read", line)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the link did not ask for a reading")
	}
}

// end ends the program: its last words on standard error, and how it
// exited.
func (r *remote) end(stderr string, err error) {
	r.once.Do(func() {
		io.WriteString(r.errw, stderr)
		r.errw.Close()
		r.out.Close()
		r.ended <- err
	})
}

// world is the fake remote side and clock of a link.
type world struct {
	t       *testing.T
	mu      sync.Mutex
	now     time.Time
	starts  chan *remote
	waits   chan time.Duration // the waits before starting again
	deads   chan time.Duration // the waits for an answer
	hellos  chan time.Duration // the waits for a hello
	timers  []timer
	changed chan struct{}
	fail    error // what Start fails with
}

type timer struct {
	d  time.Duration
	ch chan time.Time
}

func newWorld(t *testing.T) *world {
	return &world{t: t, now: time.Date(2026, 12, 25, 16, 0, 0, 0, time.Local), starts: make(chan *remote, 16), waits: make(chan time.Duration, 64), deads: make(chan time.Duration, 64), hellos: make(chan time.Duration, 64), changed: make(chan struct{}, 1024)}
}

func (w *world) options() Options {
	return Options{Version: "1.0.post12",
		Start: func(argv []string) (*Proc, error) {
			w.mu.Lock()
			fail := w.fail
			w.mu.Unlock()
			if fail != nil {
				return nil, fail
			}
			inR, inW := io.Pipe()
			outR, outW := io.Pipe()
			errR, errW := io.Pipe()
			r := &remote{argv: argv, stdin: bufio.NewReader(inR), out: outW, errw: errW, ended: make(chan error, 1), killed: make(chan struct{})}
			w.starts <- r
			var kill sync.Once
			return &Proc{Stdin: inW, Stdout: outR, Stderr: errR,
				Wait: func() error { return <-r.ended },
				Kill: func() {
					kill.Do(func() { close(r.killed) })
					inR.Close()
					r.end("", errors.New("signal: terminated"))
				}}, nil
		},
		Now: func() time.Time { w.mu.Lock(); defer w.mu.Unlock(); return w.now },
		After: func(d time.Duration) <-chan time.Time {
			ch := make(chan time.Time, 1)
			w.mu.Lock()
			w.timers = append(w.timers, timer{d, ch})
			w.mu.Unlock()
			// The two waits for an answer are of lengths no wait before
			// starting again has.
			if d == OldAfter || d == DeadAfter-OldAfter {
				w.deads <- d
			} else if d == HelloAfter {
				w.hellos <- d
			} else {
				w.waits <- d
			}
			return ch
		},
		Changed: func() {
			select {
			case w.changed <- struct{}{}:
			default:
			}
		},
	}
}

// started waits for the link to start its program.
func (w *world) started() *remote {
	w.t.Helper()
	select {
	case r := <-w.starts:
		return r
	case <-time.After(5 * time.Second):
		w.t.Fatal("the link did not start its program")
		return nil
	}
}

// wait waits for the link to start a wait, and says how long it is.
func (w *world) wait() time.Duration {
	w.t.Helper()
	select {
	case d := <-w.waits:
		return d
	case <-time.After(5 * time.Second):
		w.t.Fatal("the link did not wait")
		return 0
	}
}

// dead waits for the link to start waiting for an answer, and says how
// long that wait is.
func (w *world) dead() time.Duration {
	w.t.Helper()
	select {
	case d := <-w.deads:
		return d
	case <-time.After(5 * time.Second):
		w.t.Fatal("the link does not wait for an answer")
		return 0
	}
}

// pass moves the clock on by d and ends every wait of d or less.
func (w *world) pass(d time.Duration) {
	w.mu.Lock()
	w.now = w.now.Add(d)
	var left []timer
	for _, tm := range w.timers {
		if tm.d <= d {
			tm.ch <- w.now
		} else {
			left = append(left, timer{tm.d - d, tm.ch})
		}
	}
	w.timers = left
	w.mu.Unlock()
}

// until waits for the link's machine to be as ok says.
func until(t *testing.T, l *Link, what string, ok func(m monitor.Machine) bool) monitor.Machine {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		m := l.Machine()
		if ok(m) {
			return m
		}
		if time.Now().After(deadline) {
			t.Fatalf("the link is never %s: %+v", what, m)
		}
		time.Sleep(time.Millisecond)
	}
}

var entry = Entry{Name: "big", SSH: "tim@big.example.net", Command: DefaultCommand}

// A link connects, asks for a reading once it has the hello, and has the
// reading when it comes.
func TestLinkReads(t *testing.T) {
	w := newWorld(t)
	l := NewLink(entry, w.options())
	defer l.Close()
	if m := l.Machine(); m.Name != "big" || m.State != monitor.MachineConnecting || m.Snap != nil {
		t.Errorf("at first: %+v", m)
	}
	r := w.started()
	if !reflect.DeepEqual(r.argv, SSHArgv(entry)) {
		t.Errorf("it started %q", r.argv)
	}
	r.hello(t, "big")
	m := until(t, l, "connected", func(m monitor.Machine) bool { return m.State == monitor.MachineConnected })
	if m.Host != "big" || m.Version != "1.0.post9" || m.Snap != nil || m.Old {
		t.Errorf("connected: %+v", m)
	}
	r.asked(t)
	r.say(t, reading("first", false))
	m = until(t, l, "read", func(m monitor.Machine) bool { return m.Snap != nil })
	if m.Full || m.Snap.Sessions[0].Label != "first" || m.Old || !m.Received.Equal(w.options().Now()) || l.Readings() != 1 {
		t.Errorf("the first reading: %+v", m)
	}
	r.say(t, reading("second", true))
	m = until(t, l, "read in full", func(m monitor.Machine) bool { return m.Full })
	if m.Snap.Sessions[0].Label != "second" {
		t.Errorf("the full reading: %+v", m.Snap.Sessions)
	}
	// One without the transcripts does not take a full one's place.
	r.say(t, reading("third", false))
	r.say(t, `{"something":"a later version says"}`)
	r.say(t, reading("fourth", true))
	m = until(t, l, "read again", func(m monitor.Machine) bool { return m.Snap.Sessions[0].Label == "fourth" })
	if l.Readings() != 4 || !m.Full {
		t.Errorf("readings %d, %+v", l.Readings(), m)
	}
	select {
	case <-w.changed:
	default:
		t.Error("nobody was told that the link changed")
	}
	// Asked again when asked to.
	l.Read()
	r.asked(t)
	// The same version as this one's is not said.
	if m.Version == "" {
		t.Error("another version is not said")
	}
}

// When its program ends, the link is lost with the program's last words,
// keeps its reading as an old one, and is started again: after 1 s, then
// twice as long each time to a minute, and after 1 s again once a reading
// has come.
func TestLinkStartsAgain(t *testing.T) {
	w := newWorld(t)
	l := NewLink(entry, w.options())
	defer l.Close()
	var waits []time.Duration
	for i := 0; i < 9; i++ {
		r := w.started()
		r.end("Warning: something\n\nssh: connect to host big port 22: Connection refused\n\n", errors.New("exit status 255"))
		d := w.wait()
		waits = append(waits, d)
		m := until(t, l, "lost", func(m monitor.Machine) bool { return m.State == monitor.MachineLost })
		if m.Error != "ssh: connect to host big port 22: Connection refused" || m.Snap != nil {
			t.Fatalf("lost: %+v", m)
		}
		w.pass(d)
	}
	want := []time.Duration{1, 2, 4, 8, 16, 32, 60, 60, 60}
	for i := range want {
		want[i] *= time.Second
	}
	if !reflect.DeepEqual(waits, want) {
		t.Errorf("it waited %v, want %v", waits, want)
	}
	r := w.started()
	r.hello(t, "big")
	r.asked(t)
	r.say(t, reading("one", true))
	until(t, l, "read", func(m monitor.Machine) bool { return m.Snap != nil })
	r.end("", nil)
	m := until(t, l, "lost", func(m monitor.Machine) bool { return m.State == monitor.MachineLost })
	if m.Snap == nil || !m.Old || m.Error != "the connection ended" {
		t.Errorf("lost with a reading: %+v", m)
	}
	if d := w.wait(); d != time.Second {
		t.Errorf("after a reading it waited %v", d)
	}
	// A program that cannot be started at all is lost the same way.
	w.mu.Lock()
	w.fail = errors.New("exec: ssh: not found")
	w.mu.Unlock()
	w.pass(time.Second)
	until(t, l, "lost for no ssh", func(m monitor.Machine) bool { return m.Error == "exec: ssh: not found" })
}

// What is not a claude-profile that reports: said, not waited on for
// ever. Lines before the hello (a shell's greeting) are passed over.
func TestLinkHello(t *testing.T) {
	w := newWorld(t)
	l := NewLink(entry, w.options())
	defer l.Close()
	r := w.started()
	r.say(t, "Welcome to big!")
	r.say(t, `{"not":"a hello"}`)
	r.hello(t, "big")
	until(t, l, "connected after a greeting", func(m monitor.Machine) bool { return m.State == monitor.MachineConnected })
	r.end("", nil)
	w.pass(w.wait())

	r = w.started()
	r.say(t, "Welcome to big!")
	r.say(t, strings.Repeat("x", 500))
	r.end("", nil)
	m := until(t, l, "lost with no hello", func(m monitor.Machine) bool {
		return m.State == monitor.MachineLost && m.Error != "the connection ended"
	})
	if !strings.HasPrefix(m.Error, "its claude-profile cannot report: it said \"Welcome to big!\"") {
		t.Errorf("no hello: %q", m.Error)
	}
	w.pass(w.wait())

	// Standard error says more than the greeting does.
	r = w.started()
	r.end("claude-profile: unknown command \"global-monitor\"\n", errors.New("exit status 2"))
	until(t, l, "lost for an old claude-profile", func(m monitor.Machine) bool { return m.Error == `claude-profile: unknown command "global-monitor"` })
	w.pass(w.wait())

	// A newer protocol is read as far as it goes, and said.
	r = w.started()
	r.say(t, `{"claude_profile_report":7,"version":"3.0","host":"big"}`)
	m = until(t, l, "connected to a newer one", func(m monitor.Machine) bool { return m.State == monitor.MachineConnected })
	if m.Error != "a newer claude-profile than this one" {
		t.Errorf("a newer protocol: %+v", m)
	}
	r.asked(t)
	r.say(t, reading("newer", true))
	until(t, l, "read from a newer one", func(m monitor.Machine) bool { return m.Snap != nil })
}

// A reading is as long as it is: one of megabytes is read whole.
func TestLinkLongLine(t *testing.T) {
	w := newWorld(t)
	l := NewLink(entry, w.options())
	defer l.Close()
	r := w.started()
	r.hello(t, "big")
	r.asked(t)
	label := strings.Repeat("y", 5<<20)
	go io.WriteString(r.out, reading(label, true)+"\n")
	m := until(t, l, "read", func(m monitor.Machine) bool { return m.Snap != nil })
	if len(m.Snap.Sessions[0].Label) != 5<<20 {
		t.Errorf("the label came as %d bytes", len(m.Snap.Sessions[0].Label))
	}
}

// A link that is up and does not answer: its reading is old after 15 s,
// and after a minute the link is ended and started again.
func TestLinkThatDoesNotAnswer(t *testing.T) {
	w := newWorld(t)
	l := NewLink(entry, w.options())
	defer l.Close()
	r := w.started()
	r.hello(t, "big")
	r.asked(t)
	r.say(t, reading("one", true))
	until(t, l, "read", func(m monitor.Machine) bool { return m.Snap != nil })
	w.dead() // for the reading it asked for itself, which came
	l.Read()
	r.asked(t)
	if d := w.dead(); d != OldAfter {
		t.Fatalf("it waits %v for an answer", d)
	}
	w.pass(14 * time.Second)
	if m := l.Machine(); m.Old || m.State != monitor.MachineConnected {
		t.Errorf("after 14 s: %+v", m)
	}
	w.pass(time.Second)
	if m := l.Machine(); !m.Old || m.State != monitor.MachineConnected {
		t.Errorf("after 15 s: %+v", m)
	}
	if d := w.dead(); d != DeadAfter-OldAfter {
		t.Fatalf("then it waits %v", d)
	}
	select {
	case <-w.changed:
	default:
		t.Error("nobody was told that the reading is now old")
	}
	// Asking again does not make the wait start again.
	l.Read()
	r.asked(t)
	w.pass(45 * time.Second)
	select {
	case <-r.killed:
	case <-time.After(5 * time.Second):
		t.Fatal("a link that did not answer for a minute was not ended")
	}
	m := until(t, l, "lost", func(m monitor.Machine) bool { return m.State == monitor.MachineLost })
	if m.Error != "no reading for 1m0s" || !m.Old || m.Snap == nil {
		t.Errorf("lost: %+v", m)
	}
	// And an answer in time keeps it.
	w.pass(w.wait())
	r = w.started()
	r.hello(t, "big")
	r.asked(t)
	w.dead()
	w.pass(10 * time.Second)
	r.say(t, reading("two", true))
	until(t, l, "read again", func(m monitor.Machine) bool { return m.Snap.Sessions[0].Label == "two" })
	w.pass(time.Hour)
	time.Sleep(20 * time.Millisecond)
	if m := l.Machine(); m.State != monitor.MachineConnected || m.Old {
		t.Errorf("an answered link, an hour on with nothing asked: %+v", m)
	}
}

// A machine that turns out to be this machine is dropped, for good.
func TestLinkToThisMachine(t *testing.T) {
	w := newWorld(t)
	o := w.options()
	o.LocalHost = "x1c.example.net"
	l := NewLink(entry, o)
	defer l.Close()
	r := w.started()
	// What was said of its connecting is not what is waited for below.
	for len(w.changed) > 0 {
		<-w.changed
	}
	r.hello(t, "X1C")
	select {
	case <-r.killed:
	case <-time.After(5 * time.Second):
		t.Fatal("the link to this machine was not ended")
	}
	// Whoever shows it is told: it is no longer connecting. Nothing else
	// tells between the start and this hello.
	select {
	case <-w.changed:
	case <-time.After(5 * time.Second):
		t.Fatal("nobody was told that the machine is this machine")
	}
	if m := l.Machine(); m.State != monitor.MachineSelf || m.Host != "X1C" {
		t.Errorf("the machine: %+v", m)
	}
	deadline := time.Now().Add(5 * time.Second)
	for !l.Self() {
		if time.Now().After(deadline) {
			t.Fatal("the link does not say it is this machine")
		}
		time.Sleep(time.Millisecond)
	}
	select {
	case <-w.starts:
		t.Error("it was started again")
	case <-w.waits:
		t.Error("it waits to start again")
	case <-time.After(50 * time.Millisecond):
	}
}

// Close ends the program, whatever the link is doing, and comes back.
func TestLinkClose(t *testing.T) {
	closes := func(l *Link) {
		t.Helper()
		done := make(chan struct{})
		go func() { l.Close(); l.Close(); close(done) }()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("Close does not come back")
		}
	}
	// Connecting.
	w := newWorld(t)
	l := NewLink(entry, w.options())
	r := w.started()
	closes(l)
	<-r.killed
	// Connected.
	w = newWorld(t)
	l = NewLink(entry, w.options())
	r = w.started()
	r.hello(t, "big")
	until(t, l, "connected", func(m monitor.Machine) bool { return m.State == monitor.MachineConnected })
	closes(l)
	<-r.killed
	// Waiting to start again.
	w = newWorld(t)
	l = NewLink(entry, w.options())
	r = w.started()
	r.end("", nil)
	w.wait()
	closes(l)
	select {
	case <-w.starts:
		t.Error("a closed link was started again")
	case <-time.After(50 * time.Millisecond):
	}
	l.Read() // nothing, and no panic
}

// One machine that never answers holds up no other.
func TestLinksDoNotWaitForEachOther(t *testing.T) {
	slow, quick := newWorld(t), newWorld(t)
	block := make(chan struct{})
	so := slow.options()
	so.Start = func(argv []string) (*Proc, error) { <-block; return nil, errors.New("too late") }
	a := NewLink(Entry{Name: "slow", SSH: "slow", Command: DefaultCommand}, so)
	b := NewLink(entry, quick.options())
	r := quick.started()
	r.hello(t, "big")
	r.asked(t)
	r.say(t, reading("one", true))
	until(t, b, "read", func(m monitor.Machine) bool { return m.Snap != nil })
	if m := a.Machine(); m.State != monitor.MachineConnecting {
		t.Errorf("the slow one: %+v", m)
	}
	a.Read()
	b.Close()
	close(block)
	a.Close()
}

// A program that is told to end while it writes, and writes on before it
// goes: the link reads what it says to the end, so that the program can
// go, and Close comes back.
func TestLinkCloseWhileTheProgramWrites(t *testing.T) {
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	errR, errW := io.Pipe()
	ended := make(chan error, 1)
	started := make(chan struct{})
	var kill sync.Once
	o := Options{Start: func(argv []string) (*Proc, error) {
		close(started)
		return &Proc{Stdin: inW, Stdout: outR, Stderr: errR,
			Wait: func() error { return <-ended },
			Kill: func() {
				kill.Do(func() {
					inR.Close()
					go func() {
						// Its last words, written whether or not anyone
						// reads them: only then does it end.
						for i := 0; i < 3; i++ {
							io.WriteString(outW, reading("late", true)+"\n")
						}
						io.WriteString(errW, "terminated\n")
						outW.Close()
						errW.Close()
						ended <- errors.New("signal: terminated")
					}()
				})
			}}, nil
	}}
	l := NewLink(entry, o)
	<-started
	go io.WriteString(outW, `{"claude_profile_report":1,"version":"x","host":"big"}`+"\n")
	until(t, l, "connected", func(m monitor.Machine) bool { return m.State == monitor.MachineConnected })
	done := make(chan struct{})
	go func() { l.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("Close does not come back from a program that writes as it ends")
	}
}

// A program that will not end at all does not hold Close for ever.
func TestLinkCloseWhenTheProgramWillNotEnd(t *testing.T) {
	old := closeWait
	closeWait = 50 * time.Millisecond
	defer func() { closeWait = old }()
	_, inW := io.Pipe()
	outR, _ := io.Pipe()
	errR, _ := io.Pipe()
	never := make(chan error)
	started := make(chan struct{})
	l := NewLink(entry, Options{Start: func(argv []string) (*Proc, error) {
		close(started)
		return &Proc{Stdin: inW, Stdout: outR, Stderr: errR, Wait: func() error { return <-never }, Kill: func() {}}, nil
	}})
	<-started
	done := make(chan struct{})
	go func() { l.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("Close waits for ever for a program that will not end")
	}
}

// A program that connects and never says hello is ended and started
// again: it is not waited on for ever.
func TestLinkNoHelloInTime(t *testing.T) {
	w := newWorld(t)
	l := NewLink(entry, w.options())
	defer l.Close()
	r := w.started()
	select {
	case d := <-w.hellos:
		if d != HelloAfter {
			t.Fatalf("it waits %v for a hello", d)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the link does not wait for a hello with an end")
	}
	r.say(t, "Welcome to big!")
	w.pass(HelloAfter)
	select {
	case <-r.killed:
	case <-time.After(5 * time.Second):
		t.Fatal("a program that said no hello in time was not ended")
	}
	m := until(t, l, "lost", func(m monitor.Machine) bool { return m.State == monitor.MachineLost })
	if m.Error != "its claude-profile cannot report: no hello for 30s" {
		t.Errorf("lost: %q", m.Error)
	}
	// One that says hello in time is not ended when that time is up.
	w.pass(w.wait())
	r = w.started()
	r.hello(t, "big")
	until(t, l, "connected", func(m monitor.Machine) bool { return m.State == monitor.MachineConnected })
	w.pass(HelloAfter)
	time.Sleep(20 * time.Millisecond)
	select {
	case <-r.killed:
		t.Error("a program that said hello was ended when the time for it was up")
	default:
	}
}

// A line has an end: one longer than a reading can be ends the link, and
// is not kept in memory while it grows.
func TestLinkLineTooLong(t *testing.T) {
	old := MaxLine
	MaxLine = 1 << 20
	defer func() { MaxLine = old }()
	w := newWorld(t)
	l := NewLink(entry, w.options())
	defer l.Close()
	r := w.started()
	r.hello(t, "big")
	r.asked(t)
	out := r.out // r is the next program by the time this ends
	go func() {
		chunk := strings.Repeat("x", 64<<10)
		for i := 0; i < 64; i++ { // 4 MiB and no newline
			if _, err := io.WriteString(out, chunk); err != nil {
				return
			}
		}
	}()
	select {
	case <-r.killed:
	case <-time.After(10 * time.Second):
		t.Fatal("a program that wrote a line with no end was not ended")
	}
	m := until(t, l, "lost", func(m monitor.Machine) bool { return m.State == monitor.MachineLost })
	if m.Error != "it wrote a line longer than 1048576 bytes" {
		t.Errorf("lost: %q", m.Error)
	}
	// And a long line on standard error is cut, not kept.
	w.pass(w.wait())
	r = w.started()
	go func() {
		io.WriteString(r.errw, strings.Repeat("e", 1<<20)+"\nssh: the last words\n")
		r.end("", errors.New("exit status 255"))
	}()
	until(t, l, "lost again", func(m monitor.Machine) bool { return m.Error == "ssh: the last words" })
}

// The reading from before a connection was lost is old until the new
// connection has brought one: it is not shown as current meanwhile.
func TestLinkReadingFromBeforeIsOld(t *testing.T) {
	w := newWorld(t)
	l := NewLink(entry, w.options())
	defer l.Close()
	r := w.started()
	r.hello(t, "big")
	r.asked(t)
	r.say(t, reading("before", true))
	until(t, l, "read", func(m monitor.Machine) bool { return m.Snap != nil && !m.Old })
	r.end("", nil)
	until(t, l, "lost", func(m monitor.Machine) bool { return m.State == monitor.MachineLost })
	w.pass(w.wait())
	r = w.started()
	w.pass(time.Second)
	r.hello(t, "big")
	m := until(t, l, "connected again", func(m monitor.Machine) bool { return m.State == monitor.MachineConnected })
	if !m.Old || m.Snap == nil {
		t.Errorf("connected again, before its new reading: old %v", m.Old)
	}
	r.asked(t)
	// The new connection's first reading is one without the transcripts:
	// it takes the old one's place all the same, which is not shown as
	// current because something has come.
	r.say(t, reading("quick", false))
	m = until(t, l, "read again without transcripts", func(m monitor.Machine) bool { return !m.Old })
	if m.Snap.Sessions[0].Label != "quick" || m.Full {
		t.Errorf("after the new connection's first reading: label %q, full %v", m.Snap.Sessions[0].Label, m.Full)
	}
	r.say(t, reading("after", true))
	until(t, l, "read again", func(m monitor.Machine) bool { return m.Snap.Sessions[0].Label == "after" && !m.Old })
}

// Two machines are one only when their names say so: the same first
// label where either has no domain, the same whole name where both have.
func TestSameHost(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		want bool
	}{
		{"x1c", "x1c", true}, {"X1C", "x1c.example.net", true}, {"x1c.example.net", "x1c.example.net", true},
		{"dev.site-a", "dev.site-b", false}, {"x1c.example.net", "x1c.example.org", false}, {"x1c", "x1c2", false}, {"", "", false}, {"x1c", "", false},
	} {
		if got := sameHost(tc.a, tc.b); got != tc.want {
			t.Errorf("%q and %q: %v, want %v", tc.a, tc.b, got, tc.want)
		}
	}
}
