package cli

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mithro/go-claude-profile/internal/monitor"
	"github.com/mithro/go-claude-profile/internal/monitor/page"
	"github.com/mithro/go-claude-profile/internal/sessions"
)

const testToken = "0123456789abcdef0123456789abcdef"

// served is a server over readings that are counted, with a clock the
// test moves and a full reading that is made when the test says.
type served struct {
	*monitorServer
	mu      sync.Mutex
	now     time.Time
	reads   []bool // each reading's noTranscripts
	pending []func()
}

func newServed(t *testing.T) *served {
	s := &served{now: time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)}
	s.monitorServer = &monitorServer{token: testToken, period: 5 * time.Second,
		now: func() time.Time { s.mu.Lock(); defer s.mu.Unlock(); return s.now },
		read: func(noTranscripts bool) monitor.Snapshot {
			s.mu.Lock()
			defer s.mu.Unlock()
			s.reads = append(s.reads, noTranscripts)
			return monitor.Snapshot{TakenAt: s.now, Profiles: []monitor.Slice{{Profile: "work", Account: "w@example.com", Present: true, Sessions: 1}},
				Sessions: []monitor.Session{{Session: sessions.Session{Profile: "work", ID: "one", Label: "reading-" + string(rune('0'+len(s.reads))), Status: "busy", State: sessions.Running}}}}
		},
		page: func(snap monitor.Snapshot, full bool) page.Page {
			return page.Page{Rows: monitor.Rows(snap), Order: monitor.ColumnIDs(), Title: snap.Title(), Totals: snap.Totals(), TakenAt: snap.TakenAt, Full: full, Served: true, Period: 5 * time.Second}
		},
		spawn: func(f func()) { s.mu.Lock(); defer s.mu.Unlock(); s.pending = append(s.pending, f) },
	}
	return s
}

func (s *served) later(d time.Duration) { s.mu.Lock(); s.now = s.now.Add(d); s.mu.Unlock() }

// background runs what the server started in the background.
func (s *served) background() {
	s.mu.Lock()
	run := s.pending
	s.pending = nil
	s.mu.Unlock()
	for _, f := range run {
		f()
	}
}

func (s *served) do(method, host, path string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "http://"+host+path, nil)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	return w
}

func (s *served) get(path string) *httptest.ResponseRecorder {
	return s.do("GET", "127.0.0.1:4000", path)
}

// Without the token there is nothing: not the page, and no word of why.
func TestServeNeedsTheToken(t *testing.T) {
	s := newServed(t)
	for _, path := range []string{"/", "/table", "/favicon.ico", "/" + testToken[:31] + "/", "/" + testToken + "0/", "/x" + testToken + "/", "/" + strings.ToUpper(testToken) + "x/",
		"//" + testToken + "/", "/" + testToken + "/other", "/" + testToken + "/table/x"} {
		if w := s.get(path); w.Code != http.StatusNotFound || w.Body.Len() != 0 {
			t.Errorf("%s: %d with %q", path, w.Code, w.Body)
		}
	}
	if len(s.reads) != 0 {
		t.Errorf("a refused request made %d readings", len(s.reads))
	}
	if w := s.get("/" + testToken + "/"); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "<!DOCTYPE html>") || !strings.Contains(w.Body.String(), "reading-1") {
		t.Errorf("with the token: %d\n%.300s", w.Code, w.Body)
	}
	if w := s.get("/" + testToken + "/table"); w.Code != http.StatusOK || !strings.HasPrefix(w.Body.String(), `<div id="reading"`) {
		t.Errorf("the table: %d\n%.300s", w.Code, w.Body)
	}
	if w := s.get("/" + testToken); w.Code != http.StatusMovedPermanently || w.Header().Get("Location") != testToken+"/" {
		t.Errorf("without the last slash: %d to %q", w.Code, w.Header().Get("Location"))
	}
}

// A request that names another machine is a web page's, made through the
// browser (DNS rebinding): refused whatever its path. One through an ssh
// tunnel names loopback with the tunnel's port, and is answered.
func TestServeHost(t *testing.T) {
	s := newServed(t)
	for host, want := range map[string]int{"evil.example": 403, "evil.example:4000": 403, "127.0.0.1.evil.example:4000": 403, "192.168.1.5:4000": 403, "localhost.evil.example": 403,
		"localhost:8080": 200, "LOCALHOST:8080": 200, "localhost": 200, "127.0.0.1:9": 200, "127.0.0.1": 200, "127.8.9.1:80": 200, "[::1]:9": 200, "[::1]": 200} {
		if w := s.do("GET", host, "/"+testToken+"/"); w.Code != want {
			t.Errorf("Host %s: %d, want %d", host, w.Code, want)
		}
	}
	r := httptest.NewRequest("GET", "http://127.0.0.1/"+testToken+"/", nil)
	r.Host = ""
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	if w.Code != http.StatusForbidden {
		t.Errorf("no Host: %d", w.Code)
	}
}

// The page is read, never written to.
func TestServeMethods(t *testing.T) {
	s := newServed(t)
	for _, method := range []string{"POST", "PUT", "DELETE", "PATCH", "OPTIONS"} {
		if w := s.do(method, "127.0.0.1:4000", "/"+testToken+"/"); w.Code != http.StatusMethodNotAllowed || w.Header().Get("Allow") != "GET, HEAD" {
			t.Errorf("%s: %d, Allow %q", method, w.Code, w.Header().Get("Allow"))
		}
	}
	if w := s.do("HEAD", "127.0.0.1:4000", "/"+testToken+"/"); w.Code != http.StatusOK {
		t.Errorf("HEAD: %d", w.Code)
	}
}

// Every answer, a refusal too, says not to keep it, not to say where it
// came from, and to load nothing from anywhere else.
func TestServeHeaders(t *testing.T) {
	s := newServed(t)
	for name, w := range map[string]*httptest.ResponseRecorder{
		"page": s.get("/" + testToken + "/"), "table": s.get("/" + testToken + "/table"), "404": s.get("/nope"),
		"403": s.do("GET", "evil.example", "/"+testToken+"/"), "405": s.do("POST", "127.0.0.1:1", "/"+testToken+"/"), "redirect": s.get("/" + testToken)} {
		for key, want := range map[string]string{"Cache-Control": "no-store", "Referrer-Policy": "no-referrer", "X-Content-Type-Options": "nosniff", "X-Frame-Options": "DENY",
			"Content-Security-Policy": "default-src 'none'; style-src 'unsafe-inline'; script-src 'unsafe-inline'; connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"} {
			if got := w.Header().Get(key); got != want {
				t.Errorf("%s: %s is %q", name, key, got)
			}
		}
	}
	if ct := s.get("/" + testToken + "/").Header().Get("Content-Type"); ct != "text/html; charset=utf-8" {
		t.Errorf("the page's type is %q", ct)
	}
}

// What the page fetches again is, byte for byte, that part of the page.
func TestServeTableIsThePagesPart(t *testing.T) {
	s := newServed(t)
	whole := s.get("/" + testToken + "/").Body.String()
	part := s.get("/" + testToken + "/table").Body.String()
	if part == "" || !strings.Contains(whole, part) {
		t.Errorf("the page does not hold its table as fetched:\n%.200s", part)
	}
}

// Each answer has the server's own time beside the reading's: the page
// works the reading's age out from the two, on one clock.
func TestServeAnswersWithTheServersTime(t *testing.T) {
	s := newServed(t)
	s.get("/" + testToken + "/")
	s.background()
	s.later(3 * time.Second)
	want := `<div id="reading" data-taken="2026-12-25T12:00:00Z" data-now="2026-12-25T12:00:03Z" `
	if part := s.get("/" + testToken + "/table").Body.String(); !strings.HasPrefix(part, want) {
		t.Errorf("the table starts %.120q, want %q", part, want)
	}
	if whole := s.get("/" + testToken + "/").Body.String(); !strings.Contains(whole, want) {
		t.Errorf("the page has no %q", want)
	}
}

// The first answer does not wait for the transcripts: it is of a reading
// made without them, says so, and the full reading is made behind it.
func TestServeFirstAnswerDoesNotWait(t *testing.T) {
	s := newServed(t)
	w := s.get("/" + testToken + "/")
	if len(s.reads) != 1 || !s.reads[0] {
		t.Fatalf("the readings before the first answer (true is without transcripts): %v", s.reads)
	}
	if !strings.Contains(w.Body.String(), "reading transcripts") {
		t.Error("the first page does not say the transcripts are being read")
	}
	// Until the full one is there, the first is what there is.
	if w := s.get("/" + testToken + "/table"); len(s.reads) != 1 || !strings.Contains(w.Body.String(), "reading transcripts") {
		t.Errorf("before the full reading: %v", s.reads)
	}
	s.background()
	if len(s.reads) != 2 || s.reads[1] {
		t.Fatalf("the reading made behind it: %v", s.reads)
	}
	if w := s.get("/" + testToken + "/table"); strings.Contains(w.Body.String(), "reading transcripts") || !strings.Contains(w.Body.String(), "reading-2") {
		t.Errorf("after the full reading:\n%.400s", w.Body)
	}
}

// A reading is made when someone asks and the last one is a period old:
// two tabs share one, and nobody looking means none.
func TestServeReadsOncePerPeriod(t *testing.T) {
	s := newServed(t)
	s.get("/" + testToken + "/")
	s.background()
	if len(s.reads) != 2 {
		t.Fatalf("readings: %v", s.reads)
	}
	s.later(4 * time.Second)
	s.get("/" + testToken + "/table")
	s.get("/" + testToken + "/")
	if len(s.reads) != 2 {
		t.Errorf("within the period, readings: %v", s.reads)
	}
	s.later(time.Second)
	w := s.get("/" + testToken + "/table")
	s.get("/" + testToken + "/table")
	if len(s.reads) != 3 || s.reads[2] || !strings.Contains(w.Body.String(), "reading-3") {
		t.Errorf("a period later, readings: %v\n%.300s", s.reads, w.Body)
	}
	// Nobody asks for an hour: nothing is read.
	s.later(time.Hour)
	s.background()
	if len(s.reads) != 3 {
		t.Errorf("with nobody asking, readings: %v", s.reads)
	}
	s.get("/" + testToken + "/table")
	if len(s.reads) != 4 {
		t.Errorf("asked again, readings: %v", s.reads)
	}
}

// A page that asks every period gets a new reading every time, though a
// reading takes a while to make and the page's timer is a little early
// now and then: the period is counted from when a reading was begun, and
// a tenth of it is given to the timer.
func TestServeReadsEveryPeriodThoughAReadingTakesTime(t *testing.T) {
	s := newServed(t)
	read := s.read
	s.read = func(noTranscripts bool) monitor.Snapshot {
		snap := read(noTranscripts)
		s.later(time.Second)
		return snap
	}
	s.get("/" + testToken + "/")
	s.background()
	if len(s.reads) != 2 {
		t.Fatalf("readings: %v", s.reads)
	}
	// Each reading took a second, so it was begun a second ago. The
	// page asks 5 s after it asked last, then 4.9 s after that, then
	// 5 s again.
	for i, wait := range []time.Duration{5 * time.Second, 4900 * time.Millisecond, 5 * time.Second, 5 * time.Second} {
		s.later(wait - time.Second)
		before := len(s.reads)
		s.get("/" + testToken + "/table")
		if len(s.reads) != before+1 {
			t.Fatalf("fetch %d, %v after the reading before it was begun: %d readings more", i+1, wait, len(s.reads)-before)
		}
	}
	// And one that asks 4 s after a reading was begun gets no new one.
	s.later(3 * time.Second)
	before := len(s.reads)
	s.get("/" + testToken + "/table")
	if len(s.reads) != before {
		t.Errorf("4 s after a reading was begun: %d readings more", len(s.reads)-before)
	}
}

// A reading that panics fails the request that asked for it, and nothing
// more: the next request makes a reading.
func TestServeGoesOnAfterAReadingPanics(t *testing.T) {
	s := newServed(t)
	read := s.read
	panics := true
	s.read = func(noTranscripts bool) monitor.Snapshot {
		if panics {
			panic("a reading panicked")
		}
		return read(noTranscripts)
	}
	get := func() (code int, panicked bool) {
		defer func() { panicked = recover() != nil }()
		return s.get("/" + testToken + "/table").Code, false
	}
	// The first reading of all.
	if _, panicked := get(); !panicked {
		t.Fatal("the reading did not panic")
	}
	panics = false
	done := make(chan int, 1)
	go func() { code, _ := get(); done <- code }()
	select {
	case code := <-done:
		if code != http.StatusOK {
			t.Fatalf("after a panic in the first reading: %d", code)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("after a panic in the first reading, a request hangs")
	}
	s.background()
	// A later one, made for a request.
	s.later(5 * time.Second)
	panics = true
	if _, panicked := get(); !panicked {
		t.Fatal("the later reading did not panic")
	}
	panics = false
	before := len(s.reads)
	if code, _ := get(); code != http.StatusOK || len(s.reads) != before+1 {
		t.Errorf("after a panic in a later reading: %d, %d readings more", code, len(s.reads)-before)
	}
	// And one made in the background.
	s2 := newServed(t)
	read2 := s2.read
	s2.read = func(noTranscripts bool) monitor.Snapshot {
		if !noTranscripts && panics {
			panic("a reading panicked")
		}
		return read2(noTranscripts)
	}
	panics = true
	s2.get("/" + testToken + "/")
	// What the server started is run as the server runs it, in a
	// goroutine of its own, where a panic nobody catches ends the
	// process: so it must not come out of it.
	func() {
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("the background reading's panic came out of what the server started: %v", r)
			}
		}()
		s2.background()
	}()
	panics = false
	s2.later(5 * time.Second)
	before = len(s2.reads)
	if w := s2.get("/" + testToken + "/table"); w.Code != http.StatusOK || len(s2.reads) != before+1 {
		t.Errorf("after a panic in the background reading: %d, %d readings more", w.Code, len(s2.reads)-before)
	}
}

// What is listened on is loopback whatever the name it was asked for by
// resolved to.
func TestLoopbackAddr(t *testing.T) {
	for addr, want := range map[string]bool{"127.0.0.1:80": true, "127.9.9.9:1": true, "[::1]:80": true, "192.168.1.2:80": false, "0.0.0.0:80": false, "[::]:80": false, "10.0.0.1:1": false} {
		tcp, err := net.ResolveTCPAddr("tcp", addr)
		if err != nil {
			t.Fatal(err)
		}
		if got := loopbackAddr(tcp); got != want {
			t.Errorf("%s: %v, want %v", addr, got, want)
		}
	}
	if loopbackAddr(&net.UnixAddr{Name: "/x", Net: "unix"}) {
		t.Error("a Unix socket's address counts as loopback TCP")
	}
}

// Only loopback is listened on: from another machine the page is reached
// through ssh -L.
func TestLoopbackListen(t *testing.T) {
	for _, addr := range []string{"0.0.0.0:0", "192.168.1.2:80", ":8080", "[::]:80", "example.com:80", "127.0.0.1", "8080", ""} {
		err := loopbackListen(addr)
		if err == nil || !strings.Contains(err.Error(), "ssh -L") {
			t.Errorf("%q: %v", addr, err)
		}
	}
	for _, addr := range []string{"127.0.0.1:0", "localhost:0", "[::1]:0", "127.0.0.1:8377"} {
		if err := loopbackListen(addr); err != nil {
			t.Errorf("%q: %v", addr, err)
		}
	}
}

func TestNewToken(t *testing.T) {
	a, err := newToken()
	b, _ := newToken()
	if err != nil || len(a) != 32 || a == b || strings.Trim(a, "0123456789abcdef") != "" {
		t.Errorf("tokens %q and %q: %v", a, b, err)
	}
}

// serving runs monitor --serve until it serves, hands the address it
// printed to with, and ends it.
func serving(t *testing.T, f *fixture, with func(url string), args ...string) int {
	t.Helper()
	return servingCommand(t, f, "monitor", with, args...)
}

// servingCommand is serving, of monitor or of global-monitor.
func servingCommand(t *testing.T, f *fixture, command string, with func(url string), args ...string) int {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	oldCtx, oldServing, oldWait := monitorServeContext, monitorServing, openWait
	monitorServeContext = func() (context.Context, context.CancelFunc) { return ctx, cancel }
	monitorServing = func(url string) { with(url); cancel() }
	openWait = 2 * time.Second
	t.Cleanup(func() { monitorServeContext, monitorServing, openWait = oldCtx, oldServing, oldWait; cancel() })
	return f.run("claude-profile", append([]string{command, "--serve"}, args...)...)
}

// monitor --serve prints the page's address, with its token, and gives
// the browser a file of its own that leads there: the token is on no
// command line. The file is gone when the server ends.
func TestMonitorServeOpensAFileNotTheURL(t *testing.T) {
	f := monitorWorld(t)
	// Named for the process: two servers do not share one.
	open := filepath.Join(f.home, ".local", "state", "claude-profile", "monitor-open-"+strconv.Itoa(os.Getpid())+".html")
	var url, body, table, link string
	var mode os.FileMode
	code := serving(t, f, func(u string) {
		url = u
		get := func(u string) string {
			resp, err := http.Get(u)
			if err != nil {
				t.Errorf("GET: %v", err)
				return ""
			}
			defer resp.Body.Close()
			data, _ := io.ReadAll(resp.Body)
			return string(data)
		}
		// The first answer is of a reading without the transcripts; the
		// one with them, and so with the session's name, follows.
		first := get(u)
		if !strings.Contains(first, "reading transcripts") {
			t.Errorf("the first page does not say the transcripts are being read")
		}
		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
			if table = get(u + "table"); !strings.Contains(table, "reading transcripts") {
				break
			}
		}
		body = get(u)
		if fi, err := os.Stat(open); err == nil {
			mode = fi.Mode().Perm()
		}
		data, _ := os.ReadFile(open)
		link = string(data)
	})
	if code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	if !strings.HasPrefix(url, "http://127.0.0.1:") || !strings.HasSuffix(url, "/") || f.out.String() != url+"\n" {
		t.Fatalf("the address is %q, stdout %q", url, f.out)
	}
	token := strings.Split(strings.TrimPrefix(url, "http://"), "/")[1]
	if len(token) != 32 {
		t.Fatalf("the token in %q", url)
	}
	for _, want := range []string{"running-one", "b@example.com", `fetch("table"`} {
		if !strings.Contains(body, want) {
			t.Errorf("the page has no %q", want)
		}
	}
	if !strings.HasPrefix(table, `<div id="reading"`) {
		t.Errorf("the table: %.200s", table)
	}
	if got := opened(f); len(got) != 1 || got[0] != open {
		t.Errorf("xdg-open was run on %q, want %q", got, open)
	}
	f.runMu.Lock()
	for _, argv := range f.runs {
		if strings.Contains(strings.Join(argv, " "), token) {
			t.Errorf("the token is on a command line: %q", argv)
		}
	}
	f.runMu.Unlock()
	if mode != 0o600 || !strings.Contains(link, url) {
		t.Errorf("the file the browser is given: mode %v, %q", mode, link)
	}
	if _, err := os.Stat(open); !os.IsNotExist(err) {
		t.Errorf("the file is still there when the server has ended: %v", err)
	}
	if strings.Contains(f.errb.String(), token) {
		t.Errorf("the token is on stderr: %q", f.errb)
	}
}

// A server that was killed left its file: the next one to write its own
// removes those whose process no longer runs, and nothing else.
func TestMonitorServeRemovesDeadServersFiles(t *testing.T) {
	f := monitorWorld(t)
	dir := filepath.Join(f.home, ".local", "state", "claude-profile")
	f.process(700, 1, "1", "claude-profile monitor --serve")
	keep := []string{"monitor-open-700.html", "monitor-open-.html", "monitor-open-12x.html", "monitor-open-701.html.bak",
		"xmonitor-open-701.html", "monitor-open--701.html", "monitor-open-+701.html", "monitor.html", "monitor.json"}
	gone := []string{"monitor-open-701.html", "monitor-open-99999999.html"}
	for _, name := range append(append([]string{}, keep...), gone...) {
		f.write(filepath.Join(dir, name), "old\n", 0o600)
	}
	// A directory of that name is not a server's file.
	if err := os.MkdirAll(filepath.Join(dir, "monitor-open-702.html", "inside"), 0o700); err != nil {
		t.Fatal(err)
	}
	if code := serving(t, f, func(string) {}); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	for _, name := range gone {
		if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
			t.Errorf("%s, of a process that does not run, is still there: %v", name, err)
		}
	}
	for _, name := range append(keep, "monitor-open-702.html/inside") {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Errorf("%s was removed: %v", name, err)
		}
	}
}

// With --no-open it writes no file of its own, and removes none.
func TestMonitorServeNoOpenRemovesNothing(t *testing.T) {
	f := monitorWorld(t)
	old := filepath.Join(f.home, ".local", "state", "claude-profile", "monitor-open-701.html")
	f.write(old, "old\n", 0o600)
	if code := serving(t, f, func(string) {}, "--no-open"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	if _, err := os.Stat(old); err != nil {
		t.Errorf("--no-open removed another server's file: %v", err)
	}
}

func TestMonitorServeNoOpen(t *testing.T) {
	f := monitorWorld(t)
	if code := serving(t, f, func(string) {}, "--no-open"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	if got := opened(f); len(got) != 0 {
		t.Errorf("xdg-open was run on %q", got)
	}
	if names, err := os.ReadDir(filepath.Join(f.home, ".local", "state", "claude-profile")); err == nil && len(names) != 0 {
		t.Errorf("--no-open left %d files", len(names))
	}
}

func TestMonitorServeUsage(t *testing.T) {
	f := monitorWorld(t)
	called := false
	if code := serving(t, f, func(string) { called = true }, "--listen", "0.0.0.0:0"); code != exitUsage || !strings.Contains(f.errb.String(), "ssh -L") || called {
		t.Errorf("listening on every interface: exit %d, served %v, stderr %q", code, called, f.errb)
	}
	// A port in use is an error that says which.
	busy := httptest.NewServer(http.NotFoundHandler())
	defer busy.Close()
	addr := strings.TrimPrefix(busy.URL, "http://")
	if code := serving(t, f, func(string) { called = true }, "--listen", addr); code != exitFail || !strings.Contains(f.errb.String(), addr) || called {
		t.Errorf("a port in use: exit %d, served %v, stderr %q", code, called, f.errb)
	}
}
