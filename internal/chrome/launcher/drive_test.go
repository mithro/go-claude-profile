package launcher

import (
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mithro/go-claude-profile/internal/chrome/display"
	"github.com/mithro/go-claude-profile/internal/x11"
)

// oneWindow is a nested display with one window, Chrome pid's, filling it.
type oneWindow struct {
	pid    int
	events *[]string
}

func (s oneWindow) Root() uint32                        { return 1 }
func (s oneWindow) Size() (int, int)                    { return 640, 480 }
func (s oneWindow) Close() error                        { return nil }
func (s oneWindow) Sync() error                         { return nil }
func (s oneWindow) Children(w uint32) ([]uint32, error) { return map[uint32][]uint32{1: {5}}[w], nil }
func (s oneWindow) Parent(uint32) (uint32, error)       { return 1, nil }
func (s oneWindow) MapState(uint32) (int, error)        { return x11.Viewable, nil }
func (s oneWindow) PID(w uint32) int                    { return map[uint32]int{5: s.pid}[w] }
func (s oneWindow) Title(uint32) string                 { return "about:blank - Google Chrome" }
func (s oneWindow) Geometry(uint32) (int, int, int, int, error) {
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
	if err := w.l.Windows("work"); err != nil || !strings.Contains(w.out.String(), `0x5 work     0,0 640x480 "about:blank - Google Chrome"`) {
		t.Errorf("%v %q", err, w.out.String())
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
