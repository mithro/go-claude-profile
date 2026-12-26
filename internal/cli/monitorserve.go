package cli

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"html/template"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/mithro/go-claude-profile/internal/monitor"
	"github.com/mithro/go-claude-profile/internal/monitor/page"
	"github.com/mithro/go-claude-profile/internal/usage"
)

// monitorServer answers the monitor's page, and the part of it that a
// reading changes, to whoever has the token. It answers GET only: the
// page shows, and does nothing to a session.
//
// A reading is made when one is asked for and the last was begun a
// period ago (see reading),
// so a page nobody looks at costs nothing: the page asks only while it is
// visible. The first is made without the transcripts and answered at
// once; the full one is made behind it.
type monitorServer struct {
	token  string
	period time.Duration
	now    func() time.Time
	// read makes a reading. It is never called twice at once: a
	// monitor.Monitor keeps what one reading needs from the one before.
	read func(noTranscripts bool) monitor.Snapshot
	page func(snap monitor.Snapshot, full bool) page.Page
	// spawn runs f in the background; nil is a goroutine. Tests run it
	// when they choose.
	spawn func(f func())

	mu   sync.Mutex
	have bool // there is a reading
	snap monitor.Snapshot
	full bool      // it was made with the transcripts
	at   time.Time // when the last full one was begun
	busy bool      // a full one is being made
}

// monitorHeaders are on every answer, a refusal too: keep nothing, say
// nothing of where a link was followed from (the address holds the
// token), and load nothing but the page's own inline style and script
// and its own table.
var monitorHeaders = map[string]string{
	"Cache-Control":           "no-store",
	"Referrer-Policy":         "no-referrer",
	"X-Content-Type-Options":  "nosniff",
	"X-Frame-Options":         "DENY",
	"Content-Security-Policy": "default-src 'none'; style-src 'unsafe-inline'; script-src 'unsafe-inline'; connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'",
}

// loopbackHost reports whether hostport, with a port or without, names
// this machine's loopback: localhost, an address in 127.0.0.0/8 or ::1.
func loopbackHost(hostport string) bool {
	host := hostport
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		host = h
	} else {
		host = strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// loopbackListen refuses an address to listen on that is not loopback
// with a port: the page is for this machine, and for another through ssh.
func loopbackListen(addr string) error {
	if host, _, err := net.SplitHostPort(addr); err != nil || !loopbackHost(host) {
		return usage.Errorf("--listen %q is not a loopback address with a port (127.0.0.1:PORT, [::1]:PORT or localhost:PORT; port 0 for a free one): "+
			"the page is served to this machine only, and reached from another through ssh -L", addr)
	}
	return nil
}

// newToken is 128 random bits, as 32 hexadecimal digits.
func newToken() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func (s *monitorServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	for key, value := range monitorHeaders {
		w.Header().Set(key, value)
	}
	// The order matters: who names another machine learns nothing, not
	// even whether a path is the right one.
	if !loopbackHost(r.Host) {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	rest, _ := strings.CutPrefix(r.URL.Path, "/")
	first, rest, slash := strings.Cut(rest, "/")
	if subtle.ConstantTimeCompare([]byte(first), []byte(s.token)) != 1 {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	render := page.Render
	switch {
	case !slash:
		// Relative, so that it holds through a tunnel on another port.
		w.Header().Set("Location", s.token+"/")
		w.WriteHeader(http.StatusMovedPermanently)
		return
	case rest == "":
	case rest == "table":
		render = page.RenderTable
	default:
		w.WriteHeader(http.StatusNotFound)
		return
	}
	snap, full := s.reading()
	p := s.page(snap, full)
	// This machine's clock, as the reading's time is: the page takes
	// the reading's age from the two, and not from its browser's.
	p.Now = s.now()
	var b bytes.Buffer
	if err := render(&b, p); err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Write(b.Bytes())
}

// reading is the reading to show now, and whether it has the
// transcripts: a new one when the last was begun a period ago and none
// is being made, else the last. The period is counted from when a
// reading was begun, not from when it was done, and is a tenth short: a
// page asks once a period, on a timer that is a little early now and
// then, and would otherwise be given every second reading twice. A
// reading that panics takes its request with it, or nothing when it was
// made in the background, and leaves the server as it was: the next
// request makes one.
func (s *monitorServer) reading() (monitor.Snapshot, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case !s.have:
		// Under the lock: it takes no time, and until it is made there
		// is nothing to give anyone else.
		s.snap, s.full, s.have, s.busy = s.read(true), false, true, true
		spawn := s.spawn
		if spawn == nil {
			spawn = func(f func()) { go f() }
		}
		spawn(func() {
			// In a goroutine of its own, a panic nobody catches
			// would end the server.
			defer func() { recover() }()
			s.fill()
		})
	case !s.busy && s.now().Sub(s.at) >= s.period-s.period/10:
		s.busy = true
		s.mu.Unlock()
		// Locked again whatever fill does: the deferred Unlock needs it.
		func() {
			defer s.mu.Lock()
			s.fill()
		}()
	}
	return s.snap, s.full
}

// fill makes a full reading; busy was set by whoever calls it, and is
// cleared however the reading ends.
func (s *monitorServer) fill() {
	done := false
	defer func() {
		if !done {
			s.mu.Lock()
			s.busy = false
			s.mu.Unlock()
		}
	}()
	begun := s.now()
	snap := s.read(false)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.snap, s.full, s.at, s.busy, done = snap, true, begun, false, true
}

// loopbackAddr reports whether a is a TCP address on loopback.
func loopbackAddr(a net.Addr) bool {
	tcp, ok := a.(*net.TCPAddr)
	return ok && tcp.IP.IsLoopback()
}

// monitorServeContext is done when the server is to end: SIGINT or
// SIGTERM. monitorServing is told the address once it is served. Tests
// replace both.
var (
	monitorServeContext = func() (context.Context, context.CancelFunc) {
		return signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	}
	monitorServing = func(url string) {}
)

// openPage sends a browser on to the served page. The browser is given
// this file and not the address, whose token would be on its command
// line for every user of the machine to read.
var openPage = template.Must(template.New("open").Parse(`<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="referrer" content="no-referrer">
<meta http-equiv="refresh" content="0; url={{.}}">
<title>claude-profile monitor</title>
</head>
<body>
<p><a href="{{.}}" rel="noreferrer">claude-profile monitor</a></p>
</body>
</html>
`))

// removeDeadOpenPages removes the files that servers which were killed
// left in dir: the regular files named monitor-open-<pid>.html whose
// process does not run, by procRoot. One whose process runs stays (it
// may be another server's), and so does one that cannot be told.
func removeDeadOpenPages(dir, procRoot string) {
	if procRoot == "" {
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		pid, ok := strings.CutPrefix(e.Name(), "monitor-open-")
		if ok {
			pid, ok = strings.CutSuffix(pid, ".html")
		}
		if !ok || pid == "" || strings.Trim(pid, "0123456789") != "" || !e.Type().IsRegular() {
			continue
		}
		if _, err := os.Stat(filepath.Join(procRoot, pid)); os.IsNotExist(err) {
			os.Remove(filepath.Join(dir, e.Name()))
		}
	}
}

// monitorServe is monitor --serve: the page on a loopback address, behind
// a token that is new each time, until SIGINT or SIGTERM.
func monitorServe(d Deps, w *world, read func(noTranscripts bool) monitor.Snapshot, statePath, listen string, noOpen bool) int {
	return servePage(d, statePath, listen, noOpen, read, func(snap monitor.Snapshot, full bool) page.Page {
		// The columns as the screen was last left with them, which may
		// be since the server started.
		return monitorPage(w, snap, shownColumns(loadMonitorColumns(statePath)), full)
	})
}

// servePage serves the page that pageOf makes of each reading read makes:
// monitor's of this machine, or global-monitor's of several.
func servePage(d Deps, statePath, listen string, noOpen bool, read func(noTranscripts bool) monitor.Snapshot, pageOf func(snap monitor.Snapshot, full bool) page.Page) int {
	if err := loopbackListen(listen); err != nil {
		return fail(d, err)
	}
	token, err := newToken()
	if err != nil {
		return fail(d, err)
	}
	ln, err := net.Listen("tcp", listen)
	if err != nil {
		return fail(d, fmt.Errorf("cannot listen on %s: %w", listen, err))
	}
	// The name asked for is loopback; so must be what it resolved to.
	if !loopbackAddr(ln.Addr()) {
		ln.Close()
		return fail(d, fmt.Errorf("%s is not on loopback here (it is %s): not listening", listen, ln.Addr()))
	}
	period := monitorFast
	handler := &monitorServer{token: token, period: period, now: time.Now, read: read,
		page: func(snap monitor.Snapshot, full bool) page.Page {
			p := pageOf(snap, full)
			p.Served, p.Period = true, period
			return p
		}}
	// No error log: a line of it could hold a request's path.
	server := &http.Server{Handler: handler, ReadHeaderTimeout: 10 * time.Second, WriteTimeout: time.Minute, IdleTimeout: 2 * time.Minute,
		ErrorLog: log.New(io.Discard, "", 0)}
	failed := make(chan error, 1)
	go func() { failed <- server.Serve(ln) }()
	ctx, stop := monitorServeContext()
	defer stop()
	defer func() {
		end, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		server.Shutdown(end)
	}()
	url := "http://" + ln.Addr().String() + "/" + token + "/"
	// The one place the token is said.
	fmt.Fprintln(d.Stdout, url)
	if !noOpen {
		// Named for this process: two servers do not share one. Those
		// of servers that were killed, and so never removed theirs,
		// go first.
		removeDeadOpenPages(filepath.Dir(statePath), d.ProcRoot)
		open := filepath.Join(filepath.Dir(statePath), fmt.Sprintf("monitor-open-%d.html", os.Getpid()))
		var b bytes.Buffer
		err := openPage.Execute(&b, url)
		if err == nil {
			err = writePrivate(open, b.Bytes())
		}
		if err == nil {
			defer os.Remove(open)
			err = openInBrowser(d, open)
		}
		if err != nil {
			fmt.Fprintf(d.Stderr, "%s: the page is served but was not opened (%v): open the address above in a browser\n", toolName, err)
		}
	}
	monitorServing(url)
	select {
	case <-ctx.Done():
	case err := <-failed:
		return fail(d, err)
	}
	return exitOK
}
