package term

import (
	"fmt"
	"os"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

// readable reports whether a read of fd would return now, waiting up to
// wait for that to become so.
func readable(t *testing.T, fd int, wait time.Duration) bool {
	t.Helper()
	deadline := time.Now().Add(wait)
	for {
		var set syscall.FdSet
		word := int(unsafe.Sizeof(set.Bits[0])) * 8
		set.Bits[fd/word] |= 1 << (uint(fd) % uint(word))
		left := max(time.Until(deadline), 0)
		tv := syscall.NsecToTimeval(left.Nanoseconds())
		n, err := syscall.Select(fd+1, &set, nil, nil, &tv)
		if err == syscall.EINTR {
			continue
		}
		if err != nil {
			t.Fatalf("select: %v", err)
		}
		return n > 0
	}
}

// FlushInput is what stands between keys typed ahead and a question they
// were not typed for, and its caller cannot do anything about an error.
// So that it does what it says is seen here, on a terminal: what was typed
// and not read is gone, with no error. (An ioctl number that is another
// request on this architecture, or none, fails one of the two.)
func TestFlushInputDiscardsWhatWasTypedAndNotRead(t *testing.T) {
	mfd, err := syscall.Open("/dev/ptmx", syscall.O_RDWR|syscall.O_NOCTTY|syscall.O_CLOEXEC, 0)
	if err != nil {
		t.Skipf("no pseudo-terminal here: %v", err)
	}
	defer syscall.Close(mfd)
	var unlock, n int32
	if err := ioctl(mfd, syscall.TIOCSPTLCK, unsafe.Pointer(&unlock)); err != nil {
		t.Skipf("cannot unlock the pseudo-terminal: %v", err)
	}
	if err := ioctl(mfd, syscall.TIOCGPTN, unsafe.Pointer(&n)); err != nil {
		t.Skipf("cannot name the pseudo-terminal: %v", err)
	}
	tty, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Skipf("cannot open the pseudo-terminal: %v", err)
	}
	defer tty.Close()
	fd := int(tty.Fd())
	// Raw, as the picker has it: what is typed can be read without a
	// line's end.
	if _, err := MakeRaw(fd); err != nil {
		t.Fatal(err)
	}
	if readable(t, fd, 0) {
		t.Fatal("a new terminal has something to read")
	}
	if _, err := syscall.Write(mfd, []byte("typed ahead\r")); err != nil {
		t.Fatal(err)
	}
	// It must be there to be discarded: without this the test would pass
	// with a FlushInput that does nothing.
	if !readable(t, fd, 10*time.Second) {
		t.Fatal("what was typed never became readable")
	}
	if err := FlushInput(fd); err != nil {
		t.Errorf("FlushInput: %v", err)
	}
	if readable(t, fd, 0) {
		buf := make([]byte, 64)
		n, _ := syscall.Read(fd, buf)
		t.Errorf("after FlushInput the terminal still holds %q", buf[:n])
	}
	// What is typed afterwards is read as usual.
	if _, err := syscall.Write(mfd, []byte("y")); err != nil {
		t.Fatal(err)
	}
	if !readable(t, fd, 10*time.Second) {
		t.Error("what was typed after FlushInput cannot be read")
	}

	// Not a terminal: an error, not a silent nothing.
	null, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer null.Close()
	if err := FlushInput(int(null.Fd())); err == nil {
		t.Error("FlushInput on /dev/null gave no error")
	}
}
