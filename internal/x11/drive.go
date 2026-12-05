package x11

import (
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"math/bits"
	"net"
	"strings"
	"syscall"
	"time"
	"unicode"
)

// setup is what the connection setup says about keyboards and images.
type setup struct {
	minKey, maxKey byte
	msbFirst       bool        // image byte order
	bpp            map[int]int // depth -> bits per pixel
	pad            map[int]int // depth -> scanline pad in bits
	rootDepth      int
	masks          [3]uint32 // the root visual's red, green and blue masks
}

func parseSetup(rest []byte, screen int) setup {
	s := setup{bpp: map[int]int{}, pad: map[int]int{}}
	if len(rest) < 32 {
		return s
	}
	s.msbFirst = rest[22] == 1
	s.minKey, s.maxKey = rest[26], rest[27]
	vendor := int(binary.LittleEndian.Uint16(rest[16:]))
	formats := int(rest[21])
	for i := 0; i < formats; i++ {
		o := 32 + (vendor+3)&^3 + 8*i
		if o+3 > len(rest) {
			break
		}
		s.bpp[int(rest[o])], s.pad[int(rest[o])] = int(rest[o+1]), int(rest[o+2])
	}
	if screen+40 > len(rest) {
		return s
	}
	sc := rest[screen:]
	visual := binary.LittleEndian.Uint32(sc[32:])
	s.rootDepth = int(sc[38])
	o := screen + 40
	for d := 0; d < int(sc[39]) && o+8 <= len(rest); d++ {
		n := int(binary.LittleEndian.Uint16(rest[o+2:]))
		o += 8
		for v := 0; v < n && o+24 <= len(rest); v++ {
			if binary.LittleEndian.Uint32(rest[o:]) == visual {
				s.masks = [3]uint32{binary.LittleEndian.Uint32(rest[o+8:]), binary.LittleEndian.Uint32(rest[o+12:]),
					binary.LittleEndian.Uint32(rest[o+16:])}
			}
			o += 24
		}
	}
	return s
}

// QueryExtension reports whether the server has extension name, and its
// major opcode.
func (x *Conn) QueryExtension(name string) (major byte, ok bool, err error) {
	b := []byte{98, 0, 0, 0}
	b = binary.LittleEndian.AppendUint16(b, uint16(len(name)))
	b = append(b, 0, 0)
	b = append(b, name...)
	r, err := x.request(b, true)
	if err != nil {
		return 0, false, err
	}
	return r[9], r[8] == 1, nil
}

// fakeInput sends an XTEST FakeInput event: typ 2/3 key press/release,
// 4/5 button press/release, 6 motion (absolute, on the root).
func (x *Conn) fakeInput(typ, detail byte, rx, ry int) error {
	if x.xtest == 0 {
		major, ok, err := x.QueryExtension("XTEST")
		if err != nil {
			return err
		}
		if !ok {
			return errors.New("the X server has no XTEST extension")
		}
		x.xtest = major
	}
	b := []byte{x.xtest, 2, 9, 0, typ, detail, 0, 0}
	b = binary.LittleEndian.AppendUint32(b, 0) // CurrentTime
	b = binary.LittleEndian.AppendUint32(b, x.root)
	b = append(b, make([]byte, 8)...)
	b = binary.LittleEndian.AppendUint16(b, uint16(int16(rx)))
	b = binary.LittleEndian.AppendUint16(b, uint16(int16(ry)))
	b = append(b, make([]byte, 8)...) // pad, pad, pad, deviceid 0
	_, err := x.request(b, false)
	return err
}

// FakeKey presses (down) or releases keycode code.
func (x *Conn) FakeKey(code byte, down bool) error {
	t := byte(3)
	if down {
		t = 2
	}
	return x.fakeInput(t, code, 0, 0)
}

// FakeButton presses (down) or releases pointer button n.
func (x *Conn) FakeButton(n byte, down bool) error {
	t := byte(5)
	if down {
		t = 4
	}
	return x.fakeInput(t, n, 0, 0)
}

// FakeMotion moves the pointer to px,py on the root window.
func (x *Conn) FakeMotion(px, py int) error { return x.fakeInput(6, 0, px, py) }

// Pointer is where the pointer is on the root window.
func (x *Conn) Pointer() (px, py int, err error) {
	r, err := x.request(windowReq(38, x.root), true)
	if err != nil {
		return 0, 0, err
	}
	return int(int16(binary.LittleEndian.Uint16(r[16:]))), int(int16(binary.LittleEndian.Uint16(r[18:]))), nil
}

// Geometry is w's position on the root window (its inside's top left) and
// its size.
func (x *Conn) Geometry(w uint32) (gx, gy, width, height int, err error) {
	r, err := x.request(windowReq(14, w), true)
	if err != nil {
		return 0, 0, 0, 0, err
	}
	width, height = int(binary.LittleEndian.Uint16(r[16:])), int(binary.LittleEndian.Uint16(r[18:]))
	b := windowReq(40, w)
	b = binary.LittleEndian.AppendUint32(b, x.root)
	b = append(b, 0, 0, 0, 0)
	t, err := x.request(b, true)
	if err != nil {
		return 0, 0, 0, 0, err
	}
	return int(int16(binary.LittleEndian.Uint16(t[12:]))), int(int16(binary.LittleEndian.Uint16(t[14:]))), width, height, nil
}

// Focus is the window with the input focus (0 None, 1 PointerRoot).
func (x *Conn) Focus() (uint32, error) {
	r, err := x.request([]byte{43, 0, 0, 0}, true)
	if err != nil {
		return 0, err
	}
	return binary.LittleEndian.Uint32(r[8:]), nil
}

// SetFocus gives w the input focus.
func (x *Conn) SetFocus(w uint32) error {
	f := []byte{42, 1, 0, 0} // revert to PointerRoot
	f = binary.LittleEndian.AppendUint32(f, w)
	f = binary.LittleEndian.AppendUint32(f, 0)
	if _, err := x.request(f, false); err != nil {
		return err
	}
	return x.Sync()
}

// Parent is w's parent window (0 for the root).
func (x *Conn) Parent(w uint32) (uint32, error) {
	r, err := x.request(windowReq(15, w), true)
	if err != nil {
		return 0, err
	}
	return binary.LittleEndian.Uint32(r[12:]), nil
}

// PID is w's _NET_WM_PID, 0 when it has none.
func (x *Conn) PID(w uint32) int {
	a, err := x.Atom("_NET_WM_PID")
	if err != nil {
		return 0
	}
	f, d, err := x.Property(w, a)
	if err != nil || f != 32 || len(d) < 4 {
		return 0
	}
	return int(binary.LittleEndian.Uint32(d))
}

// maxTitle bounds a window title.
const maxTitle = 200

// Title is w's _NET_WM_NAME, else WM_NAME, with control characters
// dropped and at most 200 characters.
func (x *Conn) Title(w uint32) string {
	var t string
	if a, err := x.Atom("_NET_WM_NAME"); err == nil {
		if _, d, err := x.Property(w, a); err == nil {
			t = string(d)
		}
	}
	if t == "" {
		if _, d, err := x.Property(w, 39); err == nil { // WM_NAME
			t = string(d)
		}
	}
	t = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == unicode.ReplacementChar {
			return -1
		}
		return r
	}, t)
	if r := []rune(t); len(r) > maxTitle {
		t = string(r[:maxTitle]) + "..."
	}
	return t
}

// MaxCapture bounds a capture's width and height (64 MiB of RGBA).
const MaxCapture = 4096

// captureReplyBytes bounds the image data of one GetImage reply, below
// the reply cap.
var captureReplyBytes = 4 * (maxReplyWords - 16)

// Capture reads the rectangle at cx,cy of size w×h of the root window,
// clipped to the screen, as RGBA. The server's TrueColor root visual is
// read at 16, 24 or 32 bits per pixel.
func (x *Conn) Capture(cx, cy, w, h int) (*image.RGBA, error) {
	x0, y0, x1, y1 := max(cx, 0), max(cy, 0), min(cx+w, x.width), min(cy+h, x.height)
	if x1 <= x0 || y1 <= y0 {
		return nil, fmt.Errorf("%dx%d at %d,%d is off the %dx%d screen", w, h, cx, cy, x.width, x.height)
	}
	w, h = x1-x0, y1-y0
	if w > MaxCapture || h > MaxCapture {
		return nil, fmt.Errorf("%dx%d is too large to capture (at most %dx%d)", w, h, MaxCapture, MaxCapture)
	}
	s := x.setup
	bpp, pad := s.bpp[s.rootDepth], s.pad[s.rootDepth]
	if (bpp != 16 && bpp != 24 && bpp != 32) || s.masks[0] == 0 || s.masks[1] == 0 || s.masks[2] == 0 {
		return nil, fmt.Errorf("cannot read the screen's pixel format (depth %d, %d bits per pixel)", s.rootDepth, bpp)
	}
	if pad < 8 {
		pad = 8
	}
	stride := ((w*bpp + pad - 1) / pad) * pad / 8
	rows := max(1, captureReplyBytes/stride)
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y += rows {
		n := min(rows, h-y)
		b := windowReq(73, x.root)
		b[1] = 2 // ZPixmap
		b = binary.LittleEndian.AppendUint16(b, uint16(x0))
		b = binary.LittleEndian.AppendUint16(b, uint16(y0+y))
		b = binary.LittleEndian.AppendUint16(b, uint16(w))
		b = binary.LittleEndian.AppendUint16(b, uint16(n))
		b = binary.LittleEndian.AppendUint32(b, 0xffffffff)
		r, err := x.request(b, true)
		if err != nil {
			return nil, err
		}
		data := r[32:]
		if len(data) < stride*n {
			return nil, errors.New("GetImage: short reply")
		}
		for j := 0; j < n; j++ {
			row := data[j*stride:]
			for i := 0; i < w; i++ {
				p := pixel(row[i*bpp/8:], bpp/8, s.msbFirst)
				o := img.PixOffset(i, y+j)
				img.Pix[o], img.Pix[o+1], img.Pix[o+2], img.Pix[o+3] = channel(p, s.masks[0]), channel(p, s.masks[1]),
					channel(p, s.masks[2]), 255
			}
		}
	}
	return img, nil
}

func pixel(b []byte, n int, msb bool) uint32 {
	var p uint32
	for k := 0; k < n; k++ {
		if msb {
			p = p<<8 | uint32(b[k])
		} else {
			p |= uint32(b[k]) << (8 * k)
		}
	}
	return p
}

// channel scales p's bits under mask to 0..255.
func channel(p, mask uint32) byte {
	shift := bits.TrailingZeros32(mask)
	width := bits.OnesCount32(mask)
	v := (p & mask) >> shift
	switch {
	case width >= 8:
		return byte(v >> (width - 8))
	default:
		return byte(v * 255 / (1<<width - 1))
	}
}

// Keymap is the server's keyboard mapping: keysyms by keycode, the first
// two of each (unshifted, shifted).
type Keymap struct {
	min  byte
	per  int
	syms []uint32
}

// Keymap reads the keyboard mapping.
func (x *Conn) Keymap() (*Keymap, error) {
	s := x.setup
	if s.maxKey < s.minKey || s.minKey == 0 {
		return nil, errors.New("the X server reports no keycodes")
	}
	count := int(s.maxKey) - int(s.minKey) + 1
	r, err := x.request([]byte{101, 0, 0, 0, s.minKey, byte(count), 0, 0}, true)
	if err != nil {
		return nil, err
	}
	per := int(r[1])
	if per == 0 || len(r) < 32+4*per*count {
		return nil, errors.New("GetKeyboardMapping: short reply")
	}
	k := &Keymap{min: s.minKey, per: per, syms: make([]uint32, per*count)}
	for i := range k.syms {
		k.syms[i] = binary.LittleEndian.Uint32(r[32+4*i:])
	}
	return k, nil
}

// Lookup finds the keycode that types keysym sym, and whether Shift is
// needed for it.
func (k *Keymap) Lookup(sym uint32) (code byte, shift bool, ok bool) {
	n := len(k.syms) / k.per
	for level := 0; level < min(2, k.per); level++ {
		for i := 0; i < n; i++ {
			if k.syms[i*k.per+level] == sym {
				return k.min + byte(i), level == 1, true
			}
		}
	}
	// A keycode listing only the lower case of a letter types the upper
	// case with Shift.
	if r := rune(sym); sym < 0x100 && unicode.IsUpper(r) {
		if c, s, ok := k.Lookup(uint32(unicode.ToLower(r))); ok && !s && (k.per < 2 || k.syms[int(c-k.min)*k.per+1] == 0) {
			return c, true, true
		}
	}
	return 0, false, false
}

// KeysymFor is the keysym that types r: Latin-1 characters are their own
// keysym, newline and tab are Return and Tab, a few others have legacy
// keysyms, and the rest Unicode keysyms. ok is false for control
// characters.
func KeysymFor(r rune) (uint32, bool) {
	switch {
	case r == '\n':
		return 0xff0d, true
	case r == '\t':
		return 0xff09, true
	case r >= 0x20 && r <= 0x7e, r >= 0xa0 && r <= 0xff:
		return uint32(r), true
	case r == '€':
		return 0x20ac, true // EuroSign
	case r > 0xff && unicode.IsPrint(r) && r <= 0x10ffff:
		return 0x1000000 | uint32(r), true
	}
	return 0, false
}

var namedKeys = map[string]uint32{
	"return": 0xff0d, "enter": 0xff0d, "tab": 0xff09, "escape": 0xff1b, "esc": 0xff1b, "backspace": 0xff08,
	"delete": 0xffff, "insert": 0xff63, "home": 0xff50, "end": 0xff57, "left": 0xff51, "up": 0xff52,
	"right": 0xff53, "down": 0xff54, "page_up": 0xff55, "prior": 0xff55, "pageup": 0xff55, "page_down": 0xff56,
	"next": 0xff56, "pagedown": 0xff56, "space": 0x20, "plus": '+', "caps_lock": 0xffe5, "capslock": 0xffe5, "menu": 0xff67,
	"shift": 0xffe1, "shift_l": 0xffe1, "ctrl": 0xffe3, "control": 0xffe3, "control_l": 0xffe3,
	"alt": 0xffe9, "alt_l": 0xffe9, "super": 0xffeb, "super_l": 0xffeb, "win": 0xffeb,
}

// KeysymNamed is the keysym of a key name as xdotool takes it (Return,
// ctrl, F5, Page_Down, plus; case does not matter, except for a single
// character, which is that character: A is Shift+a).
func KeysymNamed(name string) (uint32, bool) {
	if r := []rune(name); len(r) == 1 {
		return KeysymFor(r[0])
	}
	l := strings.ToLower(name)
	if s, ok := namedKeys[l]; ok {
		return s, true
	}
	var n int
	if _, err := fmt.Sscanf(l, "f%d", &n); err == nil && n >= 1 && n <= 12 && l == fmt.Sprintf("f%d", n) {
		return 0xffbe + uint32(n-1), true
	}
	return 0, false
}

// NewKeymap is a keyboard mapping with per keysyms for each keycode from
// first on (for tests of its users).
func NewKeymap(first byte, per int, syms []uint32) *Keymap {
	return &Keymap{min: first, per: per, syms: syms}
}

// GrabServer stops the server from handling any other client's requests
// until UngrabServer, so that what was checked stays true while input is
// sent.
func (x *Conn) GrabServer() error {
	_, err := x.request([]byte{36, 0, 0, 0}, false)
	return err
}

// UngrabServer lets the other clients in again.
func (x *Conn) UngrabServer() error {
	_, err := x.request([]byte{37, 0, 0, 0}, false)
	return err
}

// Modifier and button bits of PointerState.
const (
	ShiftMask   = 1 << 0
	LockMask    = 1 << 1 // Caps Lock
	ControlMask = 1 << 2
	Mod1Mask    = 1 << 3 // Alt
	Mod2Mask    = 1 << 4 // Num Lock, usually
	Mod3Mask    = 1 << 5
	Mod4Mask    = 1 << 6 // Super
	Mod5Mask    = 1 << 7 // AltGr, usually
	ButtonsMask = 0x1f00
)

// PointerState is the modifier keys and pointer buttons held down now.
func (x *Conn) PointerState() (uint16, error) {
	r, err := x.request(windowReq(38, x.root), true)
	if err != nil {
		return 0, err
	}
	return binary.LittleEndian.Uint16(r[24:]), nil
}

// Activate puts w on top: a ConfigureWindow to raise it (which a window
// manager receives as a request) and _NET_ACTIVE_WINDOW to the root, as a
// pager asks a window manager to raise and focus a window.
func (x *Conn) Activate(w uint32) error {
	b := windowReq(12, w)
	b = binary.LittleEndian.AppendUint16(b, 0x40) // stack-mode
	b = append(b, 0, 0)
	b = binary.LittleEndian.AppendUint32(b, 0) // Above
	if _, err := x.request(b, false); err != nil {
		return err
	}
	active, err := x.Atom("_NET_ACTIVE_WINDOW")
	if err != nil {
		return err
	}
	m := []byte{25, 0, 0, 0}
	m = binary.LittleEndian.AppendUint32(m, x.root)
	m = binary.LittleEndian.AppendUint32(m, 0x180000) // SubstructureNotify|SubstructureRedirect
	ev := []byte{33, 32, 0, 0}
	ev = binary.LittleEndian.AppendUint32(ev, w)
	ev = binary.LittleEndian.AppendUint32(ev, active)
	for _, d := range []uint32{2, 0, 0, 0, 0} { // source: a pager
		ev = binary.LittleEndian.AppendUint32(ev, d)
	}
	if _, err := x.request(append(m, ev...), false); err != nil {
		return err
	}
	return x.Sync()
}

// PeerPID is the pid of the process listening on the Unix socket addr
// (SO_PEERCRED), with its uid.
func PeerPID(addr string) (pid, uid int, err error) {
	c, err := net.DialTimeout("unix", addr, 2*time.Second)
	if err != nil {
		return 0, 0, err
	}
	defer c.Close()
	raw, err := c.(*net.UnixConn).SyscallConn()
	if err != nil {
		return 0, 0, err
	}
	var cred *syscall.Ucred
	var serr error
	if err := raw.Control(func(fd uintptr) {
		cred, serr = syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
	}); err != nil {
		return 0, 0, err
	}
	if serr != nil {
		return 0, 0, serr
	}
	return int(cred.Pid), int(cred.Uid), nil
}

// ServerPID is the pid of the X server listening on display n, 0 when
// none answers. Its socket file and its abstract socket must name the
// same process (either alone will do): two servers on one number cannot
// be told apart, and are refused.
func ServerPID(n int) (int, error) {
	return serverPID([]string{fmt.Sprintf("%s/X%d", SocketDir, n), fmt.Sprintf("@%s/X%d", SocketDir, n)}, PeerPID)
}

func serverPID(addrs []string, peer func(string) (int, int, error)) (int, error) {
	pid := 0
	for _, a := range addrs {
		p, _, err := peer(a)
		if err != nil {
			continue
		}
		if pid != 0 && p != pid {
			return 0, fmt.Errorf("its sockets are held by two processes, pids %d and %d (%s)", pid, p, strings.Join(addrs, ", "))
		}
		pid = p
	}
	return pid, nil
}

// KeysDown are the keycodes held down now (QueryKeymap).
func (x *Conn) KeysDown() ([]byte, error) {
	r, err := x.request([]byte{44, 0, 0, 0}, true)
	if err != nil {
		return nil, err
	}
	if len(r) < 40 {
		return nil, errors.New("short QueryKeymap reply")
	}
	var out []byte
	for i, b := range r[8:40] {
		for bit := 0; bit < 8; bit++ {
			if b&(1<<bit) != 0 {
				out = append(out, byte(i*8+bit))
			}
		}
	}
	return out, nil
}
