package cdp

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
	"time"
)

// Wrap prepares argv (Chrome, with --remote-debugging-pipe) to be exec'd
// by the calling process with its DevTools pipe served on socket: it
// starts `self cdp-broker --socket SOCKET --ready-fd 5` holding the
// broker's ends of two pipes as its fds 3 and 4, waits (up to ready) for
// the broker to write "ready" on its fd 5, which it does once the socket
// listens (anything else there, or the broker exiting first, is an
// error), and returns the command line to exec in place of argv, which
// moves Chrome's ends to fds 3 and 4 with /bin/bash (dash takes only
// one-digit descriptors; google-chrome is itself a bash script), and the
// descriptors it leaves open for that command (to be closed by a caller
// that does not exec it). Neither that command nor the caller keeps the
// readiness pipe.
//
// Chrome also inherits a copy of the broker's end of its input: Chrome
// exits when its input pipe closes, and a broker that dies must not close
// it. The broker still ends with Chrome, when Chrome's output closes.
func Wrap(self, socket string, argv, env []string, ready time.Duration) ([]string, []int, error) {
	var in, out [2]int // in: Chrome reads in[0]; out: Chrome writes out[1]
	if err := syscall.Pipe2(in[:], syscall.O_CLOEXEC); err != nil {
		return nil, nil, err
	}
	if err := syscall.Pipe2(out[:], syscall.O_CLOEXEC); err != nil {
		closeAll(in[0], in[1])
		return nil, nil, err
	}
	toChrome := os.NewFile(uintptr(in[1]), "cdp-to-chrome")
	fromChrome := os.NewFile(uintptr(out[0]), "cdp-from-chrome")
	// The broker says on fd 5 that it listens, or why it cannot.
	readyR, readyW, err := os.Pipe()
	if err != nil {
		closeAll(in[0], out[1])
		toChrome.Close()
		fromChrome.Close()
		return nil, nil, err
	}
	defer readyR.Close()
	broker := exec.Command(self, "cdp-broker", "--socket", socket, "--ready-fd", "5")
	broker.Env = env
	broker.Stdout, broker.Stderr = os.Stderr, os.Stderr
	broker.ExtraFiles = []*os.File{toChrome, fromChrome, readyW}
	err = broker.Start()
	readyW.Close()
	if err != nil {
		closeAll(in[0], out[1])
		toChrome.Close()
		fromChrome.Close()
		return nil, nil, fmt.Errorf("cannot start the CDP broker: %w", err)
	}
	fromChrome.Close()
	go broker.Wait()
	fail := func(err error) ([]string, []int, error) {
		broker.Process.Kill()
		closeAll(in[0], out[1])
		toChrome.Close()
		return nil, nil, err
	}
	readyR.SetReadDeadline(time.Now().Add(ready))
	msg, err := io.ReadAll(io.LimitReader(readyR, 4096))
	switch {
	case string(msg) == ReadyMsg:
	case len(msg) > 0:
		return fail(fmt.Errorf("the CDP broker cannot start: %s", strings.TrimSpace(string(msg))))
	case err != nil:
		return fail(fmt.Errorf("the CDP broker did not get ready: %w", err))
	default:
		return fail(errors.New("the CDP broker exited before it was ready"))
	}
	var fds []int
	for _, fd := range []int{in[0], out[1], in[1]} {
		d, err := dupHigh(fd)
		if err != nil {
			closeAll(fds...)
			return fail(err)
		}
		fds = append(fds, d)
	}
	closeAll(in[0], out[1])
	toChrome.Close()
	script := fmt.Sprintf(`exec 3<&%d 4>&%d %d<&- %d>&-; exec "$0" "$@"`, fds[0], fds[1], fds[0], fds[1])
	return append([]string{"/bin/bash", "-c", script}, argv...), fds, nil
}

// MinFD is the lowest descriptor Wrap and the bus proxy hand down: above
// 3 and 4, which Chrome's pipe takes.
const MinFD = 10

// dupHigh copies fd to a descriptor of at least MinFD that is inherited
// across exec (F_DUPFD sets no close-on-exec).
func dupHigh(fd int) (int, error) {
	r, _, e := syscall.Syscall(syscall.SYS_FCNTL, uintptr(fd), syscall.F_DUPFD, MinFD)
	if e != 0 {
		return -1, e
	}
	return int(r), nil
}

func closeAll(fds ...int) {
	for _, fd := range fds {
		syscall.Close(fd)
	}
}

// ReadyMsg is what the broker writes on its ready descriptor once it
// listens; anything else there is why it cannot.
const ReadyMsg = "ready"

// RunBroker is claude-chrome cdp-broker: it serves the pipe on its fds 3
// (to Chrome) and 4 (from Chrome) on socket until Chrome's end closes or
// it is told to stop (SIGTERM, SIGINT, SIGHUP); either way the socket is
// removed. It writes ReadyMsg on ready (if not nil) once the socket
// listens, or why it cannot, and closes it.
func RunBroker(socket string, maxConn time.Duration, ready *os.File, log func(format string, args ...any)) error {
	say := func(s string) {
		if ready != nil {
			ready.WriteString(s)
			ready.Close()
			ready = nil
		}
	}
	defer say("the broker failed")
	for _, fd := range []int{3, 4} {
		var st syscall.Stat_t
		if syscall.Fstat(fd, &st) != nil || st.Mode&syscall.S_IFMT != syscall.S_IFIFO {
			say("no DevTools pipe on fds 3 and 4")
			return errors.New("cdp-broker needs the DevTools pipe on fds 3 and 4")
		}
	}
	toChrome, fromChrome := os.NewFile(3, "cdp-to-chrome"), os.NewFile(4, "cdp-from-chrome")
	ln, err := Listen(socket)
	if err != nil {
		say(err.Error())
		return err
	}
	say(ReadyMsg)
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP)
	go func() {
		s := <-sig
		log("stopping on %v", s)
		ln.Close() // removes the socket
		os.Exit(0)
	}()
	b := &Broker{ToChrome: toChrome, FromChrome: fromChrome, UID: os.Getuid(), PeerUID: PeerUID, MaxConn: maxConn, Log: log}
	return b.Serve(ln)
}

// ErrUsage is cdp-broker's usage error.
var ErrUsage = errors.New("usage: claude-chrome cdp-broker --socket SOCKET [--ready-fd N, N >= 5] (with the DevTools pipe on fds 3 and 4)")

// BrokerMain is `claude-chrome cdp-broker --socket SOCKET [--ready-fd N]`.
func BrokerMain(args []string, stderr io.Writer) error {
	fs := flag.NewFlagSet("cdp-broker", flag.ContinueOnError)
	fs.SetOutput(stderr)
	socket := fs.String("socket", "", "the socket to serve the DevTools pipe on")
	readyFD := fs.Int("ready-fd", 0, "a pipe (5 or above) to say on that the socket listens (or why not); none if not given")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return err
		}
		return ErrUsage
	}
	// The ready descriptor is written and closed: never stdin, stdout,
	// stderr or the DevTools pipe (3 and 4). Without the flag there is none.
	given := false
	fs.Visit(func(f *flag.Flag) { given = given || f.Name == "ready-fd" })
	if *socket == "" || fs.NArg() != 0 || (given && *readyFD < 5) {
		return ErrUsage
	}
	var ready *os.File
	if given {
		ready = os.NewFile(uintptr(*readyFD), "cdp-ready")
	}
	log := func(format string, a ...any) { fmt.Fprintf(stderr, "claude-chrome cdp-broker: "+format+"\n", a...) }
	return RunBroker(*socket, 10*time.Minute, ready, log)
}
