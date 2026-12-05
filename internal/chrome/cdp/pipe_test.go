package cdp

import (
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestMain lets the test binary stand in for claude-chrome cdp-broker.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "cdp-broker" {
		how := os.Getenv(brokerStandIn)
		switch {
		case how == "hang":
			time.Sleep(time.Hour) // Wrap kills it
		case how == "die":
			syscall.Kill(os.Getpid(), syscall.SIGKILL)
		case strings.HasPrefix(how, "ready-ino:"):
			var st syscall.Stat_t
			if err := syscall.Fstat(5, &st); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			os.WriteFile(strings.TrimPrefix(how, "ready-ino:"), []byte(fmt.Sprint(st.Ino)), 0o600)
		}
		err := BrokerMain(os.Args[2:], os.Stderr)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// TestWrap runs the real broker and a stand-in Chrome that answers each
// message on fd 3 by echoing it on fd 4: the echo carries the request's
// id, so it is the answer.
func TestWrap(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	sock := filepath.Join(shortDir(t), "s")
	argv, fds, err := Wrap(self, sock, []string{"sh", "-c", `exec cat <&3 >&4`, "stand-in-chrome"}, os.Environ(), 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if argv[0] != "/bin/bash" || !strings.Contains(argv[2], "exec 3<&") {
		t.Fatalf("argv %q", argv)
	}
	for _, fd := range fds {
		if fd < MinFD {
			t.Errorf("fd %d below %d", fd, MinFD)
		}
	}
	chrome := exec.Command(argv[0], argv[1:]...)
	chrome.Stderr = os.Stderr
	if err := chrome.Start(); err != nil {
		t.Fatal(err)
	}
	closeAll(fds...) // what exec would have handed over
	defer chrome.Process.Kill()

	c, err := Dial(sock, os.Getuid(), time.Now().Add(5*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Call("Target.getTargets", nil, ""); err != nil {
		t.Fatalf("round trip: %v", err)
	}
	c.Close()

	// The "Chrome" keeps its own copy of its input's write end, so it
	// would outlive a broker that died; when it exits, the broker ends and
	// removes its socket.
	chrome.Process.Kill()
	chrome.Wait()
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if _, err := os.Lstat(sock); errors.Is(err, os.ErrNotExist) {
			break
		}
		if time.Now().After(end) {
			t.Fatal("the broker's socket outlived Chrome")
		}
	}
}

func TestWrapBrokerFails(t *testing.T) {
	sock := filepath.Join(shortDir(t), "s")
	os.WriteFile(sock, nil, 0o600) // not a socket: the broker refuses it
	self, _ := os.Executable()
	// What a child inherits (the test may itself have inherited descriptors
	// that are not close-on-exec, as on CI) must be the same afterwards.
	inherited := func() string {
		out, err := exec.Command("sh", "-c", "ls /proc/self/fd").Output()
		if err != nil {
			t.Fatal(err)
		}
		return string(out)
	}
	before := inherited()
	if _, _, err := Wrap(self, sock, []string{"true"}, os.Environ(), 5*time.Second); err == nil {
		t.Fatal("no error")
	}
	if after := inherited(); after != before {
		t.Errorf("a child inherits %q after Wrap failed, %q before", strings.Fields(after), strings.Fields(before))
	}
}

// A socket something else answers on is not taken for the broker's: the
// broker refuses it and exits, and Wrap fails.
func TestWrapSocketInUse(t *testing.T) {
	sock := filepath.Join(shortDir(t), "s")
	other, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	go func() {
		for {
			c, err := other.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
	self, _ := os.Executable()
	_, _, err = Wrap(self, sock, []string{"true"}, os.Environ(), 5*time.Second)
	if err == nil || !strings.Contains(err.Error(), "in use") {
		t.Fatalf("Wrap: %v", err)
	}
}

// brokerStandIn makes the test binary, as cdp-broker, misbehave as how
// says: "hang" never writes on its ready descriptor; "die" is killed
// before it writes.
const brokerStandIn = "CDP_TEST_BROKER"

func TestWrapBrokerNeverReady(t *testing.T) {
	sock := filepath.Join(shortDir(t), "s")
	self, _ := os.Executable()
	start := time.Now()
	_, _, err := Wrap(self, sock, []string{"true"}, append(os.Environ(), brokerStandIn+"=hang"), 300*time.Millisecond)
	if err == nil || !strings.Contains(err.Error(), "did not get ready") {
		t.Fatalf("Wrap: %v", err)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("Wrap took %v with a 300ms limit", d)
	}
}

func TestWrapBrokerKilled(t *testing.T) {
	sock := filepath.Join(shortDir(t), "s")
	self, _ := os.Executable()
	_, _, err := Wrap(self, sock, []string{"true"}, append(os.Environ(), brokerStandIn+"=die"), 10*time.Second)
	if err == nil || !strings.Contains(err.Error(), "exited before it was ready") {
		t.Fatalf("Wrap: %v", err)
	}
}

// On success neither the caller nor the command Wrap returns holds the
// readiness pipe: the broker's fd 5 (and the caller's read end) are for
// Wrap alone.
func TestWrapHoldsNoReadyPipe(t *testing.T) {
	dir := shortDir(t)
	sock := filepath.Join(dir, "s")
	inoFile := filepath.Join(dir, "ino")
	self, _ := os.Executable()
	argv, fds, err := Wrap(self, sock, []string{"sh", "-c", `ls -l /proc/self/fd/ >"$0"; exec cat <&3 >&4`, filepath.Join(dir, "fds")},
		append(os.Environ(), brokerStandIn+"=ready-ino:"+inoFile), 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	ino, err := os.ReadFile(inoFile)
	if err != nil {
		t.Fatal(err)
	}
	pipe := "pipe:[" + string(ino) + "]"
	if got := fdTargets(t, "/proc/self/fd"); strings.Contains(got, pipe) {
		t.Errorf("the caller still holds the readiness pipe %s: %s", pipe, got)
	}
	chrome := exec.Command(argv[0], argv[1:]...)
	chrome.Stderr = os.Stderr
	if err := chrome.Start(); err != nil {
		t.Fatal(err)
	}
	closeAll(fds...)
	defer func() { chrome.Process.Kill(); chrome.Wait() }()
	var listed []byte
	for end := time.Now().Add(5 * time.Second); len(listed) == 0; time.Sleep(20 * time.Millisecond) {
		listed, _ = os.ReadFile(filepath.Join(dir, "fds"))
		if time.Now().After(end) {
			t.Fatal("the stand-in Chrome did not list its descriptors")
		}
	}
	if strings.Contains(string(listed), pipe) {
		t.Errorf("Chrome inherits the readiness pipe %s:\n%s", pipe, listed)
	}
}

// fdTargets is what each descriptor in dir (a /proc/PID/fd) refers to.
func fdTargets(t *testing.T, dir string) string {
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for _, e := range ents {
		l, err := os.Readlink(filepath.Join(dir, e.Name()))
		if err == nil {
			fmt.Fprintf(&b, "%s -> %s\n", e.Name(), l)
		}
	}
	return b.String()
}

// The ready descriptor is written and closed: never stdin, stdout, stderr
// or the DevTools pipe (3 and 4). Without --ready-fd there is none.
func TestBrokerMainRefusesLowReadyFD(t *testing.T) {
	for _, fd := range []string{"-1", "0", "1", "2", "3", "4"} {
		var stderr strings.Builder
		err := BrokerMain([]string{"--socket", filepath.Join(shortDir(t), "s"), "--ready-fd", fd}, &stderr)
		if !errors.Is(err, ErrUsage) {
			t.Errorf("--ready-fd %s: %v", fd, err)
		}
	}
}
