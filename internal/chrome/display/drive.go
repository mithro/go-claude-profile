package display

import (
	"errors"
	"fmt"
	"image"
	"slices"
	"strings"
	"time"

	"github.com/mithro/go-claude-profile/internal/x11"
)

// Screen is the part of an X connection that driving a Chrome uses;
// *x11.Conn is one.
type Screen interface {
	Root() uint32
	Size() (int, int)
	Close() error
	Sync() error
	Children(w uint32) ([]uint32, error)
	Parent(w uint32) (uint32, error)
	MapState(w uint32) (int, error)
	PID(w uint32) int
	Title(w uint32) string
	Geometry(w uint32) (x, y, width, height int, err error)
	Focus() (uint32, error)
	SetFocus(w uint32) error
	FakeKey(code byte, down bool) error
	FakeButton(n byte, down bool) error
	FakeMotion(x, y int) error
	Keymap() (*x11.Keymap, error)
	Capture(x, y, w, h int) (*image.RGBA, error)
}

// Window is one viewable top-level window of a nested display.
type Window struct {
	ID         uint32 // the client's window (inside a window manager's frame)
	PID        int
	X, Y, W, H int
	Title      string
	frame      uint32
	fx, fy     int // the frame's area, which a click lands in
	fw, fh     int
}

// MaxType bounds the text one type command sends.
const MaxType = 4096

func (h *Host) screen(n int) (Screen, error) {
	if h.Screen != nil {
		return h.Screen(n)
	}
	c, err := h.nested(n)
	if err != nil {
		return nil, err
	}
	return c, nil
}

// withScreen runs f on a connection to nested display n.
func (h *Host) withScreen(n int, f func(s Screen) error) error {
	s, err := h.screen(n)
	if err != nil {
		return fmt.Errorf("cannot connect to the nested display :%d: %w", n, err)
	}
	defer s.Close()
	return f(s)
}

// client is the window in w's subtree (w first, two levels down) that
// carries _NET_WM_PID: w itself, or the client inside a frame.
func client(s Screen, w uint32, depth int) (uint32, int) {
	if pid := s.PID(w); pid != 0 {
		return w, pid
	}
	if depth == 0 {
		return w, 0
	}
	kids, _ := s.Children(w)
	for i := len(kids) - 1; i >= 0; i-- {
		if c, pid := client(s, kids[i], depth-1); pid != 0 {
			return c, pid
		}
	}
	return w, 0
}

// topLevels are the viewable windows on the root, topmost first.
func topLevels(s Screen) ([]Window, error) {
	kids, err := s.Children(s.Root())
	if err != nil {
		return nil, err
	}
	var out []Window
	for i := len(kids) - 1; i >= 0; i-- {
		f := kids[i]
		if st, err := s.MapState(f); err != nil || st != x11.Viewable {
			continue
		}
		fx, fy, fw, fh, err := s.Geometry(f)
		if err != nil {
			continue // gone meanwhile
		}
		c, pid := client(s, f, 2)
		w := Window{ID: c, PID: pid, frame: f, fx: fx, fy: fy, fw: fw, fh: fh, X: fx, Y: fy, W: fw, H: fh}
		if c != f {
			if x, y, cw, ch, err := s.Geometry(c); err == nil {
				w.X, w.Y, w.W, w.H = x, y, cw, ch
			}
		}
		w.Title = s.Title(c)
		out = append(out, w)
	}
	return out, nil
}

// ListWindows lists nested display n's viewable top-level windows,
// topmost first.
func (h *Host) ListWindows(n int) (ws []Window, err error) {
	err = h.withScreen(n, func(s Screen) error {
		ws, err = topLevels(s)
		return err
	})
	return ws, err
}

// top is Chrome pid's topmost viewable window.
func top(s Screen, pid int) (Window, error) {
	ws, err := topLevels(s)
	if err != nil {
		return Window{}, err
	}
	for _, w := range ws {
		if w.PID == pid {
			return w, nil
		}
	}
	return Window{}, fmt.Errorf("Chrome (pid %d) has no window on the nested display", pid)
}

// Screenshot captures nested display n, or with window only Chrome pid's
// topmost window.
func (h *Host) Screenshot(n, pid int, window bool) (img *image.RGBA, err error) {
	err = h.withScreen(n, func(s Screen) error {
		x, y := 0, 0
		w, ht := s.Size()
		if window {
			t, err := top(s, pid)
			if err != nil {
				return err
			}
			x, y, w, ht = t.X, t.Y, t.W, t.H
		}
		img, err = s.Capture(x, y, w, ht)
		return err
	})
	return img, err
}

// Click clicks pointer button at x,y of nested display n (with relative,
// of Chrome pid's topmost window). The point must be on one of that
// Chrome's windows, which then gets the input focus: a click never lands
// on another client.
func (h *Host) Click(n, pid, x, y, button int, relative bool) error {
	if button < 1 || button > 9 {
		return fmt.Errorf("there is no pointer button %d (1 left, 2 middle, 3 right, 4/5 wheel)", button)
	}
	return h.withScreen(n, func(s Screen) error {
		if relative {
			t, err := top(s, pid)
			if err != nil {
				return err
			}
			x, y = x+t.X, y+t.Y
		}
		sw, sh := s.Size()
		if x < 0 || y < 0 || x >= sw || y >= sh {
			return fmt.Errorf("%d,%d is off the %dx%d nested display", x, y, sw, sh)
		}
		ws, err := topLevels(s)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(ws, func(w Window) bool {
			return x >= w.fx && y >= w.fy && x < w.fx+w.fw && y < w.fy+w.fh
		})
		if i < 0 {
			return fmt.Errorf("there is no window at %d,%d; `claude-chrome windows` lists them", x, y)
		}
		if w := ws[i]; w.PID != pid {
			return fmt.Errorf("%d,%d is on another client's window (pid %d, %q), not this Chrome's; not clicked", x, y,
				w.PID, w.Title)
		}
		if err := s.SetFocus(ws[i].ID); err != nil {
			return err
		}
		for _, f := range []func() error{
			func() error { return s.FakeMotion(x, y) },
			func() error { return s.FakeButton(byte(button), true) },
			func() error { return s.FakeButton(byte(button), false) },
		} {
			if err := f(); err != nil {
				return err
			}
		}
		return s.Sync()
	})
}

// focusChrome gives Chrome pid the keyboard, unless one of its windows
// has it already (a dialog the agent clicked, say).
func focusChrome(s Screen, pid int) error {
	f, err := s.Focus()
	if err != nil {
		return err
	}
	if f > 1 {
		if _, p := client(s, f, 2); p == pid {
			return nil
		}
		for w, d := f, 0; w > 1 && w != s.Root() && d < 16; d++ {
			if s.PID(w) == pid {
				return nil
			}
			if w, err = s.Parent(w); err != nil {
				break
			}
		}
	}
	t, err := top(s, pid)
	if err != nil {
		return err
	}
	return s.SetFocus(t.ID)
}

type stroke struct {
	code  byte
	shift bool
}

// Type types text into Chrome pid on nested display n. Every character is
// looked up first: text with one the keyboard cannot type is refused
// before any key is pressed.
func (h *Host) Type(n, pid int, text string) error {
	if r := []rune(text); len(r) > MaxType {
		return fmt.Errorf("the text has %d characters; at most %d are typed at once", len(r), MaxType)
	}
	return h.withScreen(n, func(s Screen) error {
		km, err := s.Keymap()
		if err != nil {
			return err
		}
		shift, _, ok := km.Lookup(0xffe1)
		var plan []stroke
		var bad []string
		for _, r := range text {
			sym, sok := x11.KeysymFor(r)
			code, sh, kok := km.Lookup(sym)
			if !sok || !kok || (sh && !ok) {
				if q := fmt.Sprintf("%q", r); !slices.Contains(bad, q) {
					bad = append(bad, q)
				}
				continue
			}
			plan = append(plan, stroke{code, sh})
		}
		if len(bad) > 0 {
			return fmt.Errorf("the nested display's keyboard cannot type %s; nothing was typed", strings.Join(bad, ", "))
		}
		if err := focusChrome(s, pid); err != nil {
			return err
		}
		for _, k := range plan {
			if err := press(s, shift, k); err != nil {
				return err
			}
			if err := s.Sync(); err != nil {
				return err
			}
			h.Sleep(8 * time.Millisecond)
		}
		return nil
	})
}

func press(s Screen, shift byte, k stroke) error {
	steps := []func() error{
		func() error { return s.FakeKey(k.code, true) },
		func() error { return s.FakeKey(k.code, false) },
	}
	if k.shift {
		steps = append([]func() error{func() error { return s.FakeKey(shift, true) }}, steps...)
		steps = append(steps, func() error { return s.FakeKey(shift, false) })
	}
	for _, f := range steps {
		if err := f(); err != nil {
			return err
		}
	}
	return nil
}

var modifiers = map[string]bool{"ctrl": true, "control": true, "shift": true, "alt": true, "super": true, "win": true}

// combo is one key with modifiers held: keycodes, modifiers first.
func combo(km *x11.Keymap, spec string) ([]byte, error) {
	parts := strings.Split(spec, "+")
	var codes []byte
	for i, p := range parts {
		last := i == len(parts)-1
		if p == "" || (!last && !modifiers[strings.ToLower(p)]) {
			return nil, fmt.Errorf("%q is not a key combination (as ctrl+l, shift+Tab, Return)", spec)
		}
		sym, ok := x11.KeysymNamed(p)
		if !ok {
			return nil, fmt.Errorf("%q: there is no key named %q", spec, p)
		}
		code, sh, ok := km.Lookup(sym)
		if !ok {
			return nil, fmt.Errorf("%q: the nested display's keyboard has no %s key", spec, p)
		}
		if sh && last {
			s, _, ok := km.Lookup(0xffe1)
			if !ok {
				return nil, fmt.Errorf("%q: the nested display's keyboard has no Shift key", spec)
			}
			codes = append(codes, s)
		}
		codes = append(codes, code)
	}
	return codes, nil
}

// Keys presses each key combination (ctrl+l, Return, ...) in Chrome pid
// on nested display n, in turn; all are checked before the first.
func (h *Host) Keys(n, pid int, combos []string) error {
	if len(combos) == 0 {
		return errors.New("no keys given")
	}
	return h.withScreen(n, func(s Screen) error {
		km, err := s.Keymap()
		if err != nil {
			return err
		}
		var plans [][]byte
		for _, c := range combos {
			codes, err := combo(km, c)
			if err != nil {
				return err
			}
			plans = append(plans, codes)
		}
		if err := focusChrome(s, pid); err != nil {
			return err
		}
		for _, codes := range plans {
			for _, c := range codes {
				if err := s.FakeKey(c, true); err != nil {
					return err
				}
			}
			for i := len(codes) - 1; i >= 0; i-- {
				if err := s.FakeKey(codes[i], false); err != nil {
					return err
				}
			}
			if err := s.Sync(); err != nil {
				return err
			}
			h.Sleep(50 * time.Millisecond)
		}
		return nil
	})
}
