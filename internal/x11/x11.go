// Package x11 is a minimal X11 client: enough to find a Chrome's windows on
// a local display, close them as their close button does, raise them, read
// the screen size and check who owns a display. The binaries are static
// (no cgo), so libX11 is not available; the protocol is spoken directly.
//
// Only local displays (":N" or ":N.S") over Unix sockets are supported.
package x11

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// SocketDir is where X servers put their filesystem sockets.
const SocketDir = "/tmp/.X11-unix"

// Number parses a local display name, ":N" or ":N.S", to N.
func Number(display string) (int, error) {
	rest, ok := strings.CutPrefix(display, ":")
	if !ok {
		return 0, fmt.Errorf("display %q is not local (:N)", display)
	}
	rest, _, _ = strings.Cut(rest, ".")
	n, err := strconv.Atoi(rest)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("display %q is not :N", display)
	}
	return n, nil
}

// SocketPaths are the abstract and filesystem socket addresses of display n.
func SocketPaths(n int) (abstract, file string) {
	file = fmt.Sprintf("%s/X%d", SocketDir, n)
	return "@" + file, file
}

// Conn is a connection to an X server.
type Conn struct {
	mu     sync.Mutex
	c      net.Conn
	seq    uint16
	root   uint32
	width  int
	height int
	atoms  map[string]uint32
	// timeout bounds each request, reply included; 0: none.
	timeout time.Duration
	setup   setup
	// xtest is the XTEST extension's major opcode, 0 until looked up.
	xtest byte
}

// maxReplyWords caps the extra data of one reply (4 MiB): more is a broken
// or hostile server, not a reply to the requests this package makes.
const maxReplyWords = 1 << 20

// SetTimeout bounds each request from now on, its reply included, so that
// a stuck server cannot hang the caller; 0 for none. Dial sets it.
func (x *Conn) SetTimeout(d time.Duration) {
	x.mu.Lock()
	defer x.mu.Unlock()
	x.timeout = d
}

// Error is an X protocol error.
type Error struct {
	Code    byte
	Request byte
}

func (e *Error) Error() string { return fmt.Sprintf("X error %d on request %d", e.Code, e.Request) }

// IsBadWindow reports whether err is a BadWindow error: the window has gone.
func IsBadWindow(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Code == 3
}

// Cookie is an authorization for one display.
type Cookie struct {
	Name string
	Data []byte
}

// Dial connects to local display (":N"), authorising with the matching
// MIT-MAGIC-COOKIE-1 from xauthority (a path; "" for none) for hostname.
func Dial(display, xauthority, hostname string, timeout time.Duration) (*Conn, error) {
	n, err := Number(display)
	if err != nil {
		return nil, err
	}
	var cookie *Cookie
	if xauthority != "" {
		if data, err := os.ReadFile(xauthority); err == nil {
			cookie = FindCookie(data, n, hostname)
		}
	}
	abstract, file := SocketPaths(n)
	var c net.Conn
	for _, addr := range []string{abstract, file} {
		if c, err = net.DialTimeout("unix", addr, timeout); err == nil {
			break
		}
	}
	if err != nil {
		return nil, fmt.Errorf("cannot connect to display %s: %w", display, err)
	}
	if timeout > 0 {
		_ = c.SetDeadline(time.Now().Add(timeout))
	}
	conn, err := NewConn(c, cookie)
	if err != nil {
		c.Close()
		return nil, fmt.Errorf("display %s: %w", display, err)
	}
	_ = c.SetDeadline(time.Time{})
	conn.timeout = timeout
	return conn, nil
}

// NewConn sets up the X connection over c.
func NewConn(c net.Conn, cookie *Cookie) (*Conn, error) {
	var name, data []byte
	if cookie != nil {
		name, data = []byte(cookie.Name), cookie.Data
	}
	req := []byte{'l', 0}
	req = binary.LittleEndian.AppendUint16(req, 11)
	req = binary.LittleEndian.AppendUint16(req, 0)
	req = binary.LittleEndian.AppendUint16(req, uint16(len(name)))
	req = binary.LittleEndian.AppendUint16(req, uint16(len(data)))
	req = append(req, 0, 0)
	req = append(req, pad(name)...)
	req = append(req, pad(data)...)
	if _, err := c.Write(req); err != nil {
		return nil, err
	}
	head := make([]byte, 8)
	if _, err := io.ReadFull(c, head); err != nil {
		return nil, fmt.Errorf("connection setup: %w", err)
	}
	rest := make([]byte, 4*int(binary.LittleEndian.Uint16(head[6:])))
	if _, err := io.ReadFull(c, rest); err != nil {
		return nil, fmt.Errorf("connection setup: %w", err)
	}
	if head[0] != 1 {
		reason := rest
		if head[0] == 0 && int(head[1]) <= len(rest) {
			reason = rest[:head[1]]
		}
		return nil, fmt.Errorf("refused: %s", strings.TrimRight(string(reason), "\x00\n"))
	}
	if len(rest) < 32 {
		return nil, errors.New("connection setup: short reply")
	}
	vendor := int(binary.LittleEndian.Uint16(rest[16:]))
	formats := int(rest[21])
	off := 32 + (vendor+3)&^3 + 8*formats
	if len(rest) < off+24 {
		return nil, errors.New("connection setup: no screen")
	}
	s := rest[off:]
	x := &Conn{c: c, root: binary.LittleEndian.Uint32(s), width: int(binary.LittleEndian.Uint16(s[20:])),
		height: int(binary.LittleEndian.Uint16(s[22:])), atoms: map[string]uint32{}}
	x.setup = parseSetup(rest, off)
	return x, nil
}

func pad(b []byte) []byte {
	out := append([]byte(nil), b...)
	for len(out)%4 != 0 {
		out = append(out, 0)
	}
	return out
}

// Close closes the connection.
func (x *Conn) Close() error { return x.c.Close() }

// Root is the first screen's root window.
func (x *Conn) Root() uint32 { return x.root }

// Size is the first screen's size in pixels.
func (x *Conn) Size() (width, height int) { return x.width, x.height }

// request sends one request (its length field is filled in) and, if reply
// is set, waits for its reply. Events are skipped; errors of earlier
// requests without a reply are ignored.
func (x *Conn) request(body []byte, reply bool) ([]byte, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.timeout > 0 {
		_ = x.c.SetDeadline(time.Now().Add(x.timeout))
		defer x.c.SetDeadline(time.Time{})
	}
	body = pad(body)
	binary.LittleEndian.PutUint16(body[2:], uint16(len(body)/4))
	// After any failed read or write (a deadline included) the stream is
	// out of step with the server, so the connection is closed.
	if _, err := x.c.Write(body); err != nil {
		x.c.Close()
		return nil, err
	}
	x.seq++
	if !reply {
		return nil, nil
	}
	want := x.seq
	for {
		head := make([]byte, 32)
		if _, err := io.ReadFull(x.c, head); err != nil {
			x.c.Close()
			return nil, err
		}
		seq := binary.LittleEndian.Uint16(head[2:])
		switch head[0] {
		case 0:
			if seq == want {
				return nil, &Error{Code: head[1], Request: head[10]}
			}
		case 1:
			words := binary.LittleEndian.Uint32(head[4:])
			if words > maxReplyWords {
				// The stream cannot be followed past it.
				x.c.Close()
				return nil, fmt.Errorf("X reply too long: %d words", words)
			}
			extra := make([]byte, 4*int(words))
			if _, err := io.ReadFull(x.c, extra); err != nil {
				x.c.Close()
				return nil, err
			}
			if seq == want {
				return append(head, extra...), nil
			}
		}
		// An event: skip it.
	}
}

// Atom interns name.
func (x *Conn) Atom(name string) (uint32, error) {
	if a, ok := x.atoms[name]; ok {
		return a, nil
	}
	b := []byte{16, 0, 0, 0}
	b = binary.LittleEndian.AppendUint16(b, uint16(len(name)))
	b = append(b, 0, 0)
	b = append(b, name...)
	r, err := x.request(b, true)
	if err != nil {
		return 0, err
	}
	a := binary.LittleEndian.Uint32(r[8:])
	x.atoms[name] = a
	return a, nil
}

func windowReq(op byte, w uint32) []byte {
	return binary.LittleEndian.AppendUint32([]byte{op, 0, 0, 0}, w)
}

// Children lists w's child windows, bottom first.
func (x *Conn) Children(w uint32) ([]uint32, error) {
	r, err := x.request(windowReq(15, w), true)
	if err != nil {
		return nil, err
	}
	n := int(binary.LittleEndian.Uint16(r[16:]))
	if len(r) < 32+4*n {
		return nil, errors.New("QueryTree: short reply")
	}
	out := make([]uint32, n)
	for i := range out {
		out[i] = binary.LittleEndian.Uint32(r[32+4*i:])
	}
	return out, nil
}

// Property reads up to 64 KiB of property prop of w, of any type.
func (x *Conn) Property(w, prop uint32) (format byte, data []byte, err error) {
	b := windowReq(20, w)
	b = binary.LittleEndian.AppendUint32(b, prop)
	b = binary.LittleEndian.AppendUint32(b, 0) // AnyPropertyType
	b = binary.LittleEndian.AppendUint32(b, 0)
	b = binary.LittleEndian.AppendUint32(b, 1<<14)
	r, err := x.request(b, true)
	if err != nil {
		return 0, nil, err
	}
	format = r[1]
	// In uint64: the item count times the format can overflow an int.
	n := uint64(binary.LittleEndian.Uint32(r[16:])) * uint64(format) / 8
	if n > uint64(len(r)-32) {
		return 0, nil, errors.New("GetProperty: short reply")
	}
	return format, r[32 : 32+int(n)], nil
}

// Map states.
const (
	Unmapped   = 0
	Unviewable = 1
	Viewable   = 2
)

// MapState is w's map state.
func (x *Conn) MapState(w uint32) (int, error) {
	r, err := x.request(windowReq(3, w), true)
	if err != nil {
		return 0, err
	}
	return int(r[26]), nil
}

// Sync waits until the server has handled every request sent so far.
func (x *Conn) Sync() error {
	_, err := x.request([]byte{43, 0, 0, 0}, true) // GetInputFocus
	return err
}

// SendClientMessage sends a 32-bit ClientMessage of type typ to w.
func (x *Conn) SendClientMessage(w, typ uint32, data [5]uint32) error {
	b := []byte{25, 0, 0, 0}
	b = binary.LittleEndian.AppendUint32(b, w)
	b = binary.LittleEndian.AppendUint32(b, 0) // no event mask: to the client that made w
	ev := []byte{33, 32, 0, 0}
	ev = binary.LittleEndian.AppendUint32(ev, w)
	ev = binary.LittleEndian.AppendUint32(ev, typ)
	for _, d := range data {
		ev = binary.LittleEndian.AppendUint32(ev, d)
	}
	b = append(b, ev...)
	_, err := x.request(b, false)
	return err
}

// Raise puts w on top of its siblings and gives it the input focus.
func (x *Conn) Raise(w uint32) error {
	b := windowReq(12, w)
	b = binary.LittleEndian.AppendUint16(b, 0x40) // stack-mode
	b = append(b, 0, 0)
	b = binary.LittleEndian.AppendUint32(b, 0) // Above
	if _, err := x.request(b, false); err != nil {
		return err
	}
	f := []byte{42, 1, 0, 0} // SetInputFocus, revert to PointerRoot
	f = binary.LittleEndian.AppendUint32(f, w)
	f = binary.LittleEndian.AppendUint32(f, 0) // CurrentTime
	if _, err := x.request(f, false); err != nil {
		return err
	}
	return x.Sync()
}

// Windows lists every window below the root, depth first.
func (x *Conn) Windows() []uint32 {
	var out []uint32
	var walk func(w uint32, depth int)
	walk = func(w uint32, depth int) {
		if depth > 64 {
			return
		}
		kids, err := x.Children(w)
		if err != nil {
			return // gone meanwhile
		}
		for _, k := range kids {
			out = append(out, k)
			walk(k, depth+1)
		}
	}
	walk(x.root, 0)
	return out
}

// FindWindows lists the windows whose _NET_WM_PID is pid and whose
// WM_CLASS (instance or class) is class, as `xdotool search --all --pid
// PID --class CLASS` does; with viewable, only mapped and viewable ones
// (--onlyvisible).
func (x *Conn) FindWindows(pid int, class string, viewable bool) ([]uint32, error) {
	pidAtom, err := x.Atom("_NET_WM_PID")
	if err != nil {
		return nil, err
	}
	const wmClass = 67 // predefined atom WM_CLASS
	var out []uint32
	for _, w := range x.Windows() {
		f, d, err := x.Property(w, pidAtom)
		if err != nil || f != 32 || len(d) < 4 || int(binary.LittleEndian.Uint32(d)) != pid {
			continue
		}
		if class != "" {
			_, cd, err := x.Property(w, wmClass)
			if err != nil || !hasClass(cd, class) {
				continue
			}
		}
		if viewable {
			if st, err := x.MapState(w); err != nil || st != Viewable {
				continue
			}
		}
		out = append(out, w)
	}
	return out, nil
}

func hasClass(data []byte, class string) bool {
	for _, part := range strings.Split(strings.TrimRight(string(data), "\x00"), "\x00") {
		if strings.EqualFold(part, class) {
			return true
		}
	}
	return false
}

// TitledWindows lists the viewable windows whose WM_NAME or _NET_WM_NAME
// contains text.
func (x *Conn) TitledWindows(text string) []uint32 {
	netName, _ := x.Atom("_NET_WM_NAME")
	var out []uint32
	for _, w := range x.Windows() {
		match := false
		for _, a := range []uint32{39 /* WM_NAME */, netName} {
			if _, d, err := x.Property(w, a); err == nil && strings.Contains(string(d), text) {
				match = true
			}
		}
		if !match {
			continue
		}
		if st, err := x.MapState(w); err == nil && st == Viewable {
			out = append(out, w)
		}
	}
	return out
}

// CloseWindow asks w's client to close it, as its close button does
// (WM_PROTOCOLS / WM_DELETE_WINDOW).
func (x *Conn) CloseWindow(w uint32) error {
	proto, err := x.Atom("WM_PROTOCOLS")
	if err != nil {
		return err
	}
	del, err := x.Atom("WM_DELETE_WINDOW")
	if err != nil {
		return err
	}
	if err := x.SendClientMessage(w, proto, [5]uint32{del}); err != nil {
		return err
	}
	return x.Sync()
}

// PeerUIDs dials both sockets of display n and returns the uid of the
// process that serves each one (SO_PEERCRED). A socket that cannot be
// reached is left out.
func PeerUIDs(n int) map[string]int {
	out := map[string]int{}
	abstract, file := SocketPaths(n)
	for _, addr := range []string{abstract, file} {
		if uid, err := PeerUID(addr); err == nil {
			out[addr] = uid
		}
	}
	return out
}

// PeerUID is the uid of the process listening on the Unix socket addr.
func PeerUID(addr string) (int, error) {
	c, err := net.DialTimeout("unix", addr, 2*time.Second)
	if err != nil {
		return 0, err
	}
	defer c.Close()
	raw, err := c.(*net.UnixConn).SyscallConn()
	if err != nil {
		return 0, err
	}
	var cred *syscall.Ucred
	var serr error
	if err := raw.Control(func(fd uintptr) {
		cred, serr = syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
	}); err != nil {
		return 0, err
	}
	if serr != nil {
		return 0, serr
	}
	return int(cred.Uid), nil
}
