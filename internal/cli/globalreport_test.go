package cli

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mithro/go-claude-profile/internal/colour"
	"github.com/mithro/go-claude-profile/internal/monitor"
	"github.com/mithro/go-claude-profile/internal/sessions"
)

// reporter is a report run over pipes, with readings that are counted and
// can be held.
type reporter struct {
	t     *testing.T
	in    io.WriteCloser
	lines chan string // what it writes, line by line
	exit  chan int
	mu    sync.Mutex
	calls []bool        // each reading's noTranscripts
	hold  chan struct{} // a full reading waits for it, when not nil
}

func newReporter(t *testing.T) *reporter {
	r := &reporter{t: t, exit: make(chan int, 1)}
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	r.in, r.lines = inW, make(chan string, 64)
	go func() {
		defer close(r.lines)
		in := bufio.NewReader(outR)
		for {
			s, err := in.ReadString('\n')
			if s != "" {
				r.lines <- s
			}
			if err != nil {
				return
			}
		}
	}()
	f := newFixture(t)
	f.d.Stdin, f.d.Stdout = inR, outW
	read := func(noTranscripts bool) monitor.Snapshot {
		r.mu.Lock()
		r.calls = append(r.calls, noTranscripts)
		n, hold := len(r.calls), r.hold
		r.mu.Unlock()
		if hold != nil && !noTranscripts {
			<-hold
		}
		return monitor.Snapshot{TakenAt: time.Unix(int64(n), 0).UTC(), Profiles: []monitor.Slice{}, Chromes: []monitor.Chrome{},
			Sessions: []monitor.Session{{Session: sessions.Session{Profile: "work", ID: "one", Label: "reading", PID: n, State: sessions.Running}, OwnScope: true}}}
	}
	colours := func(monitor.Snapshot) map[string]colour.Colour {
		return map[string]colour.Colour{"w@example.com": {Light: "#111111", Dark: "#eeeeee", Xterm: 9}}
	}
	go func() { r.exit <- report(f.d, read, colours); outW.Close() }()
	return r
}

// line is the next line the reporter writes.
func (r *reporter) line() map[string]any {
	r.t.Helper()
	select {
	case s, ok := <-r.lines:
		if !ok {
			r.t.Fatal("the reporter ended")
		}
		var v map[string]any
		if err := json.Unmarshal([]byte(s), &v); err != nil {
			r.t.Fatalf("the reporter wrote %q: %v", s, err)
		}
		return v
	case <-time.After(5 * time.Second):
		r.t.Fatal("the reporter wrote nothing")
		return nil
	}
}

// silent checks that the reporter writes nothing more for now.
func (r *reporter) silent() {
	r.t.Helper()
	select {
	case s, ok := <-r.lines:
		if ok {
			r.t.Fatalf("the reporter wrote a line nobody asked for: %.100s", s)
		}
	case <-time.After(100 * time.Millisecond):
	}
}

func (r *reporter) say(s string) { io.WriteString(r.in, s) }

// A reporter says hello, then answers each read with a reading: the first
// twice, at once without the transcripts and then with them.
func TestReport(t *testing.T) {
	r := newReporter(t)
	hello := r.line()
	if hello["claude_profile_report"] != float64(1) || hello["version"] != Version || hello["host"] != "testhost" || len(hello) != 3 {
		t.Errorf("the hello: %v", hello)
	}
	r.silent()
	r.say("read\n")
	first, second := r.line(), r.line()
	if first["full"] != false || second["full"] != true {
		t.Errorf("the first read's answers: full %v then %v", first["full"], second["full"])
	}
	for _, line := range []map[string]any{first, second} {
		reading := line["reading"].(map[string]any)
		s := reading["sessions"].([]any)[0].(map[string]any)
		if s["label"] != "reading" || s["own_scope"] != true || reading["taken_at"] == nil {
			t.Errorf("a reading: %v", reading)
		}
		if c := line["colours"].(map[string]any)["w@example.com"].(map[string]any); c["light"] != "#111111" || c["dark"] != "#eeeeee" || c["xterm"] != float64(9) {
			t.Errorf("the colours: %v", line["colours"])
		}
	}
	r.silent()
	r.say("read\n")
	if third := r.line(); third["full"] != true {
		t.Errorf("a later reading: %v", third["full"])
	}
	// What is not read is passed over: a later version may say more.
	r.say("nonsense\n\nread please\n")
	r.silent()
	r.say("read\n")
	r.line()
	r.silent()
	r.mu.Lock()
	calls := append([]bool{}, r.calls...)
	r.mu.Unlock()
	if len(calls) != 4 || !calls[0] || calls[1] || calls[2] || calls[3] {
		t.Errorf("the readings made (true is without transcripts): %v", calls)
	}
	// The viewer has gone: so does the reporter.
	r.in.Close()
	select {
	case code := <-r.exit:
		if code != exitOK {
			t.Errorf("exit %d", code)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the reporter did not end with its input")
	}
}

// Readings asked for while one is being made are not queued up: one more
// is made, not as many as were asked for.
func TestReportDoesNotQueue(t *testing.T) {
	r := newReporter(t)
	r.hold = make(chan struct{})
	r.line()
	r.say("read\n")
	if first := r.line(); first["full"] != false {
		t.Fatalf("the first: %v", first["full"])
	}
	// The full reading is being made.
	r.say("read\nread\nread\n")
	r.silent()
	close(r.hold)
	r.line()
	r.line()
	r.silent()
	r.mu.Lock()
	n := len(r.calls)
	r.mu.Unlock()
	if n != 3 {
		t.Errorf("%d readings were made for one read and three more while it was made, want 3", n)
	}
	// A read still waiting when the input ends is answered before it ends.
	r.say("read\n")
	r.in.Close()
	r.line()
	if code := <-r.exit; code != exitOK {
		t.Errorf("exit %d", code)
	}
}

type brokenWriter struct{}

func (brokenWriter) Write([]byte) (int, error) { return 0, errors.New("broken pipe") }

// The command: this machine's reading, for whoever runs it over ssh.
func TestGlobalMonitorReportCommand(t *testing.T) {
	f := monitorWorld(t)
	f.d.Stdin = strings.NewReader("read\n")
	if code := f.run("claude-profile", "global-monitor", "--report"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	lines := strings.Split(strings.TrimRight(f.out.String(), "\n"), "\n")
	if len(lines) != 3 {
		t.Fatalf("%d lines:\n%s", len(lines), f.out)
	}
	var hello monitor.Hello
	if err := json.Unmarshal([]byte(lines[0]), &hello); err != nil || hello.Protocol != monitor.ReportProtocol || hello.Host != "testhost" || hello.Version != Version {
		t.Errorf("the hello %q: %v", lines[0], err)
	}
	var first, second monitor.Reading
	if err := json.Unmarshal([]byte(lines[1]), &first); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(lines[2]), &second); err != nil {
		t.Fatal(err)
	}
	if first.Full || !second.Full || len(second.Reading.Sessions) != 1 {
		t.Fatalf("the readings: %+v\n%+v", first, second)
	}
	s := second.Reading.Sessions[0]
	if s.Label != "running-one" || !s.OwnScope || s.Account != "b@example.com" || s.Model != "claude-opus-5-5" {
		t.Errorf("the session: %+v", s)
	}
	if first.Reading.Sessions[0].Model != "" {
		t.Error("the first reading has what the transcripts say")
	}
	if _, ok := second.Colours["b@example.com"]; !ok {
		t.Errorf("the colours: %v", second.Colours)
	}
	if f.errb.Len() != 0 {
		t.Errorf("stderr: %q", f.errb)
	}
	// Standard output that cannot be written to ends it, as a failure.
	f.d.Stdin, f.d.Stdout = strings.NewReader("read\n"), brokenWriter{}
	if code := RunMultiCall("claude-profile", []string{"global-monitor", "--report"}, f.d); code != exitFail {
		t.Errorf("with nowhere to write: exit %d", code)
	}
	f.d.Stdout = f.out
	for _, args := range [][]string{{"global-monitor", "--report", "--once"}, {"global-monitor", "--report", "big"}, {"global-monitor", "--report", "--no-local"},
		{"global-monitor", "--report", "--timeout", "1s"}} {
		f.d.Stdin = strings.NewReader("")
		if code := f.run("claude-profile", args...); code != exitUsage || !strings.Contains(f.errb.String(), "--report") {
			t.Errorf("%v: exit %d, stderr %q", args, code, f.errb)
		}
	}
}
