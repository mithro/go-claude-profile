//go:build chromelive

package x11

import (
	"crypto/rand"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// TestLiveXvfb talks to a private Xvfb on a free display from :70 up, with
// an authorisation cookie, as the launcher talks to Xephyr.
func TestLiveXvfb(t *testing.T) {
	if _, err := exec.LookPath("Xvfb"); err != nil {
		t.Skip("no Xvfb")
	}
	n := 70
	for ; n < 99; n++ {
		_, a := os.Stat(fmt.Sprintf("/tmp/.X11-unix/X%d", n))
		_, b := os.Stat(fmt.Sprintf("/tmp/.X%d-lock", n))
		if os.IsNotExist(a) && os.IsNotExist(b) {
			break
		}
	}
	dir := t.TempDir()
	cookie := make([]byte, 16)
	rand.Read(cookie)
	host, _ := os.Hostname()
	auth := filepath.Join(dir, "Xauthority")
	if err := os.WriteFile(auth, AppendCookie(nil, host, n, cookie), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("Xvfb", fmt.Sprintf(":%d", n), "-auth", auth, "-screen", "0", "640x480x24", "-nolisten", "tcp")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	// SIGTERM, so that Xvfb removes its socket and lock file.
	t.Cleanup(func() { cmd.Process.Signal(syscall.SIGTERM); cmd.Wait() })
	var c *Conn
	var err error
	for i := 0; i < 50; i++ {
		if c, err = Dial(fmt.Sprintf(":%d", n), auth, host, time.Second); err == nil {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if w, h := c.Size(); w != 640 || h != 480 {
		t.Errorf("size %dx%d", w, h)
	}
	if _, err := c.Atom("WM_PROTOCOLS"); err != nil {
		t.Error(err)
	}
	if ws, err := c.FindWindows(1, "", false); err != nil || len(ws) != 0 {
		t.Errorf("FindWindows = %v, %v", ws, err)
	}
	if err := c.Sync(); err != nil {
		t.Error(err)
	}
	// XTEST, GetImage and the keyboard mapping, as claude-chrome's
	// screenshot, click and type use them.
	if err := c.FakeMotion(123, 45); err != nil {
		t.Fatal(err)
	}
	if px, py, err := c.Pointer(); px != 123 || py != 45 || err != nil {
		t.Errorf("pointer at %d,%d: %v", px, py, err)
	}
	img, err := c.Capture(-10, 0, 10000, 10000)
	if err != nil {
		t.Fatal(err)
	}
	if b := img.Bounds(); b.Dx() != 640 || b.Dy() != 480 {
		t.Errorf("captured %v", b)
	}
	km, err := c.Keymap()
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []uint32{'a', 'A', '<', 0xff0d, 0xffe1, 0xffe3} {
		if _, _, ok := km.Lookup(s); !ok {
			t.Errorf("keysym %#x not in the keymap", s)
		}
	}
	if code, shift, _ := km.Lookup('A'); !shift || code == 0 {
		t.Errorf("A: %d %v", code, shift)
	}
	// Without the cookie the server refuses.
	if _, err := Dial(fmt.Sprintf(":%d", n), "", host, time.Second); err == nil {
		t.Error("connected without the cookie")
	}
	// SO_PEERCRED names the server process: claude-chrome tells an Xvfb
	// from a desktop by it.
	if pid, err := ServerPID(n); pid != cmd.Process.Pid || err != nil {
		t.Errorf("ServerPID %d %v, want the Xvfb's %d", pid, err, cmd.Process.Pid)
	}
	uids := PeerUIDs(n)
	if len(uids) == 0 {
		t.Error("no socket answered")
	}
	for addr, uid := range uids {
		if uid != os.Getuid() {
			t.Errorf("%s: uid %d", addr, uid)
		}
	}
}
