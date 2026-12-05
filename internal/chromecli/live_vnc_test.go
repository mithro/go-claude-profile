//go:build chromelive

package chromecli

import (
	"bytes"
	"crypto/des"
	"encoding/binary"
	"fmt"
	"image"
	"image/png"
	"io"
	"math/bits"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mithro/go-claude-profile/internal/chrome/display"
	"github.com/mithro/go-claude-profile/internal/x11"
)

// TestLiveVNC runs claude-chrome's own VNC display: a real Xtigervnc (and
// openbox, if installed) on a free display from :70 up with a free 59NN
// port, pinned through display.vnc_display, and a throwaway fresh Chrome
// on it, driven with screenshot, click, type, key and windows. There is no
// desktop. The VNC password is never printed.
func TestLiveVNC(t *testing.T) {
	w := newLiveWith(t, true)
	if w.vnc < 70 {
		t.Fatalf("no free display from :70")
	}
	out := w.claudeChrome(0, "start", "live", "--fresh")
	if !strings.Contains(out, "deviceId=live-dev") {
		t.Fatalf("%s", out)
	}
	st := w.chromeState()
	ds := w.displayState()
	if st == nil || ds == nil || ds.Mode != "vnc" || ds.Display != w.vnc || ds.RFBSocket == "" || st.Display != w.vnc {
		t.Fatalf("chrome %+v display %+v", st, ds)
	}
	n, sock := w.vnc, ds.RFBSocket
	l := w.launcher()
	pwf := l.Disp.PasswordFile()

	t.Run("Xtigervnc listens on a 0600 socket only, with a password and a cookie", func(t *testing.T) {
		cl := cmdline(ds.VNC)
		for _, want := range []string{"Xtigervnc :", " -rfbport -1 ", " -rfbunixpath " + sock + " ", " -nolisten tcp ",
			" -SecurityTypes VncAuth ",
			" -PasswordFile " + pwf + " ", " -auth " + w.nestedAuth() + " "} {
			if !strings.Contains(cl, want) {
				t.Errorf("%q not in %s", want, cl)
			}
		}
		uid, pid, mode, err := display.SocketInfo(sock)
		if err != nil || uid != os.Getuid() || pid != ds.VNC || mode.Perm() != 0o600 || mode&os.ModeSocket == 0 {
			t.Errorf("socket: uid %d pid %d mode %v %v", uid, pid, mode, err)
		}
		if l := tcpListeners(ds.VNC); len(l) > 0 {
			t.Errorf("Xtigervnc listens on TCP: %v", l)
		}
		if _, err := exec.LookPath("openbox"); err == nil && !strings.Contains(cmdline(ds.WM), "openbox") {
			t.Errorf("no openbox: %+v", ds)
		}
		for _, p := range []string{pwf, w.nestedAuth()} {
			fi, err := os.Stat(p)
			if err != nil || fi.Mode().Perm() != 0o600 || fi.Size() == 0 {
				t.Errorf("%s: %v %v", p, fi, err)
			}
		}
	})

	t.Run("the X display takes only clients with its cookie, and is ours", func(t *testing.T) {
		host, _ := os.Hostname()
		if c, err := x11.Dial(fmt.Sprintf(":%d", n), "", host, 5*time.Second); err == nil {
			c.Close()
			t.Error("a client without the cookie got in")
		}
		c, err := x11.Dial(fmt.Sprintf(":%d", n), w.nestedAuth(), host, 5*time.Second)
		if err != nil {
			t.Fatalf("with the cookie: %v", err)
		}
		c.Close()
		uids := x11.PeerUIDs(n)
		if len(uids) != 2 {
			t.Errorf("sockets %v", uids)
		}
		for a, uid := range uids {
			if uid != os.Getuid() {
				t.Errorf("%s belongs to uid %d", a, uid)
			}
		}
	})

	data, err := os.ReadFile(pwf)
	if err != nil {
		t.Fatal(err)
	}
	pw := display.DeobfuscatePassword(data)

	t.Run("the password file is vncpasswd's format", func(t *testing.T) {
		if len(pw) != 8 {
			t.Fatalf("a password of %d characters", len(pw))
		}
		if _, err := exec.LookPath("vncpasswd"); err != nil {
			t.Skip("no vncpasswd")
		}
		cmd := exec.Command("vncpasswd", "-f")
		cmd.Stdin = bytes.NewReader(pw)
		got, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, data) {
			t.Error("vncpasswd -f writes another file for the same password") // neither is printed
		}
	})

	t.Run("RFB offers only VncAuth, which takes the file's password", func(t *testing.T) {
		if err := rfbLogin(sock, pw); err != nil {
			t.Error(err)
		}
	})

	t.Run("the logout guard unit runs", func(t *testing.T) {
		if u := w.guardUnit(st); !w.unitActive(u) {
			t.Errorf("%s is not active", u)
		}
	})

	t.Run("windows, key, type: a typed page's title comes back", func(t *testing.T) {
		out := w.claudeChrome(0, "windows", "live")
		if !strings.Contains(out, " live ") {
			t.Fatalf("no window of live in\n%s", out)
		}
		token := "cc-" + randHex(4)
		w.claudeChrome(0, "key", "live", "ctrl+l")
		w.claudeChrome(0, "type", "live", "data:text/html,<title>"+token+"</title>Typed by claude-chrome")
		w.claudeChrome(0, "key", "live", "Return")
		waitFor(t, "the typed page's title", 15*time.Second, func() bool {
			d, o, _ := w.deps()
			Run([]string{"windows", "live"}, d)
			return strings.Contains(o.String(), token)
		})
		w.claudeChrome(1, "type", "live", "bell\x07")
		if out := w.claudeChrome(0, "release", "live"); !strings.Contains(out, "nothing was held") {
			t.Errorf("release: %s", out)
		}
	})

	t.Run("click and screenshot", func(t *testing.T) {
		w.claudeChrome(0, "click", "live", "640", "500")
		w.claudeChrome(0, "click", "live", "--window", "20", "300")
		shot := filepath.Join(w.root, "screen.png")
		w.claudeChrome(0, "screenshot", "live", "-o", shot)
		img := decodePNG(t, shot)
		if b := img.Bounds(); b.Dx() != 1280 || b.Dy() != 900 {
			t.Errorf("screen %v", b)
		}
		if colours(img) < 3 {
			t.Error("the screenshot is blank")
		}
		win := filepath.Join(w.root, "window.png")
		w.claudeChrome(0, "screenshot", "live", "--window", "-o", win)
		if b := decodePNG(t, win).Bounds(); b.Dx() < 200 || b.Dx() > 1280 || b.Dy() < 200 || b.Dy() > 900 {
			t.Errorf("window %v", b)
		}
		os.Remove(shot)
		os.Remove(win)
	})

	t.Run("doctor on a VNC host", func(t *testing.T) {
		d, o, _ := w.deps()
		Run([]string{"doctor"}, d)
		t.Logf("claude-chrome doctor:\n%s", o)
		if !strings.Contains(o.String(), fmt.Sprintf("the nested display :%d runs (VNC, socket %s)", n, sock)) {
			t.Errorf("%s", o)
		}
	})

	// Stopped, a Chrome closes; then a VNC display whose cookie file is
	// empty is refused, as Xtigervnc would take every local client.
	w.claudeChrome(0, "stop", "live")
	cookie, err := os.ReadFile(w.nestedAuth())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(w.nestedAuth(), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	out = w.claudeChrome(1, "start", "live")
	if !strings.Contains(out, "every local client") {
		t.Errorf("%s", out)
	}
	if err := os.WriteFile(w.nestedAuth(), cookie, 0o600); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, string(pw)) {
		t.Error("the password was printed")
	}

	w.claudeChrome(0, "stop-display")
	waitFor(t, "Xtigervnc to go", 10*time.Second, func() bool {
		_, err := os.Lstat(fmt.Sprintf("/tmp/.X11-unix/X%d", n))
		return err != nil && len(x11.PeerUIDs(n)) == 0
	})
	for _, p := range []string{pwf, w.nestedAuth(), sock} {
		if _, err := os.Lstat(p); !os.IsNotExist(err) {
			t.Errorf("%s left: %v", p, err)
		}
	}
	if ds.WM != 0 {
		waitFor(t, "openbox to go", 10*time.Second, func() bool { return !strings.Contains(cmdline(ds.WM), "openbox") })
	}
}

// rfbLogin speaks RFB 3.8 to the socket sock up to the security result,
// with VNC authentication: the challenge DES-encrypted with the password,
// each key byte's bits reversed.
func rfbLogin(sock string, pw []byte) error {
	c, err := net.DialTimeout("unix", sock, 5*time.Second)
	if err != nil {
		return err
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(10 * time.Second))
	ver := make([]byte, 12)
	if _, err := io.ReadFull(c, ver); err != nil || !strings.HasPrefix(string(ver), "RFB 003.") {
		return fmt.Errorf("version %q %v", ver, err)
	}
	c.Write([]byte("RFB 003.008\n"))
	nb := make([]byte, 1)
	if _, err := io.ReadFull(c, nb); err != nil || nb[0] == 0 {
		return fmt.Errorf("no security types (%v)", err)
	}
	types := make([]byte, nb[0])
	io.ReadFull(c, types)
	if !bytes.Equal(types, []byte{2}) {
		return fmt.Errorf("security types %v, want only VncAuth (2)", types)
	}
	c.Write([]byte{2})
	chal := make([]byte, 16)
	if _, err := io.ReadFull(c, chal); err != nil {
		return err
	}
	key := make([]byte, 8)
	copy(key, pw)
	for i := range key {
		key[i] = bits.Reverse8(key[i])
	}
	b, _ := des.NewCipher(key)
	resp := make([]byte, 16)
	b.Encrypt(resp, chal)
	b.Encrypt(resp[8:], chal[8:])
	c.Write(resp)
	res := make([]byte, 4)
	if _, err := io.ReadFull(c, res); err != nil {
		return err
	}
	if r := binary.BigEndian.Uint32(res); r != 0 {
		return fmt.Errorf("the file's password was refused (result %d)", r)
	}
	return nil
}

func decodePNG(t *testing.T, path string) image.Image {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	img, err := png.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	return img
}

func colours(img image.Image) int {
	seen := map[[4]uint32]bool{}
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y += 7 {
		for x := b.Min.X; x < b.Max.X; x += 7 {
			r, g, bl, a := img.At(x, y).RGBA()
			seen[[4]uint32{r, g, bl, a}] = true
		}
	}
	return len(seen)
}

// tcpListeners are the TCP sockets pid listens on: the inodes of its
// socket fds that /proc/net/tcp{,6} lists in state LISTEN (0A).
func tcpListeners(pid int) []string {
	fds, _ := os.ReadDir(fmt.Sprintf("/proc/%d/fd", pid))
	inodes := map[string]bool{}
	for _, fd := range fds {
		l, err := os.Readlink(fmt.Sprintf("/proc/%d/fd/%s", pid, fd.Name()))
		if err == nil && strings.HasPrefix(l, "socket:[") {
			inodes[strings.TrimSuffix(strings.TrimPrefix(l, "socket:["), "]")] = true
		}
	}
	var out []string
	for _, f := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
		data, _ := os.ReadFile(f)
		for _, line := range strings.Split(string(data), "\n")[1:] {
			fs := strings.Fields(line)
			if len(fs) > 9 && fs[3] == "0A" && inodes[fs[9]] {
				out = append(out, fs[1])
			}
		}
	}
	return out
}
