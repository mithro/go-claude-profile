package cdp

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestMain lets the test binary stand in for claude-chrome cdp-broker.
func TestMain(m *testing.M) {
	if len(os.Args) == 4 && os.Args[1] == "cdp-broker" && os.Args[2] == "--socket" {
		err := RunBroker(os.Args[3], time.Minute, func(f string, a ...any) { fmt.Fprintf(os.Stderr, f+"\n", a...) })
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
	if _, err := c.Call("Browser.getVersion", nil, ""); err != nil {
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
