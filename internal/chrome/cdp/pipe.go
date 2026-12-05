package cdp

import (
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"time"
)

// Wrap prepares argv (Chrome, with --remote-debugging-pipe) to be exec'd
// by the calling process with its DevTools pipe served on socket: it
// starts `self cdp-broker --socket SOCKET` holding the broker's ends of
// two pipes as its fds 3 and 4, waits for the socket, and returns the
// command line to exec in place of argv, which moves Chrome's ends to fds
// 3 and 4 with /bin/bash (dash takes only one-digit descriptors;
// google-chrome is itself a bash script), and the descriptors it leaves open for that
// command (to be closed by a caller that does not exec it).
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
	broker := exec.Command(self, "cdp-broker", "--socket", socket)
	broker.Env = env
	broker.Stdout, broker.Stderr = os.Stderr, os.Stderr
	broker.ExtraFiles = []*os.File{toChrome, fromChrome}
	if err := broker.Start(); err != nil {
		closeAll(in[0], out[1])
		toChrome.Close()
		fromChrome.Close()
		return nil, nil, fmt.Errorf("cannot start the CDP broker: %w", err)
	}
	fromChrome.Close()
	exited := make(chan error, 1)
	go func() { exited <- broker.Wait() }()
	fail := func(err error) ([]string, []int, error) {
		broker.Process.Kill()
		closeAll(in[0], out[1])
		toChrome.Close()
		return nil, nil, err
	}
	// Ready once something answers on the socket: the broker listens.
	for end := time.Now().Add(ready); ; time.Sleep(20 * time.Millisecond) {
		if c, err := net.DialTimeout("unix", socket, time.Second); err == nil {
			c.Close()
			break
		}
		select {
		case err := <-exited:
			return fail(fmt.Errorf("the CDP broker exited: %v", err))
		default:
		}
		if time.Now().After(end) {
			return fail(errors.New("the CDP broker did not make its socket"))
		}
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

// RunBroker is claude-chrome cdp-broker: it serves the pipe on its fds 3
// (to Chrome) and 4 (from Chrome) on socket until Chrome's end closes or
// it is told to stop (SIGTERM, SIGINT, SIGHUP); either way the socket is
// removed.
func RunBroker(socket string, maxConn time.Duration, log func(format string, args ...any)) error {
	for _, fd := range []int{3, 4} {
		var st syscall.Stat_t
		if syscall.Fstat(fd, &st) != nil || st.Mode&syscall.S_IFMT != syscall.S_IFIFO {
			return errors.New("cdp-broker needs the DevTools pipe on fds 3 and 4")
		}
	}
	toChrome, fromChrome := os.NewFile(3, "cdp-to-chrome"), os.NewFile(4, "cdp-from-chrome")
	ln, err := Listen(socket)
	if err != nil {
		return err
	}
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
