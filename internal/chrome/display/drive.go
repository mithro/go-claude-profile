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
	GrabServer() error
	UngrabServer() error
	PointerState() (uint16, error)
	KeysDown() ([]byte, error)
	Activate(w uint32) error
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

// raiseWait is how long a window manager gets to restack a window that
// was asked to come to the top, in steps of raiseStep.
const (
	raiseStep  = 50 * time.Millisecond
	raiseTries = 10
)

// covering is the first window of another client above t that overlaps
// it, in ws (topmost first).
func covering(ws []Window, t Window) (Window, bool) {
	for _, w := range ws {
		if w.frame == t.frame {
			break
		}
		if w.PID != t.PID && w.fx < t.fx+t.fw && t.fx < w.fx+w.fw && w.fy < t.fy+t.fh && t.fy < w.fy+w.fh {
			return w, true
		}
	}
	return Window{}, false
}

// Screenshot captures nested display n, or with window only Chrome pid's
// topmost window. That window is raised first; with window, it is
// captured only once no other client's window covers any of it, under a
// server grab so that nothing moves over it meanwhile.
func (h *Host) Screenshot(n, pid int, window bool) (img *image.RGBA, err error) {
	err = h.withScreen(n, func(s Screen) error {
		t, err := top(s, pid)
		if err != nil {
			return err
		}
		if err := s.Activate(t.ID); err != nil {
			return err
		}
		if !window {
			h.Sleep(raiseStep)
			w, ht := s.Size()
			img, err = s.Capture(0, 0, w, ht)
			return err
		}
		var over Window
		for try := 0; try < raiseTries; try++ {
			if try > 0 {
				h.Sleep(raiseStep)
			}
			if err := s.GrabServer(); err != nil {
				return err
			}
			img, over, err = captureUncovered(s, pid)
			if uerr := ungrab(s); err == nil {
				err = uerr
			}
			if err != nil || img != nil {
				return err
			}
		}
		return fmt.Errorf("this Chrome's window stays covered by another client's window (pid %d, %q); not captured",
			over.PID, over.Title)
	})
	return img, err
}

// captureUncovered captures Chrome pid's topmost window, or returns the
// window that covers it.
func captureUncovered(s Screen, pid int) (*image.RGBA, Window, error) {
	ws, err := topLevels(s)
	if err != nil {
		return nil, Window{}, err
	}
	i := slices.IndexFunc(ws, func(w Window) bool { return w.PID == pid })
	if i < 0 {
		return nil, Window{}, fmt.Errorf("Chrome (pid %d) has no window on the nested display", pid)
	}
	if w, ok := covering(ws, ws[i]); ok {
		return nil, w, nil
	}
	t := ws[i]
	img, err := s.Capture(t.X, t.Y, t.W, t.H)
	return img, Window{}, err
}

func ungrab(s Screen) error {
	if err := s.UngrabServer(); err != nil {
		return err
	}
	return s.Sync()
}

// heldNames names the modifier bits that change what a key or a click
// does. Num Lock (Mod2) does not matter for the keys typed.
var heldNames = []struct {
	bit  uint16
	name string
}{
	{x11.ShiftMask, "Shift"}, {x11.LockMask, "Caps Lock"}, {x11.ControlMask, "Control"}, {x11.Mod1Mask, "Alt"},
	{x11.Mod3Mask, "Mod3"}, {x11.Mod4Mask, "Super"}, {x11.Mod5Mask, "AltGr"},
}

// notHeld refuses when a modifier is held, Caps Lock is on or a pointer
// button is down on the nested display (someone using a viewer, or keys
// left down): what is sent would arrive changed.
func notHeld(s Screen) error {
	m, err := s.PointerState()
	if err != nil {
		return err
	}
	var on []string
	for _, h := range heldNames {
		if m&h.bit != 0 {
			on = append(on, h.name)
		}
	}
	if m&x11.ButtonsMask != 0 {
		on = append(on, "a pointer button")
	}
	if len(on) > 0 {
		return fmt.Errorf("%s is held down (or on) on the nested display; nothing more was sent. "+
			"`claude-chrome release NAME` lets go of every key and button there and turns Caps Lock off", strings.Join(on, ", "))
	}
	return nil
}

// driver sends input to one connection, keeping track of the keys and
// buttons it holds down so that they are released if anything fails.
type driver struct {
	s       Screen
	keys    []byte
	buttons []byte
}

func (d *driver) key(code byte, down bool) error {
	if err := d.s.FakeKey(code, down); err != nil {
		return err
	}
	if down {
		d.keys = append(d.keys, code)
	} else if i := slices.Index(d.keys, code); i >= 0 {
		d.keys = slices.Delete(d.keys, i, i+1)
	}
	return nil
}

func (d *driver) button(n byte, down bool) error {
	if err := d.s.FakeButton(n, down); err != nil {
		return err
	}
	if down {
		d.buttons = append(d.buttons, n)
	} else if i := slices.Index(d.buttons, n); i >= 0 {
		d.buttons = slices.Delete(d.buttons, i, i+1)
	}
	return nil
}

// grabbed runs check and then send with the server grabbed, so that no
// other client (a window popping up, a focus change) gets in between.
func (d *driver) grabbed(check, send func() error) error {
	if err := d.s.GrabServer(); err != nil {
		return err
	}
	err := check()
	if err == nil {
		err = send()
	}
	if uerr := ungrab(d.s); err == nil {
		err = uerr
	}
	return err
}

// drive runs f with a driver on nested display n, after checking that no
// modifier or button is held. Should f fail with keys or buttons down,
// they are released on a new connection (the old one may be broken).
func (h *Host) drive(n int, f func(s Screen, d *driver) error) error {
	var d *driver
	err := h.withScreen(n, func(s Screen) error {
		if err := notHeld(s); err != nil {
			return err
		}
		d = &driver{s: s}
		return f(s, d)
	})
	if err != nil && d != nil && (len(d.keys) > 0 || len(d.buttons) > 0) {
		if rerr := h.withScreen(n, func(s Screen) error {
			for i := len(d.keys) - 1; i >= 0; i-- {
				s.FakeKey(d.keys[i], false)
			}
			for _, b := range d.buttons {
				s.FakeButton(b, false)
			}
			return s.Sync()
		}); rerr != nil {
			err = fmt.Errorf("%w (and releasing the keys held down failed: %v)", err, rerr)
		}
	}
	return err
}

// Click clicks pointer button at x,y of nested display n (with relative,
// of Chrome pid's topmost window). The point must be on one of that
// Chrome's windows, which then gets the input focus: a click never lands
// on another client. The check and the click run under one server grab.
func (h *Host) Click(n, pid, x, y, button int, relative bool) error {
	if button < 1 || button > 9 {
		return fmt.Errorf("there is no pointer button %d (1 left, 2 middle, 3 right, 4/5 wheel)", button)
	}
	return h.drive(n, func(s Screen, d *driver) error {
		var target uint32
		check := func() error {
			if err := notHeld(s); err != nil {
				return err
			}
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
				return fmt.Errorf("%d,%d is on another client's window (pid %d, %q), not this Chrome's; not clicked",
					x, y, w.PID, w.Title)
			}
			target = ws[i].ID
			return nil
		}
		if err := d.grabbed(check, func() error {
			for _, f := range []func() error{
				func() error { return s.SetFocus(target) },
				func() error { return s.FakeMotion(x, y) },
				func() error { return d.button(byte(button), true) },
				func() error { return d.button(byte(button), false) },
			} {
				if err := f(); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			return err
		}
		return h.buttonUp(s, button)
	})
}

// buttonWait bounds, and buttonStep paces, Click's wait for its button to
// show as up.
const (
	buttonWait = 2 * time.Second
	buttonStep = 2 * time.Millisecond
)

// buttonUp returns once the display shows pointer button up. A window
// manager that grabs clicks synchronously (openbox, to focus and raise)
// freezes the pointer at the press until it answers, which it cannot do
// while Click holds the server; the release waits behind the press, and
// until then the display reports the button down, which notHeld would
// refuse the next command for. Buttons above 5 have no bit to read.
func (h *Host) buttonUp(s Screen, button int) error {
	if button > 5 {
		return nil
	}
	for waited := time.Duration(0); ; waited += buttonStep {
		m, err := s.PointerState()
		if err != nil {
			return err
		}
		if m&(0x80<<button) == 0 {
			return nil
		}
		if waited >= buttonWait {
			return fmt.Errorf("pointer button %d was pressed and released, but after %v the nested display still shows it down: "+
				"its window manager has not passed the press on (is it stopped?), and the click reaches the window only when it does; "+
				"nothing more was sent", button, buttonWait)
		}
		h.Sleep(buttonStep)
	}
}

// hasFocus is whether one of Chrome pid's windows has the keyboard focus.
func hasFocus(s Screen, pid int) (bool, error) {
	f, err := s.Focus()
	if err != nil {
		return false, err
	}
	if f <= 1 {
		return false, nil
	}
	if _, p := client(s, f, 2); p == pid {
		return true, nil
	}
	for w, d := f, 0; w > 1 && w != s.Root() && d < 16; d++ {
		if s.PID(w) == pid {
			return true, nil
		}
		if w, err = s.Parent(w); err != nil {
			break
		}
	}
	return false, nil
}

// focusChrome gives Chrome pid the keyboard, unless one of its windows
// has it already (a dialog the agent clicked, say).
func focusChrome(s Screen, pid int) error {
	if ok, err := hasFocus(s, pid); ok || err != nil {
		return err
	}
	t, err := top(s, pid)
	if err != nil {
		return err
	}
	if err := s.SetFocus(t.ID); err != nil {
		return err
	}
	return s.Sync()
}

// focusMoved is the error when Chrome pid lost the keyboard focus after
// done of total key presses.
func focusMoved(done, total int, what string) error {
	return fmt.Errorf("the keyboard focus moved away from this Chrome after %d of %d %s; nothing more was sent",
		done, total, what)
}

type stroke struct {
	code  byte
	shift bool
}

// Type types text into Chrome pid on nested display n. Every character is
// looked up first: text with one the keyboard cannot type is refused
// before any key is pressed. Each character is sent under a server grab
// after checking that this Chrome still has the focus; the first time it
// has not, typing stops.
func (h *Host) Type(n, pid int, text string) error {
	if r := []rune(text); len(r) > MaxType {
		return fmt.Errorf("the text has %d characters; at most %d are typed at once", len(r), MaxType)
	}
	return h.drive(n, func(s Screen, d *driver) error {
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
		for i, k := range plan {
			check := func() error {
				if ok, err := hasFocus(s, pid); !ok || err != nil {
					return orElse(err, focusMoved(i, len(plan), "characters"))
				}
				if err := notHeld(s); err != nil {
					return fmt.Errorf("after %d of %d characters: %w", i, len(plan), err)
				}
				return nil
			}
			if err := d.grabbed(check, func() error { return press(d, shift, k) }); err != nil {
				return err
			}
			h.Sleep(8 * time.Millisecond)
		}
		return nil
	})
}

// orElse is err, or else alt.
func orElse(err, alt error) error {
	if err != nil {
		return err
	}
	return alt
}

func press(d *driver, shift byte, k stroke) error {
	steps := []func() error{
		func() error { return d.key(k.code, true) },
		func() error { return d.key(k.code, false) },
	}
	if k.shift {
		steps = append([]func() error{func() error { return d.key(shift, true) }}, steps...)
		steps = append(steps, func() error { return d.key(shift, false) })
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
			return nil, fmt.Errorf("%q is not a key combination (as ctrl+l, shift+Tab, Return; plus for +)", spec)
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
			if !slices.Contains(codes, s) {
				codes = append(codes, s)
			}
		}
		codes = append(codes, code)
	}
	return codes, nil
}

// Keys presses each key combination (ctrl+l, Return, ...) in Chrome pid
// on nested display n, in turn; all are checked before the first. Each
// combination is sent under a server grab after checking that this Chrome
// still has the focus; the first time it has not, nothing more is sent.
func (h *Host) Keys(n, pid int, combos []string) error {
	if len(combos) == 0 {
		return errors.New("no keys given")
	}
	return h.drive(n, func(s Screen, d *driver) error {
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
		for i, codes := range plans {
			check := func() error {
				if ok, err := hasFocus(s, pid); !ok || err != nil {
					return orElse(err, focusMoved(i, len(plans), "key combinations"))
				}
				if err := notHeld(s); err != nil {
					return fmt.Errorf("after %d of %d key combinations: %w", i, len(plans), err)
				}
				return nil
			}
			send := func() error {
				for _, c := range codes {
					if err := d.key(c, true); err != nil {
						return err
					}
				}
				for j := len(codes) - 1; j >= 0; j-- {
					if err := d.key(codes[j], false); err != nil {
						return err
					}
				}
				return nil
			}
			if err := d.grabbed(check, send); err != nil {
				return err
			}
			h.Sleep(50 * time.Millisecond)
		}
		return nil
	})
}

// Release lets go of every key and pointer button held down on nested
// display n and turns Caps Lock off, under a server grab; it returns what
// it released. It is what clears notHeld's refusal (which it does not
// apply itself).
func (h *Host) Release(n int) (released []string, err error) {
	err = h.withScreen(n, func(s Screen) error {
		if err := s.GrabServer(); err != nil {
			return err
		}
		err := release(s, &released)
		if uerr := ungrab(s); err == nil {
			err = uerr
		}
		return err
	})
	return released, err
}

func release(s Screen, released *[]string) error {
	down, err := s.KeysDown()
	if err != nil {
		return err
	}
	for i := len(down) - 1; i >= 0; i-- {
		if err := s.FakeKey(down[i], false); err != nil {
			return err
		}
		*released = append(*released, fmt.Sprintf("key %d", down[i]))
	}
	m, err := s.PointerState()
	if err != nil {
		return err
	}
	for b := 1; b <= 5; b++ {
		if m&(0x80<<b) != 0 {
			if err := s.FakeButton(byte(b), false); err != nil {
				return err
			}
			*released = append(*released, fmt.Sprintf("button %d", b))
		}
	}
	if m&x11.LockMask != 0 {
		km, err := s.Keymap()
		if err != nil {
			return err
		}
		caps, _, ok := km.Lookup(0xffe5)
		if !ok {
			return errors.New("Caps Lock is on, and the nested display's keyboard has no Caps_Lock key to turn it off")
		}
		if err := s.FakeKey(caps, true); err != nil {
			return err
		}
		if err := s.FakeKey(caps, false); err != nil {
			return err
		}
		*released = append(*released, "Caps Lock")
	}
	return nil
}
