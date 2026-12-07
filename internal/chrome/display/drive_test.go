package display

import (
	"errors"
	"fmt"
	"image"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mithro/go-claude-profile/internal/x11"
)

// fakeScreen is a nested display: root 1 with, bottom first, Chrome 42's
// main window (frame 10 around client 11, at 0,0 800x600), another
// client's window 20 (pid 7, at 600,400 200x200) and Chrome 42's dialog
// 30 (at 100,100 300x200), an unmapped window 40 of Chrome 42.
type fakeScreen struct {
	focus  uint32
	events []string
	closed bool
	// order is the root's children, bottom first (nil: 10, 20, 30, 40).
	order []uint32
	// stuck: Activate does not raise (a window manager that refuses).
	stuck bool
	// mask is the modifiers and buttons held.
	mask uint16
	// grabbed counts GrabServer minus UngrabServer; grabs counts GrabServer.
	grabbed, grabs int
	// onKey runs after each key event; failKey fails the key event with
	// this number (1 the first).
	onKey   func(f *fakeScreen, n int)
	keys    int
	failKey int
	// down is the keycodes QueryKeymap reports held.
	down []byte
	// lag is how many more PointerState calls report a button down after
	// its release was sent: a window manager's synchronous grab holds the
	// press, and the release behind it, until it answers (-1: it never does).
	lag int
}

var fakeGeo = map[uint32][4]int{10: {0, 0, 800, 600}, 11: {0, 0, 800, 600}, 20: {600, 400, 200, 200},
	30: {100, 100, 300, 200}, 40: {0, 0, 10, 10}}

func (f *fakeScreen) Root() uint32           { return 1 }
func (f *fakeScreen) Size() (int, int)       { return 1000, 700 }
func (f *fakeScreen) Close() error           { f.closed = true; return nil }
func (f *fakeScreen) Sync() error            { return nil }
func (f *fakeScreen) Focus() (uint32, error) { return f.focus, nil }
func (f *fakeScreen) SetFocus(w uint32) error {
	f.focus = w
	f.events = append(f.events, fmt.Sprintf("focus %d", w))
	return nil
}
func (f *fakeScreen) Children(w uint32) ([]uint32, error) {
	switch w {
	case 1:
		if f.order != nil {
			return slices.Clone(f.order), nil
		}
		return []uint32{10, 20, 30, 40}, nil
	case 10:
		return []uint32{11}, nil
	}
	return nil, nil
}
func (f *fakeScreen) Parent(w uint32) (uint32, error) {
	if w == 11 {
		return 10, nil
	}
	return 1, nil
}
func (f *fakeScreen) MapState(w uint32) (int, error) {
	if w == 40 {
		return x11.Unmapped, nil
	}
	return x11.Viewable, nil
}
func (f *fakeScreen) PID(w uint32) int { return map[uint32]int{11: 42, 20: 7, 30: 42, 40: 42}[w] }
func (f *fakeScreen) Title(w uint32) string {
	return map[uint32]string{11: "New Tab - Google Chrome", 20: "Someone else", 30: "Select the extension directory"}[w]
}
func (f *fakeScreen) Geometry(w uint32) (int, int, int, int, error) {
	g, ok := fakeGeo[w]
	if !ok {
		return 0, 0, 0, 0, errors.New("BadWindow")
	}
	return g[0], g[1], g[2], g[3], nil
}
func (f *fakeScreen) FakeKey(code byte, down bool) error {
	f.keys++
	if f.keys == f.failKey {
		return errors.New("connection lost")
	}
	if down && f.grabbed != 1 {
		f.events = append(f.events, "key outside a server grab")
	}
	f.events = append(f.events, fmt.Sprintf("key %d %v", code, down))
	if f.onKey != nil {
		f.onKey(f, f.keys)
	}
	return nil
}
func (f *fakeScreen) GrabServer() error   { f.grabbed++; f.grabs++; return nil }
func (f *fakeScreen) UngrabServer() error { f.grabbed--; return nil }
func (f *fakeScreen) PointerState() (uint16, error) {
	m := f.mask
	if f.lag > 0 && m&x11.ButtonsMask != 0 {
		if f.lag--; f.lag == 0 {
			f.mask &^= x11.ButtonsMask
		}
	}
	return m, nil
}
func (f *fakeScreen) KeysDown() ([]byte, error) { return f.down, nil }
func (f *fakeScreen) Activate(w uint32) error {
	f.events = append(f.events, fmt.Sprintf("activate %d", w))
	if f.stuck {
		return nil
	}
	if w == 11 {
		w = 10
	}
	o, _ := f.Children(1)
	o = slices.DeleteFunc(o, func(x uint32) bool { return x == w })
	f.order = append(o, w)
	return nil
}
func (f *fakeScreen) FakeButton(n byte, down bool) error {
	if down && f.grabbed != 1 {
		f.events = append(f.events, "button outside a server grab")
	}
	f.events = append(f.events, fmt.Sprintf("button %d %v", n, down))
	if down && f.lag != 0 {
		f.mask |= 0x80 << n
	}
	return nil
}
func (f *fakeScreen) FakeMotion(x, y int) error {
	f.events = append(f.events, fmt.Sprintf("move %d,%d", x, y))
	return nil
}

// Keycodes: 8 a/A, 9 Return, 10 Shift_L, 11 Control_L, 12 l/L, 13 colon/;
// (; with Shift is :), 14 slash, 15 Caps_Lock.
func (f *fakeScreen) Keymap() (*x11.Keymap, error) {
	return x11.NewKeymap(8, 2, []uint32{'a', 'A', 0xff0d, 0, 0xffe1, 0, 0xffe3, 0, 'l', 'L', ';', ':', '/', '?', 0xffe5, 0}), nil
}
func (f *fakeScreen) Capture(x, y, w, h int) (*image.RGBA, error) {
	f.events = append(f.events, fmt.Sprintf("capture %d,%d %dx%d", x, y, w, h))
	return image.NewRGBA(image.Rect(0, 0, w, h)), nil
}

func driveHost(t *testing.T) (*Host, *fakeScreen) {
	w := newWorld(t)
	f := &fakeScreen{}
	w.h.Screen = func(n int) (Screen, error) {
		if n != 50 {
			return nil, fmt.Errorf("display :%d", n)
		}
		return f, nil
	}
	return w.h, f
}

func TestWindowsList(t *testing.T) {
	h, f := driveHost(t)
	ws, err := h.ListWindows(50)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, w := range ws {
		got = append(got, fmt.Sprintf("%d %d %d,%d %dx%d %s", w.ID, w.PID, w.X, w.Y, w.W, w.H, w.Title))
	}
	want := []string{"30 42 100,100 300x200 Select the extension directory", "20 7 600,400 200x200 Someone else",
		"11 42 0,0 800x600 New Tab - Google Chrome"}
	if !slices.Equal(got, want) {
		t.Errorf("%q", got)
	}
	if !f.closed {
		t.Error("connection left open")
	}
}

func TestClick(t *testing.T) {
	t.Run("on the Chrome's window: focused, then clicked", func(t *testing.T) {
		h, f := driveHost(t)
		if err := h.Click(50, 42, 150, 120, 1, false); err != nil {
			t.Fatal(err)
		}
		want := []string{"focus 30", "move 150,120", "button 1 true", "button 1 false"}
		if !slices.Equal(f.events, want) {
			t.Errorf("%v", f.events)
		}
	})
	t.Run("relative to the Chrome's window", func(t *testing.T) {
		h, f := driveHost(t)
		if err := h.Click(50, 42, 5, 5, 3, true); err != nil {
			t.Fatal(err)
		}
		// The topmost Chrome window is the dialog at 100,100.
		if !slices.Contains(f.events, "move 105,105") || !slices.Contains(f.events, "button 3 true") {
			t.Errorf("%v", f.events)
		}
	})
	t.Run("returns only once the display shows the button up", func(t *testing.T) {
		h, f := driveHost(t)
		f.lag = 3
		if err := h.Click(50, 42, 150, 120, 1, false); err != nil {
			t.Fatal(err)
		}
		if m, _ := f.PointerState(); m&x11.ButtonsMask != 0 {
			t.Errorf("returned with the button still down (state %#x): the next command would be refused", m)
		}
		f.lag = 3
		if err := h.Click(50, 42, 150, 120, 1, false); err != nil {
			t.Errorf("the next click: %v", err)
		}
	})
	t.Run("a button the window manager never lets up is an error", func(t *testing.T) {
		h, f := driveHost(t)
		f.lag = -1
		var slept time.Duration
		h.Sleep = func(d time.Duration) { slept += d }
		err := h.Click(50, 42, 150, 120, 1, false)
		if err == nil || !strings.Contains(err.Error(), "window manager") || !strings.Contains(err.Error(), "button 1") {
			t.Errorf("%v", err)
		}
		if slept < time.Second || slept > 10*time.Second {
			t.Errorf("waited %v", slept)
		}
		if len(f.events) != 4 {
			t.Errorf("sent %v", f.events)
		}
	})
	for _, tc := range []struct {
		name         string
		x, y, button int
		want         string
	}{
		{"on another client's window", 650, 450, 1, "Someone else"},
		{"on no window", 900, 50, 1, "no window"},
		{"off the screen", 2000, 5, 1, "off the 1000x700"},
		{"a button that does not exist", 5, 5, 10, "button"},
	} {
		t.Run(tc.name+" is refused", func(t *testing.T) {
			h, f := driveHost(t)
			err := h.Click(50, 42, tc.x, tc.y, tc.button, false)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("%v", err)
			}
			if len(f.events) != 0 {
				t.Errorf("sent %v", f.events)
			}
		})
	}
}

func TestType(t *testing.T) {
	t.Run("focus moves to the Chrome, Shift where needed", func(t *testing.T) {
		h, f := driveHost(t)
		f.focus = 20 // another client's
		if err := h.Type(50, 42, "aA:\n"); err != nil {
			t.Fatal(err)
		}
		want := []string{"focus 30", "key 8 true", "key 8 false", "key 10 true", "key 8 true", "key 8 false",
			"key 10 false", "key 10 true", "key 13 true", "key 13 false", "key 10 false", "key 9 true", "key 9 false"}
		if !slices.Equal(f.events, want) {
			t.Errorf("%v", f.events)
		}
	})
	t.Run("a focused Chrome window keeps the focus", func(t *testing.T) {
		h, f := driveHost(t)
		f.focus = 10 // the frame around the main window
		h.Type(50, 42, "a")
		if f.events[0] != "key 8 true" {
			t.Errorf("%v", f.events)
		}
	})
	t.Run("text it cannot type is refused before any key", func(t *testing.T) {
		h, f := driveHost(t)
		err := h.Type(50, 42, "a€b\x07")
		if err == nil || !strings.Contains(err.Error(), `'€'`) || !strings.Contains(err.Error(), `'b'`) ||
			!strings.Contains(err.Error(), `'\a'`) {
			t.Errorf("%v", err)
		}
		if len(f.events) != 0 {
			t.Errorf("sent %v", f.events)
		}
	})
	t.Run("too long", func(t *testing.T) {
		h, _ := driveHost(t)
		if err := h.Type(50, 42, strings.Repeat("a", MaxType+1)); err == nil {
			t.Error("no refusal")
		}
	})
}

func TestKeys(t *testing.T) {
	h, f := driveHost(t)
	f.focus = 11
	if err := h.Keys(50, 42, []string{"ctrl+l", "Return", "shift+A"}); err != nil {
		t.Fatal(err)
	}
	want := []string{"key 11 true", "key 12 true", "key 12 false", "key 11 false", "key 9 true", "key 9 false",
		"key 10 true", "key 8 true", "key 8 false", "key 10 false"}
	if !slices.Equal(f.events, want) {
		t.Errorf("%v", f.events)
	}
	for _, bad := range []string{"ctrl+", "nosuch", "l+ctrl", "ctrl+F13", ""} {
		f.events = nil
		if err := h.Keys(50, 42, []string{"Return", bad}); err == nil || len(f.events) != 0 {
			t.Errorf("%q: %v %v", bad, err, f.events)
		}
	}
}

func TestScreenshot(t *testing.T) {
	h, f := driveHost(t)
	img, err := h.Screenshot(50, 42, false)
	if err != nil || img.Bounds().Dx() != 1000 || img.Bounds().Dy() != 700 {
		t.Fatalf("%v %v", img.Bounds(), err)
	}
	img, err = h.Screenshot(50, 42, true)
	if err != nil || img.Bounds().Dx() != 300 {
		t.Errorf("%v %v", img.Bounds(), err)
	}
	if !slices.Equal(f.events, []string{"activate 30", "capture 0,0 1000x700", "activate 30", "capture 100,100 300x200"}) {
		t.Errorf("%v", f.events)
	}
	if _, err := h.Screenshot(50, 99, true); err == nil || !strings.Contains(err.Error(), "no window") {
		t.Errorf("%v", err)
	}
}

// Input goes only to the Chrome that has the focus, checked under a server
// grab before every character or combination: when the focus moves to
// another client mid-run, nothing more is sent.
func TestInputStopsWhenFocusMoves(t *testing.T) {
	t.Run("type", func(t *testing.T) {
		h, f := driveHost(t)
		f.onKey = func(f *fakeScreen, n int) {
			if n == 2 {
				f.focus = 20 // another client takes the focus
			}
		}
		err := h.Type(50, 42, "aaaa")
		if err == nil || !strings.Contains(err.Error(), "after 1 of 4") {
			t.Errorf("%v", err)
		}
		want := []string{"focus 30", "key 8 true", "key 8 false"}
		if !slices.Equal(f.events, want) || f.grabbed != 0 {
			t.Errorf("%v grabbed %d", f.events, f.grabbed)
		}
	})
	t.Run("key", func(t *testing.T) {
		h, f := driveHost(t)
		f.focus = 11
		f.onKey = func(f *fakeScreen, n int) {
			if n == 4 {
				f.focus = 20
			}
		}
		err := h.Keys(50, 42, []string{"ctrl+l", "Return"})
		if err == nil || !slices.Equal(f.events, []string{"key 11 true", "key 12 true", "key 12 false", "key 11 false"}) {
			t.Errorf("%v %v", err, f.events)
		}
	})
	t.Run("every character has its own grab", func(t *testing.T) {
		h, f := driveHost(t)
		f.focus = 11
		if err := h.Type(50, 42, "aaa"); err != nil || f.grabs != 3 || f.grabbed != 0 ||
			slices.ContainsFunc(f.events, func(e string) bool { return strings.Contains(e, "outside") }) {
			t.Errorf("%v grabs %d grabbed %d %v", err, f.grabs, f.grabbed, f.events)
		}
	})
}

// A failure while a key or button is down releases it on a new connection.
func TestStuckKeysReleased(t *testing.T) {
	h, f := driveHost(t)
	f.focus = 11
	f.failKey = 2 // Shift is down, then the a fails
	if err := h.Type(50, 42, "A"); err == nil {
		t.Fatal("no error")
	}
	if !slices.Equal(f.events, []string{"key 10 true", "key 10 false"}) {
		t.Errorf("%v", f.events)
	}
}

// Held modifiers, Caps Lock or a held button would change what arrives:
// refused before anything is sent. Num Lock is fine.
func TestHeldModifiersRefused(t *testing.T) {
	for _, tc := range []struct {
		mask uint16
		want string
	}{{x11.ShiftMask, "Shift"}, {x11.LockMask, "Caps Lock"}, {x11.ControlMask, "Control"}, {0x100, "button"}} {
		h, f := driveHost(t)
		f.focus = 11
		f.mask = tc.mask
		for _, err := range []error{h.Type(50, 42, "a"), h.Keys(50, 42, []string{"Return"}), h.Click(50, 42, 5, 5, 1, false)} {
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("%#x: %v", tc.mask, err)
			}
		}
		if len(f.events) != 0 {
			t.Errorf("sent %v", f.events)
		}
	}
	h, f := driveHost(t)
	f.focus = 11
	f.mask = x11.Mod2Mask
	if err := h.Type(50, 42, "a"); err != nil {
		t.Errorf("Num Lock: %v", err)
	}
}

func TestScreenshotWindowCovered(t *testing.T) {
	h, f := driveHost(t)
	f.order = []uint32{30, 10, 20} // another client's window over the main one
	f.stuck = true
	if _, err := h.Screenshot(50, 42, true); err == nil || !strings.Contains(err.Error(), "Someone else") {
		t.Errorf("%v", err)
	}
	f.stuck = false
	if img, err := h.Screenshot(50, 42, true); err != nil || img.Bounds().Dx() != 800 {
		t.Errorf("%v %v", img, err)
	}
}

// A modifier or button that goes down during a run (someone at a viewer)
// stops it at the next character or combination.
func TestHeldModifierMidRun(t *testing.T) {
	h, f := driveHost(t)
	f.focus = 11
	f.onKey = func(f *fakeScreen, n int) {
		if n == 2 {
			f.mask = x11.ControlMask
		}
	}
	err := h.Type(50, 42, "aaa")
	if err == nil || !strings.Contains(err.Error(), "Control") || !strings.Contains(err.Error(), "release") {
		t.Errorf("%v", err)
	}
	if !slices.Equal(f.events, []string{"key 8 true", "key 8 false"}) || f.grabbed != 0 {
		t.Errorf("%v grabbed %d", f.events, f.grabbed)
	}
}

// release lets go of every key and button held on the display, and turns
// Caps Lock off; it is what clears a refusal for held keys.
func TestRelease(t *testing.T) {
	h, f := driveHost(t)
	f.down = []byte{10, 12}
	f.mask = x11.LockMask | x11.ShiftMask | 0x100 | 0x400
	got, err := h.Release(50)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"key 12 false", "key 10 false", "button 1 false", "button 3 false", "key 15 true", "key 15 false"}
	if !slices.Equal(f.events, want) || f.grabbed != 0 {
		t.Errorf("%v grabbed %d", f.events, f.grabbed)
	}
	if !slices.Equal(got, []string{"key 12", "key 10", "button 1", "button 3", "Caps Lock"}) {
		t.Errorf("%v", got)
	}
	// Nothing held: nothing sent.
	h, f = driveHost(t)
	if got, err := h.Release(50); err != nil || len(got) != 0 || len(f.events) != 0 {
		t.Errorf("%v %v %v", got, err, f.events)
	}
}
