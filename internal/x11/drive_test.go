package x11

import (
	"encoding/binary"
	"errors"
	"image/color"
	"slices"
	"strings"
	"testing"
)

// testSetup is a connection setup reply's data: a w×h screen with root 1,
// keycodes 8 to 11, one pixmap format (depth 24, 32 bits per pixel) and a
// TrueColor root visual 0x21 with masks ff0000/ff00/ff.
func testSetup(w, h int) []byte {
	b := make([]byte, 32)
	b[20], b[21] = 1, 1 // screens, formats
	b[22] = 0           // LSBFirst
	b[26], b[27] = 8, 11
	b = append(b, 24, 32, 32, 0, 0, 0, 0, 0) // format
	s := make([]byte, 40)
	binary.LittleEndian.PutUint32(s, 1)
	binary.LittleEndian.PutUint16(s[20:], uint16(w))
	binary.LittleEndian.PutUint16(s[22:], uint16(h))
	binary.LittleEndian.PutUint32(s[32:], 0x21)
	s[38], s[39] = 24, 1
	b = append(b, s...)
	d := []byte{24, 0, 1, 0, 0, 0, 0, 0}
	v := make([]byte, 24)
	binary.LittleEndian.PutUint32(v, 0x21)
	v[4] = 4 // TrueColor
	binary.LittleEndian.PutUint32(v[8:], 0xff0000)
	binary.LittleEndian.PutUint32(v[12:], 0xff00)
	binary.LittleEndian.PutUint32(v[16:], 0xff)
	return append(append(b, d...), v...)
}

func reply(seq uint16, data []byte, extra []byte) []byte {
	r := make([]byte, 32)
	r[0] = 1
	binary.LittleEndian.PutUint16(r[2:], seq)
	binary.LittleEndian.PutUint32(r[4:], uint32(len(extra)/4))
	copy(r[1:2], data[:1])
	copy(r[8:], data[1:])
	return append(r, extra...)
}

// driveServer answers QueryExtension (XTEST at 140), GetKeyboardMapping,
// GetImage (pixel x,y is BGRX of r=x g=y b=7), GetGeometry and
// TranslateCoordinates (window 10 at 5,6 size 30x40), QueryPointer.
func driveServer() *fakeServer {
	f := &fakeServer{setup: testSetup(4, 3)}
	var images [][4]int
	f.handle = func(req []byte, seq uint16) []byte {
		u16 := func(i int) int { return int(binary.LittleEndian.Uint16(req[i:])) }
		switch req[0] {
		case 98:
			name := string(req[8 : 8+u16(4)])
			if name == "XTEST" {
				return reply(seq, []byte{0, 1, 140}, nil)
			}
			return reply(seq, []byte{0, 0}, nil)
		case 101:
			first, count := req[4], int(req[5])
			syms := map[byte][2]uint32{8: {'a', 'A'}, 9: {0xff0d, 0}, 10: {0xffe1, 0}, 11: {'b', 0}}
			var ex []byte
			for k := 0; k < count; k++ {
				s := syms[first+byte(k)]
				ex = binary.LittleEndian.AppendUint32(ex, s[0])
				ex = binary.LittleEndian.AppendUint32(ex, s[1])
			}
			return reply(seq, []byte{2}, ex)
		case 73:
			x, y, w, h := int(int16(u16(8))), int(int16(u16(10))), u16(12), u16(14)
			images = append(images, [4]int{x, y, w, h})
			var ex []byte
			for j := 0; j < h; j++ {
				for i := 0; i < w; i++ {
					ex = append(ex, 7, byte(y+j), byte(x+i), 0)
				}
			}
			d := make([]byte, 5)
			d[0] = 24
			binary.LittleEndian.PutUint32(d[1:], 0x21)
			return reply(seq, d, ex)
		case 14:
			d := make([]byte, 13)
			binary.LittleEndian.PutUint32(d[1:], 1)
			binary.LittleEndian.PutUint16(d[9:], 30)
			binary.LittleEndian.PutUint16(d[11:], 40)
			return reply(seq, d, nil)
		case 40:
			d := make([]byte, 9)
			d[0] = 1
			binary.LittleEndian.PutUint16(d[5:], 5)
			binary.LittleEndian.PutUint16(d[7:], 6)
			return reply(seq, d, nil)
		case 44: // QueryKeymap: keycodes 9 and 50 down
			d := make([]byte, 32)
			d[1] = 1 << 1
			d[6] = 1 << 2
			return reply(seq, append([]byte{0}, d[:24]...), d[24:])
		case 38:
			d := make([]byte, 19)
			binary.LittleEndian.PutUint16(d[9:], 3)
			binary.LittleEndian.PutUint16(d[11:], 2)
			binary.LittleEndian.PutUint16(d[17:], 0x2|0x100) // Lock, Button1
			return reply(seq, d, nil)
		}
		return nil
	}
	return f
}

func TestFakeInput(t *testing.T) {
	c, f := dialFakeWith(t, driveServer())
	if _, ok, err := c.QueryExtension("NOPE"); ok || err != nil {
		t.Errorf("%v %v", ok, err)
	}
	if err := c.FakeKey(9, true); err != nil {
		t.Fatal(err)
	}
	c.FakeKey(9, false)
	c.FakeButton(1, true)
	c.FakeMotion(300, 200)
	if err := c.Sync(); err != nil {
		t.Fatal(err)
	}
	if len(f.sent) != 4 {
		t.Fatalf("sent %v", f.sent)
	}
	for i, want := range [][3]int{{2, 9, 0}, {3, 9, 0}, {4, 1, 0}, {6, 0, 300}} {
		r := f.sent[i]
		if r[0] != 140 || r[1] != 2 || binary.LittleEndian.Uint16(r[2:]) != 9 || len(r) != 36 ||
			int(r[4]) != want[0] || int(r[5]) != want[1] || int(binary.LittleEndian.Uint16(r[24:])) != want[2] {
			t.Errorf("request %d: %v", i, r)
		}
	}
	if y := binary.LittleEndian.Uint16(f.sent[3][26:]); y != 200 || binary.LittleEndian.Uint32(f.sent[3][12:]) != 1 {
		t.Errorf("motion %v", f.sent[3])
	}
	if x, y, err := c.Pointer(); x != 3 || y != 2 || err != nil {
		t.Errorf("pointer %d,%d %v", x, y, err)
	}
}

func TestNoXTEST(t *testing.T) {
	f := driveServer()
	inner := f.handle
	f.handle = func(req []byte, seq uint16) []byte {
		if req[0] == 98 {
			return reply(seq, []byte{0, 0}, nil)
		}
		return inner(req, seq)
	}
	c, _ := dialFakeWith(t, f)
	if err := c.FakeKey(9, true); err == nil || !strings.Contains(err.Error(), "XTEST") {
		t.Errorf("%v", err)
	}
}

func TestKeymap(t *testing.T) {
	c, _ := dialFakeWith(t, driveServer())
	km, err := c.Keymap()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		sym   uint32
		code  byte
		shift bool
		ok    bool
	}{
		{'a', 8, false, true}, {'A', 8, true, true}, {0xff0d, 9, false, true}, {'b', 11, false, true},
		{'B', 11, true, true}, // a keycode with the lower case only: Shift gives the upper
		{'z', 0, false, false},
	} {
		code, shift, ok := km.Lookup(tc.sym)
		if code != tc.code || shift != tc.shift || ok != tc.ok {
			t.Errorf("%#x: %d %v %v", tc.sym, code, shift, ok)
		}
	}
}

func TestKeysyms(t *testing.T) {
	for _, tc := range []struct {
		r   rune
		sym uint32
		ok  bool
	}{
		{'a', 'a', true}, {' ', 0x20, true}, {'~', '~', true}, {'é', 0xe9, true}, {'\n', 0xff0d, true},
		{'\t', 0xff09, true}, {'€', 0x20ac, true}, {'ł', 0x1000142, true}, {'\x07', 0, false},
		{'Ā', 0x1000100, true},
	} {
		sym, ok := KeysymFor(tc.r)
		if ok != tc.ok || (ok && sym != tc.sym) {
			t.Errorf("%q: %#x %v", tc.r, sym, ok)
		}
	}
	for name, want := range map[string]uint32{"Return": 0xff0d, "enter": 0xff0d, "ctrl": 0xffe3, "Escape": 0xff1b,
		"F12": 0xffc9, "l": 'l', "L": 'L', "plus": '+', "+": '+', "caps_lock": 0xffe5, "Caps_Lock": 0xffe5, "Page_Down": 0xff56, "space": ' ', "super": 0xffeb} {
		if got, ok := KeysymNamed(name); !ok || got != want {
			t.Errorf("%s: %#x %v", name, got, ok)
		}
	}
	if _, ok := KeysymNamed("NoSuchKey"); ok {
		t.Error("NoSuchKey")
	}
}

func TestCapture(t *testing.T) {
	c, _ := dialFakeWith(t, driveServer())
	old := captureReplyBytes
	captureReplyBytes = 4 * 4 // one row a request
	defer func() { captureReplyBytes = old }()
	img, err := c.Capture(1, 0, 10, 10) // clipped to the 4x3 screen
	if err != nil {
		t.Fatal(err)
	}
	if b := img.Bounds(); b.Dx() != 3 || b.Dy() != 3 {
		t.Fatalf("bounds %v", b)
	}
	if got := img.RGBAAt(2, 1); got != (color.RGBA{3, 1, 7, 255}) {
		t.Errorf("pixel %v", got)
	}
	if _, err := c.Capture(10, 10, 5, 5); err == nil {
		t.Error("an empty capture")
	}
}

func TestCaptureLimit(t *testing.T) {
	f := driveServer()
	f.setup = testSetup(MaxCapture+1, 2)
	c, _ := dialFakeWith(t, f)
	if _, err := c.Capture(0, 0, MaxCapture+1, 2); err == nil || !strings.Contains(err.Error(), "too large") {
		t.Errorf("%v", err)
	}
}

func TestGeometry(t *testing.T) {
	c, _ := dialFakeWith(t, driveServer())
	x, y, w, h, err := c.Geometry(10)
	if x != 5 || y != 6 || w != 30 || h != 40 || err != nil {
		t.Errorf("%d %d %d %d %v", x, y, w, h, err)
	}
}

func TestGrabAndPointerState(t *testing.T) {
	c, f := dialFakeWith(t, driveServer())
	if err := c.GrabServer(); err != nil {
		t.Fatal(err)
	}
	if err := c.UngrabServer(); err != nil {
		t.Fatal(err)
	}
	c.Sync()
	if len(f.sent) != 2 || f.sent[0][0] != 36 || f.sent[1][0] != 37 {
		t.Errorf("sent %v", f.sent)
	}
	if m, err := c.PointerState(); m != 0x102 || err != nil {
		t.Errorf("mask %#x %v", m, err)
	}
}

func TestActivate(t *testing.T) {
	c, f := dialFakeWith(t, driveServer())
	if err := c.Activate(10); err != nil {
		t.Fatal(err)
	}
	// ConfigureWindow (stack Above), then _NET_ACTIVE_WINDOW to the root
	// for a window manager.
	if len(f.sent) != 2 || f.sent[0][0] != 12 || f.sent[1][0] != 25 {
		t.Fatalf("sent %v", f.sent)
	}
	ev := f.sent[1]
	if binary.LittleEndian.Uint32(ev[4:]) != 1 || binary.LittleEndian.Uint32(ev[8:]) != 0x180000 ||
		binary.LittleEndian.Uint32(ev[16:]) != 10 || binary.LittleEndian.Uint32(ev[20:]) != f.atoms["_NET_ACTIVE_WINDOW"] {
		t.Errorf("message %v", ev)
	}
}

func TestKeysDown(t *testing.T) {
	c, _ := dialFakeWith(t, driveServer())
	if got, err := c.KeysDown(); err != nil || !slices.Equal(got, []byte{9, 50}) {
		t.Errorf("%v %v", got, err)
	}
}

// The server's pid must be the same on its socket file and its abstract
// socket; either alone is enough.
func TestServerPIDAgrees(t *testing.T) {
	peers := func(m map[string]int) func(string) (int, int, error) {
		return func(a string) (int, int, error) {
			if pid, ok := m[a]; ok {
				return pid, 1000, nil
			}
			return 0, 0, errors.New("refused")
		}
	}
	addrs := []string{"file", "@abstract"}
	for _, tc := range []struct {
		m    map[string]int
		pid  int
		fail bool
	}{
		{map[string]int{"file": 7, "@abstract": 7}, 7, false},
		{map[string]int{"file": 7}, 7, false},
		{map[string]int{"@abstract": 8}, 8, false},
		{map[string]int{}, 0, false},
		{map[string]int{"file": 7, "@abstract": 8}, 0, true},
	} {
		pid, err := serverPID(addrs, peers(tc.m))
		if pid != tc.pid || (err != nil) != tc.fail {
			t.Errorf("%v: %d %v", tc.m, pid, err)
		}
	}
}
