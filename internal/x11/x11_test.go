package x11

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"
)

// fakeServer answers the requests this package makes, for a fixed tree:
// root 1 with children 10 (a Chrome window of pid 42), 11 (unmapped, pid
// 42) and 12 (pid 7, gone: BadWindow on its attributes).
type fakeServer struct {
	t     *testing.T
	sent  [][]byte // requests without a reply, as received
	atoms map[string]uint32
	// silent: a stuck server, which never answers a request.
	silent bool
	// huge: every reply claims 0xffffffff words of extra data.
	huge bool
	// hugeProperty: GetProperty claims more items than it sends.
	hugeProperty bool
	// setup, if set, is the connection setup reply's data (after its 8-byte
	// header).
	setup []byte
	// handle, if set, answers a request first: a whole reply, or nil to go on.
	handle func(req []byte, seq uint16) []byte
}

func (f *fakeServer) serve(c net.Conn) {
	defer c.Close()
	head := make([]byte, 12)
	if _, err := io.ReadFull(c, head); err != nil {
		return
	}
	nlen, dlen := int(binary.LittleEndian.Uint16(head[6:])), int(binary.LittleEndian.Uint16(head[8:]))
	auth := make([]byte, (nlen+3)&^3+(dlen+3)&^3)
	io.ReadFull(c, auth)
	// Setup reply: no vendor, no formats, one screen 800x600 with root 1.
	extra := make([]byte, 32+40)
	extra[20] = 1
	binary.LittleEndian.PutUint32(extra[32:], 1)
	binary.LittleEndian.PutUint16(extra[32+20:], 800)
	binary.LittleEndian.PutUint16(extra[32+22:], 600)
	if f.setup != nil {
		extra = f.setup
	}
	reply := []byte{1, 0, 11, 0, 0, 0}
	reply = binary.LittleEndian.AppendUint16(reply, uint16(len(extra)/4))
	c.Write(append(reply, extra...))
	var seq uint16
	for {
		h := make([]byte, 4)
		if _, err := io.ReadFull(c, h); err != nil {
			return
		}
		body := make([]byte, 4*int(binary.LittleEndian.Uint16(h[2:]))-4)
		io.ReadFull(c, body)
		seq++
		req := append(h, body...)
		if f.silent {
			continue
		}
		send := func(data []byte, extra []byte) {
			r := make([]byte, 32)
			r[0] = 1
			binary.LittleEndian.PutUint16(r[2:], seq)
			binary.LittleEndian.PutUint32(r[4:], uint32(len(extra)/4))
			if f.huge {
				binary.LittleEndian.PutUint32(r[4:], 0xffffffff)
			}
			copy(r[8:], data)
			c.Write(append(r, extra...))
		}
		if f.hugeProperty && req[0] == 20 {
			r := make([]byte, 32)
			r[0], r[1] = 1, 32
			binary.LittleEndian.PutUint16(r[2:], seq)
			binary.LittleEndian.PutUint32(r[4:], 1)
			binary.LittleEndian.PutUint32(r[16:], 0x7fffffff)
			c.Write(append(r, 0, 0, 0, 0))
			continue
		}
		fail := func(code byte) {
			r := make([]byte, 32)
			r[1] = code
			binary.LittleEndian.PutUint16(r[2:], seq)
			r[10] = req[0]
			c.Write(r)
		}
		// An event before every reply, which the client must skip.
		c.Write(append([]byte{12, 0}, make([]byte, 30)...))
		if f.handle != nil {
			if r := f.handle(req, seq); r != nil {
				c.Write(r)
				continue
			}
		}
		w := uint32(0)
		if len(req) >= 8 {
			w = binary.LittleEndian.Uint32(req[4:])
		}
		switch req[0] {
		case 16: // InternAtom
			n := int(binary.LittleEndian.Uint16(req[4:]))
			name := string(req[8 : 8+n])
			if f.atoms[name] == 0 {
				f.atoms[name] = uint32(300 + len(f.atoms))
			}
			send(binary.LittleEndian.AppendUint32(nil, f.atoms[name]), nil)
		case 15: // QueryTree
			var kids []uint32
			if w == 1 {
				kids = []uint32{10, 11, 12}
			}
			d := make([]byte, 24)
			binary.LittleEndian.PutUint16(d[8:], uint16(len(kids)))
			var ex []byte
			for _, k := range kids {
				ex = binary.LittleEndian.AppendUint32(ex, k)
			}
			send(d, ex)
		case 20: // GetProperty
			prop := binary.LittleEndian.Uint32(req[8:])
			var val []byte
			format := byte(8)
			switch {
			case prop == f.atoms["_NET_WM_PID"]:
				format = 32
				pid := map[uint32]uint32{10: 42, 11: 42, 12: 7}[w]
				val = binary.LittleEndian.AppendUint32(nil, pid)
			case prop == 67:
				val = []byte("google-chrome\x00Google-chrome\x00")
			}
			d := make([]byte, 24)
			binary.LittleEndian.PutUint32(d[8:], uint32(len(val)*8/int(format)))
			d[0] = 0
			r := make([]byte, 32)
			r[0], r[1] = 1, format
			binary.LittleEndian.PutUint16(r[2:], seq)
			ex := append([]byte(nil), val...)
			for len(ex)%4 != 0 {
				ex = append(ex, 0)
			}
			binary.LittleEndian.PutUint32(r[4:], uint32(len(ex)/4))
			binary.LittleEndian.PutUint32(r[16:], uint32(len(val)*8/int(format)))
			c.Write(append(r, ex...))
		case 3: // GetWindowAttributes
			if w == 12 {
				fail(3)
				continue
			}
			d := make([]byte, 36)
			d[26-8] = map[uint32]byte{10: Viewable, 11: Unmapped}[w]
			send(d[:24], d[24:])
		case 43: // GetInputFocus
			send(make([]byte, 24), nil)
		default:
			f.sent = append(f.sent, req)
		}
	}
}

func dialFake(t *testing.T) (*Conn, *fakeServer) {
	return dialFakeWith(t, &fakeServer{})
}

func dialFakeWith(t *testing.T, f *fakeServer) (*Conn, *fakeServer) {
	a, b := socketPair(t)
	f.t, f.atoms = t, map[string]uint32{}
	go f.serve(b)
	c, err := NewConn(a, &Cookie{Name: "MIT-MAGIC-COOKIE-1", Data: []byte("0123456789abcdef")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c, f
}

func TestFindAndClose(t *testing.T) {
	c, f := dialFake(t)
	if w, h := c.Size(); w != 800 || h != 600 || c.Root() != 1 {
		t.Errorf("screen %dx%d root %d", w, h, c.Root())
	}
	got, err := c.FindWindows(42, "google-chrome", true)
	if err != nil || len(got) != 1 || got[0] != 10 {
		t.Fatalf("FindWindows = %v, %v", got, err)
	}
	if all, _ := c.FindWindows(42, "google-chrome", false); len(all) != 2 {
		t.Errorf("without viewable: %v", all)
	}
	if none, _ := c.FindWindows(42, "firefox", false); len(none) != 0 {
		t.Errorf("other class: %v", none)
	}
	if err := c.CloseWindow(10); err != nil {
		t.Fatal(err)
	}
	if len(f.sent) != 1 || f.sent[0][0] != 25 {
		t.Fatalf("sent %v", f.sent)
	}
	ev := f.sent[0][12:]
	want := []byte{33, 32}
	if !bytes.Equal(ev[:2], want) || binary.LittleEndian.Uint32(ev[4:]) != 10 ||
		binary.LittleEndian.Uint32(ev[8:]) != f.atoms["WM_PROTOCOLS"] ||
		binary.LittleEndian.Uint32(ev[12:]) != f.atoms["WM_DELETE_WINDOW"] {
		t.Errorf("ClientMessage %v (atoms %v)", ev, f.atoms)
	}
}

func TestNumber(t *testing.T) {
	for in, want := range map[string]int{":0": 0, ":71": 71, ":71.0": 71} {
		if n, err := Number(in); err != nil || n != want {
			t.Errorf("Number(%q) = %d, %v", in, n, err)
		}
	}
	for _, bad := range []string{"", "host:0", ":x", "0", ":-1"} {
		if _, err := Number(bad); err == nil {
			t.Errorf("Number(%q) accepted", bad)
		}
	}
}

func TestFindCookie(t *testing.T) {
	var data []byte
	data = AppendCookie(data, "other", 5, []byte("o"))
	data = AppendCookie(data, "here", 4, []byte("four"))
	data = AppendCookie(data, "here", 5, []byte("five"))
	if c := FindCookie(data, 5, "here"); c == nil || string(c.Data) != "five" {
		t.Errorf("got %+v", c)
	}
	if c := FindCookie(data, 6, "here"); c != nil {
		t.Errorf("display 6: %+v", c)
	}
	if c := FindCookie(data[:len(data)-3], 5, "here"); c != nil {
		t.Errorf("truncated: %+v", c)
	}
	// A wildcard entry (family 65535) serves any host.
	wild := binary.BigEndian.AppendUint16(nil, 65535)
	for _, f := range []string{"", "5", "MIT-MAGIC-COOKIE-1", "w"} {
		wild = binary.BigEndian.AppendUint16(wild, uint16(len(f)))
		wild = append(wild, f...)
	}
	if c := FindCookie(wild, 5, "anyhost"); c == nil || string(c.Data) != "w" {
		t.Errorf("wild: %+v", c)
	}
}

// socketPair is a connected pair of buffered Unix sockets.
func socketPair(t *testing.T) (net.Conn, net.Conn) {
	t.Helper()
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	var out [2]net.Conn
	for i, fd := range fds {
		f := os.NewFile(uintptr(fd), "x11-test")
		c, err := net.FileConn(f)
		f.Close()
		if err != nil {
			t.Fatal(err)
		}
		out[i] = c
	}
	return out[0], out[1]
}

// A stuck server cannot hang a request (stop holds the start lock while
// it closes windows): each one has a deadline.
func TestRequestDeadline(t *testing.T) {
	c, _ := dialFakeWith(t, &fakeServer{silent: true})
	c.SetTimeout(100 * time.Millisecond)
	start := time.Now()
	if _, err := c.Atom("WM_STATE"); err == nil {
		t.Fatal("answered")
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("took %v", d)
	}
	// The late reply would put the stream out of step: the connection is
	// closed, so the next request fails at once.
	if _, err := c.Atom("WM_NAME"); !errors.Is(err, net.ErrClosed) {
		t.Errorf("after a timeout: %v", err)
	}
}

// Lengths the server claims are capped before anything is allocated, and
// computed without overflowing int on 32-bit.
func TestReplyLengthCaps(t *testing.T) {
	c, _ := dialFakeWith(t, &fakeServer{huge: true})
	c.SetTimeout(time.Second)
	if _, err := c.Atom("WM_STATE"); err == nil || !strings.Contains(err.Error(), "too long") {
		t.Errorf("%v", err)
	}
	c, _ = dialFakeWith(t, &fakeServer{hugeProperty: true})
	c.SetTimeout(time.Second)
	if _, _, err := c.Property(1, 2); err == nil {
		t.Error("a property longer than its reply was taken")
	}
}
