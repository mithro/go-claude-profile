package machines

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/mithro/go-claude-profile/internal/colour"
	"github.com/mithro/go-claude-profile/internal/monitor"
)

const (
	// OldAfter is how long a reading asked for may take before the last
	// one counts as old; DeadAfter, before the link is ended and started
	// again.
	OldAfter  = 15 * time.Second
	DeadAfter = 60 * time.Second
	// HelloAfter is how long a program has to say hello before it is
	// ended and started again: one that connects and says nothing, or
	// nothing that is a hello, is not waited on for ever.
	HelloAfter = 30 * time.Second
	// MaxBackoff is the longest wait before a link is started again: 1 s
	// the first time, then twice as long each time.
	MaxBackoff = 60 * time.Second
	// maxSaid is how much of a line the other side said is repeated.
	maxSaid = 200
)

// MaxLine is the longest line a reporter may write: a reading of every
// session of a busy machine is a few megabytes, and a line that only
// grows is not kept. One longer ends the link.
var MaxLine = 64 << 20

var errLong = errors.New("line too long")

// readLine reads a line of at most max bytes, its newline with it; errLong
// for a longer one, whose rest is left unread.
func readLine(in *bufio.Reader, max int) ([]byte, error) {
	var line []byte
	for {
		part, err := in.ReadSlice('\n')
		line = append(line, part...)
		if len(line) > max {
			return nil, errLong
		}
		if err != bufio.ErrBufferFull {
			return line, err
		}
	}
}

// closeWait is how long a program that was told to end is waited for. One
// that will not end is left behind: a link that is closed comes back.
var closeWait = 5 * time.Second

// Proc is a program started with pipes: the ssh of a link. Wait returns
// when it has ended; Kill ends it, and may be called more than once.
type Proc struct {
	Stdin          io.WriteCloser
	Stdout, Stderr io.Reader
	Wait           func() error
	Kill           func()
}

// Start starts a program.
type Start func(argv []string) (*Proc, error)

// Options are what a link is made with.
type Options struct {
	Start Start
	// Now and After are the clock; nil is the real one.
	Now   func() time.Time
	After func(d time.Duration) <-chan time.Time
	// Changed is called, from the link's own goroutine, when its state or
	// its reading has changed; nil for nobody.
	Changed func()
	// LocalHost is this machine's host name: a reporter that says it is
	// this machine is not read twice, and its link is closed for good. ""
	// closes none.
	LocalHost string
	// Version is this claude-profile's: a machine on the same one does
	// not say which.
	Version string
}

// Link is the connection to one machine's reporter: an ssh that runs
// claude-profile global-monitor --report there, started again whenever it
// ends, for as long as the link is not closed.
type Link struct {
	e Entry
	o Options

	mu       sync.Mutex
	state    string
	since    time.Time
	err      string
	host     string
	version  string
	snap     *monitor.Snapshot
	full     bool
	colours  map[string]colour.Colour
	received time.Time
	// asked is when the oldest reading asked for and not yet come was
	// asked for; zero when none is awaited.
	asked    time.Time
	stdin    io.Writer // of the program, while it is connected
	proc     *Proc
	self     bool
	readings int

	poke   chan struct{} // a reading was asked for
	closed chan struct{}
	done   chan struct{}
	once   sync.Once
}

// NewLink makes the link to e and starts connecting.
func NewLink(e Entry, o Options) *Link {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.After == nil {
		o.After = time.After
	}
	l := &Link{e: e, o: o, state: monitor.MachineConnecting, since: o.Now(), poke: make(chan struct{}, 1), closed: make(chan struct{}), done: make(chan struct{})}
	go l.run()
	return l
}

func (l *Link) changed() {
	if l.o.Changed != nil {
		l.o.Changed()
	}
}

func (l *Link) set(state, err string) {
	l.mu.Lock()
	l.state, l.err, l.since = state, err, l.o.Now()
	l.mu.Unlock()
	l.changed()
}

func (l *Link) isClosed() bool {
	select {
	case <-l.closed:
		return true
	default:
		return false
	}
}

// run keeps the link up until it is closed.
func (l *Link) run() {
	defer close(l.done)
	backoff := time.Second
	for {
		if l.isClosed() {
			return
		}
		l.set(monitor.MachineConnecting, "")
		why, read := "", false
		proc, err := l.o.Start(SSHArgv(l.e))
		if err != nil {
			why = err.Error()
		} else {
			why, read = l.serve(proc)
		}
		if l.isClosed() || l.Self() {
			return
		}
		l.set(monitor.MachineLost, why)
		if read {
			backoff = time.Second
		}
		select {
		case <-l.o.After(backoff):
		case <-l.closed:
			return
		}
		backoff = min(backoff*2, MaxBackoff)
	}
}

// said is a line the other side wrote, as it is repeated here: one line,
// nothing a terminal would act on, and not long.
func said(line string) string {
	line = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, strings.TrimSpace(line))
	if r := []rune(line); len(r) > maxSaid {
		line = string(r[:maxSaid]) + "…"
	}
	return line
}

// sameHost reports whether two host names are one machine's, whatever the
// case: the same whole name where both have a domain (dev.site-a is not
// dev.site-b), else the same first label.
func sameHost(a, b string) bool {
	a, b = strings.ToLower(a), strings.ToLower(b)
	if a == "" || b == "" {
		return false
	}
	if strings.Contains(a, ".") && strings.Contains(b, ".") {
		return a == b
	}
	short := func(s string) string {
		s, _, _ = strings.Cut(s, ".")
		return s
	}
	return short(a) == short(b)
}

// serve is one run of the program: it returns why it ended, and whether a
// reading came.
func (l *Link) serve(proc *Proc) (why string, read bool) {
	l.mu.Lock()
	l.proc = proc
	l.mu.Unlock()
	// Closed while it was being started.
	if l.isClosed() {
		proc.Kill()
	}
	// Everything it says is read, to the end: a program that is not read
	// cannot write, and one that cannot write may never end.
	lines := make(chan []byte)
	problem := make(chan string, 1)
	go func() {
		defer close(lines)
		in := bufio.NewReader(proc.Stdout)
		for {
			line, err := readLine(in, MaxLine)
			if err == errLong {
				// Said, and the rest passed over without being kept.
				problem <- fmt.Sprintf("it wrote a line longer than %d bytes", MaxLine)
				io.Copy(io.Discard, in)
				return
			}
			if len(bytes.TrimSpace(line)) > 0 {
				lines <- line
			}
			if err != nil {
				return
			}
		}
	}()
	// The last thing it said on standard error is why it ended.
	lastErr := make(chan string, 1)
	go func() {
		// A line's start is enough of it: a long one is not kept.
		last, rest := "", false
		in := bufio.NewReaderSize(proc.Stderr, 4096)
		for {
			part, err := in.ReadSlice('\n')
			if !rest {
				if s := said(string(part)); s != "" {
					last = s
				}
			}
			rest = err == bufio.ErrBufferFull
			if err != nil && !rest {
				break
			}
		}
		lastErr <- last
	}()
	reason, first, hello := "", "", false
	var timer <-chan time.Time
	old := false // the first wait for an answer is over
	helloBy := l.o.After(HelloAfter)
loop:
	for {
		select {
		case why := <-problem:
			reason = why
			break loop
		case <-helloBy:
			helloBy = nil
			if !hello {
				reason = "its claude-profile cannot report: no hello for " + HelloAfter.String()
				break loop
			}
		case line, ok := <-lines:
			if !ok {
				break loop
			}
			if !hello {
				var h monitor.Hello
				if json.Unmarshal(line, &h) != nil || h.Protocol == 0 {
					// A shell's greeting, say: passed over. Should no
					// hello follow, the first such line is what is said.
					if first == "" {
						first = said(string(line))
					}
					continue
				}
				hello = true
				if sameHost(h.Host, l.o.LocalHost) {
					l.mu.Lock()
					l.self, l.host = true, h.Host
					l.mu.Unlock()
					// Whoever shows it is told: it is no longer connecting.
					l.changed()
					reason = "it is this machine"
					break loop
				}
				note := ""
				if h.Protocol > monitor.ReportProtocol {
					note = "a newer claude-profile than this one"
				}
				l.mu.Lock()
				l.state, l.err, l.since, l.host, l.stdin = monitor.MachineConnected, note, l.o.Now(), h.Host, proc.Stdin
				// What it has is from before this connection: this one's
				// first reading takes its place, with the transcripts or
				// without.
				l.full = false
				l.version = h.Version
				if h.Version == l.o.Version {
					l.version = ""
				}
				l.mu.Unlock()
				l.changed()
				// Its first reading is asked for at once.
				l.Read()
				continue
			}
			var r monitor.Reading
			if json.Unmarshal(line, &r) != nil || r.Reading == nil {
				continue // not a reading: a later version may say more
			}
			l.mu.Lock()
			// One without the transcripts does not take the place of one
			// with: the numbers it lacks would blink out.
			if r.Full || !l.full || l.snap == nil {
				snap := r.Reading.Snapshot
				l.snap, l.full, l.colours = &snap, r.Full, r.Colours
			}
			l.received, l.asked = l.o.Now(), time.Time{}
			l.readings++
			l.mu.Unlock()
			timer, old, read = nil, false, true
			l.changed()
		case <-l.poke:
			l.mu.Lock()
			waiting := !l.asked.IsZero()
			l.mu.Unlock()
			if waiting && timer == nil {
				timer, old = l.o.After(OldAfter), false
			}
		case <-timer:
			if !old {
				// Its reading is old from now (Machine works that out):
				// whoever shows it is told.
				timer, old = l.o.After(DeadAfter-OldAfter), true
				l.changed()
				continue
			}
			// Out of the loop, where its end is waited for, but not for
			// ever.
			reason = "no reading for " + DeadAfter.String()
			break loop
		case <-l.closed:
			break loop
		}
	}
	proc.Kill()
	// What it still says is passed over, and its end is waited for, but
	// not for ever: one that will not end is left behind.
	type end struct {
		stderr string
		err    error
	}
	ended := make(chan end, 1)
	go func() {
		for range lines {
		}
		stderr := <-lastErr
		ended <- end{stderr, proc.Wait()}
	}()
	stderr, werr := "", error(nil)
	select {
	case e := <-ended:
		stderr, werr = e.stderr, e.err
	case <-time.After(closeWait):
		if reason == "" {
			reason = "its ssh did not end when it was told to"
		}
	}
	l.mu.Lock()
	l.stdin, l.proc, l.asked = nil, nil, time.Time{}
	l.mu.Unlock()
	switch {
	case reason != "":
		return reason, read
	case stderr != "":
		return stderr, read
	case !hello && first != "":
		return "its claude-profile cannot report: it said " + strconvQuote(first), read
	case !hello:
		why = "its claude-profile cannot report: it said nothing"
	default:
		why = "the connection ended"
	}
	if werr != nil && hello {
		why += " (" + said(werr.Error()) + ")"
	}
	return why, read
}

func strconvQuote(s string) string { return "\"" + s + "\"" }

// Read asks the machine for a reading, if its reporter is connected. The
// reading comes later, and Changed is called when it has.
func (l *Link) Read() {
	l.mu.Lock()
	w := l.stdin
	if w != nil && l.asked.IsZero() {
		l.asked = l.o.Now()
	}
	l.mu.Unlock()
	if w == nil {
		return
	}
	// Outside the lock: a program that does not read must not hold up
	// whoever asks how the link is.
	go io.WriteString(w, "read\n")
	select {
	case l.poke <- struct{}{}:
	default:
	}
}

// Machine is how the link is now, and its last reading.
func (l *Link) Machine() monitor.Machine {
	l.mu.Lock()
	defer l.mu.Unlock()
	m := monitor.Machine{Name: l.e.Name, State: l.state, Since: l.since, Error: l.err, Host: l.host, Version: l.version,
		Snap: l.snap, Received: l.received, Full: l.full, Colours: l.colours}
	if l.self {
		// It is this machine: said, and nothing of it shown.
		return monitor.Machine{Name: l.e.Name, State: monitor.MachineSelf, Since: l.since, Host: l.host}
	}
	if l.snap != nil {
		// Old: its link is not up; or a reading asked for has not come
		// in time; or it is from before this connection, which has
		// brought none yet.
		m.Old = l.state != monitor.MachineConnected || (!l.asked.IsZero() && l.o.Now().Sub(l.asked) >= OldAfter) || l.received.Before(l.since)
	}
	return m
}

// Self reports whether the machine turned out to be this machine: its
// link is closed, and it is to be left out.
func (l *Link) Self() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.self
}

// Readings is how many readings have come.
func (l *Link) Readings() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.readings
}

// Close ends the program and the link, and returns when both have ended.
func (l *Link) Close() {
	l.once.Do(func() { close(l.closed) })
	l.mu.Lock()
	proc := l.proc
	l.mu.Unlock()
	if proc != nil {
		proc.Kill()
	}
	<-l.done
}
