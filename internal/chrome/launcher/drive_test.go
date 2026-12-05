package launcher

import (
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/mithro/go-claude-profile/internal/chrome/display"
	"github.com/mithro/go-claude-profile/internal/x11"
)

// oneWindow is a nested display with one window, Chrome pid's, filling it.
type oneWindow struct {
	pid    int
	events *[]string
	down   []byte
}

func (s oneWindow) Root() uint32     { return 1 }
func (s oneWindow) Size() (int, int) { return 640, 480 }
func (s oneWindow) Close() error     { return nil }
func (s oneWindow) Sync() error      { return nil }
func (s oneWindow) Children(w uint32) ([]uint32, error) {
	return map[uint32][]uint32{1: {6, 5}}[w], nil
}
func (s oneWindow) Parent(uint32) (uint32, error) { return 1, nil }
func (s oneWindow) MapState(uint32) (int, error)  { return x11.Viewable, nil }
func (s oneWindow) PID(w uint32) int              { return map[uint32]int{5: s.pid, 6: 4242}[w] }
func (s oneWindow) Title(w uint32) string {
	return map[uint32]string{5: "about:blank - Google Chrome", 6: "a terminal"}[w]
}
func (s oneWindow) Geometry(w uint32) (int, int, int, int, error) {
	if w == 6 {
		return 0, 0, 5, 5, nil // another client's window, under Chrome's
	}
	return 0, 0, 640, 480, nil
}
func (s oneWindow) Focus() (uint32, error) { return 5, nil }
func (s oneWindow) SetFocus(uint32) error  { return nil }
func (s oneWindow) FakeKey(c byte, down bool) error {
	*s.events = append(*s.events, fmt.Sprintf("key %d %v", c, down))
	return nil
}
func (s oneWindow) FakeButton(n byte, down bool) error {
	*s.events = append(*s.events, fmt.Sprintf("button %d %v", n, down))
	return nil
}
func (s oneWindow) FakeMotion(x, y int) error {
	*s.events = append(*s.events, fmt.Sprintf("move %d,%d", x, y))
	return nil
}
func (s oneWindow) Keymap() (*x11.Keymap, error) {
	return x11.NewKeymap(8, 2, []uint32{'a', 'A', 0xff0d, 0, 0xffe1, 0}), nil
}
func (s oneWindow) Capture(x, y, w, h int) (*image.RGBA, error) {
	return image.NewRGBA(image.Rect(0, 0, w, h)), nil
}
func (s oneWindow) GrabServer() error             { return nil }
func (s oneWindow) UngrabServer() error           { return nil }
func (s oneWindow) PointerState() (uint16, error) { return 0, nil }
func (s oneWindow) KeysDown() ([]byte, error)     { return s.down, nil }
func (s oneWindow) Activate(uint32) error         { return nil }

// The driving commands act only on a running Chrome on the nested display,
// which must be this user's.
func TestDriving(t *testing.T) {
	w := newWorld(t)
	if err := w.l.Click("work", 1, 1, 1, false); ExitCode(err) != 1 || !strings.Contains(err.Error(), "not running") {
		t.Errorf("%v", err)
	}
	w.loggedIn["work"] = true
	if err := w.start("work", CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	st := w.l.running(w.chrome("work"))
	var events []string
	var dialled []int
	w.l.Disp.Screen = func(n int) (display.Screen, error) {
		dialled = append(dialled, n)
		return oneWindow{pid: st.Chrome, events: &events}, nil
	}

	out := filepath.Join(t.TempDir(), "shot.png")
	if err := w.l.Screenshot("work", false, out); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(out)
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(f)
	f.Close()
	if err != nil || img.Bounds().Dx() != 640 {
		t.Errorf("%v %v", img, err)
	}
	if fi, _ := os.Stat(out); fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", fi.Mode())
	}
	if err := w.l.Click("work", 10, 20, 1, false); err != nil {
		t.Error(err)
	}
	w.l.In = strings.NewReader("aA\n")
	if err := w.l.Type("work", "-"); err != nil {
		t.Error(err)
	}
	if err := w.l.Type("work", "z"); ExitCode(err) != 1 || !strings.Contains(err.Error(), "cannot type") {
		t.Errorf("%v", err)
	}
	if err := w.l.Key("work", []string{"Return"}); err != nil {
		t.Error(err)
	}
	w.out.Reset()
	if err := w.l.Windows("work", false); err != nil || w.out.String() != "0x5 work     0,0 640x480 \"about:blank - Google Chrome\"\n" {
		t.Errorf("%v %q", err, w.out.String())
	}
	w.out.Reset()
	if err := w.l.Windows("work", true); err != nil || !strings.Contains(w.out.String(), `0x6 other    0,0 5x5 "a terminal"`) {
		t.Errorf("--all: %v %q", err, w.out.String())
	}
	want := []string{"move 10,20", "button 1 true", "button 1 false", "key 8 true", "key 8 false", "key 10 true",
		"key 8 true", "key 8 false", "key 10 false", "key 9 true", "key 9 false"}
	if !slices.Equal(events, want) {
		t.Errorf("%v", events)
	}
	for _, n := range dialled {
		if n != st.Display {
			t.Errorf("dialled :%d, not the nested :%d", n, st.Display)
		}
	}

	// A nested display whose socket is someone else's is not driven.
	n := len(dialled)
	w.mu.Lock()
	w.l.Disp.PeerUIDs = func(int) map[string]int { return map[string]int{"@": 0} }
	w.mu.Unlock()
	if err := w.l.Key("work", []string{"Return"}); ExitCode(err) != 1 || !strings.Contains(err.Error(), "uid 0") {
		t.Errorf("%v", err)
	}
	if len(dialled) != n {
		t.Error("dialled it")
	}
}

// screenshot -o never writes through a symlink, and replaces a file it
// can write (by renaming a new 0600 file over it).
func TestScreenshotOutput(t *testing.T) {
	w := newWorld(t)
	w.loggedIn["work"] = true
	if err := w.start("work", CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	st := w.l.running(w.chrome("work"))
	var events []string
	w.l.Disp.Screen = func(int) (display.Screen, error) { return oneWindow{pid: st.Chrome, events: &events}, nil }
	dir := t.TempDir()
	target := filepath.Join(dir, "precious")
	if err := os.WriteFile(target, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "shot.png")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if err := w.l.Screenshot("work", false, link); ExitCode(err) != 1 || !strings.Contains(err.Error(), "symlink") {
		t.Errorf("%v", err)
	}
	if b, _ := os.ReadFile(target); string(b) != "keep" {
		t.Errorf("wrote through the symlink: %q", b)
	}
	old := filepath.Join(dir, "old.png")
	if err := os.WriteFile(old, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := w.l.Screenshot("work", false, old); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Lstat(old); err != nil || fi.Mode().Perm() != 0o600 || fi.Size() < 100 {
		t.Errorf("%v %v", fi, err)
	}
	if ents, _ := os.ReadDir(dir); len(ents) != 3 {
		t.Errorf("left behind: %v", ents)
	}
}

// x runs its command only against this user's nested display.
func TestXChecksTheDisplayOwner(t *testing.T) {
	w := newWorld(t)
	w.loggedIn["work"] = true
	if err := w.start("work", CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	w.mu.Lock()
	w.l.Disp.PeerUIDs = func(int) map[string]int { return map[string]int{"@": 0} }
	w.mu.Unlock()
	n := len(w.exec.Ran)
	if err := w.l.X("work", []string{"xdotool", "getactivewindow"}); ExitCode(err) != 1 || !strings.Contains(err.Error(), "uid 0") {
		t.Errorf("%v", err)
	}
	for _, c := range w.exec.Ran[n:] {
		if c.Argv[0] == "xdotool" {
			t.Error("ran it")
		}
	}
}

// A Chrome that relaunched itself is no longer the recorded process, but
// stop still closes the browser that holds its directory: this user's,
// with --user-data-dir that directory (Holder checks both), first
// gracefully, then with SIGTERM.
func TestStopRelaunched(t *testing.T) {
	w := newWorld(t)
	c := w.chrome("work")
	pid, err := w.exec.StandIn("chrome", "--user-data-dir="+c.Dest)
	if err != nil {
		t.Fatal(err)
	}
	var killed []syscall.Signal
	var asked []string
	w.l.Holder = func(udd string) (int, string) {
		asked = append(asked, udd)
		if len(killed) > 0 {
			return 0, ""
		}
		return pid, ""
	}
	w.l.Kill = func(p int, sig syscall.Signal) error {
		if p != pid {
			t.Errorf("signalled pid %d", p)
		}
		killed = append(killed, sig)
		return w.exec.Signal(p, sig)
	}
	w.out.Reset()
	if err := w.l.Stop("work"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(killed, []syscall.Signal{syscall.SIGTERM}) || asked[0] != c.Dest {
		t.Errorf("killed %v asked %v", killed, asked)
	}
	if !strings.Contains(w.out.String(), fmt.Sprintf("pid %d", pid)) {
		t.Errorf("%q", w.out.String())
	}

	// Nothing holds it: not running.
	w.l.Holder = func(string) (int, string) { return 0, "" }
	if err := w.l.Stop("work"); ExitCode(err) != 1 || !strings.Contains(err.Error(), "not running") {
		t.Errorf("%v", err)
	}
}

// release lets go of what is held on the Chrome's nested display, after
// the same checks as the other driving commands, and says what it did.
func TestRelease(t *testing.T) {
	w := newWorld(t)
	if err := w.l.Release("work"); ExitCode(err) != 1 || !strings.Contains(err.Error(), "not running") {
		t.Errorf("%v", err)
	}
	w.loggedIn["work"] = true
	if err := w.start("work", CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	st := w.l.running(w.chrome("work"))
	var events []string
	w.l.Disp.Screen = func(int) (display.Screen, error) {
		return oneWindow{pid: st.Chrome, events: &events, down: []byte{37}}, nil
	}
	w.out.Reset()
	if err := w.l.Release("work"); err != nil || !slices.Equal(events, []string{"key 37 false"}) ||
		!strings.Contains(w.out.String(), "released key 37") {
		t.Errorf("%v %v %q", err, events, w.out.String())
	}
	w.l.Disp.Screen = func(int) (display.Screen, error) { return oneWindow{pid: st.Chrome, events: &events}, nil }
	w.out.Reset()
	if err := w.l.Release("work"); err != nil || !strings.Contains(w.out.String(), "nothing was held") {
		t.Errorf("%v %q", err, w.out.String())
	}
	w.mu.Lock()
	w.l.Disp.PeerUIDs = func(int) map[string]int { return map[string]int{"@": 0} }
	w.mu.Unlock()
	if err := w.l.Release("work"); ExitCode(err) != 1 || !strings.Contains(err.Error(), "uid 0") {
		t.Errorf("%v", err)
	}
}
