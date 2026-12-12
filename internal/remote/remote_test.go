package remote

import (
	"encoding/binary"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// column is addr:port as /proc/<pid>/net/tcp prints it on this machine.
func column(addr string, port int) string {
	raw := netip.MustParseAddr(addr).AsSlice()
	var b strings.Builder
	for i := 0; i < len(raw); i += 4 {
		fmt.Fprintf(&b, "%08X", binary.NativeEndian.Uint32(raw[i:]))
	}
	return fmt.Sprintf("%s:%04X", b.String(), port)
}

// row is one line of the table: a socket of the given state and inode.
func row(local, peer, state string, inode int) string {
	return fmt.Sprintf("   0: %s %s %s 00000000:00000000 00:00000000 00000000  1000        0 %d 1 0000000000000000 20 4 30 10 -1\n",
		local, peer, state, inode)
}

type proc struct {
	t    *testing.T
	root string
}

func (p proc) write(pid int, name, body string) {
	p.t.Helper()
	path := filepath.Join(p.root, strconv.Itoa(pid), name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		p.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		p.t.Fatal(err)
	}
}

func (p proc) fd(pid, n int, target string) {
	p.t.Helper()
	dir := filepath.Join(p.root, strconv.Itoa(pid), "fd")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		p.t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(dir, strconv.Itoa(n))); err != nil {
		p.t.Fatal(err)
	}
}

const header = "  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n"

func TestConnections(t *testing.T) {
	p := proc{t, t.TempDir()}
	p.fd(10, 0, "/dev/null")
	p.fd(10, 9, "socket:[111]")  // established, to the internet over IPv6
	p.fd(10, 10, "socket:[112]") // established, to the internet over IPv4
	p.fd(10, 11, "socket:[113]") // established, to this machine
	p.fd(10, 12, "socket:[114]") // listening
	p.fd(10, 13, "socket:[115]") // still connecting
	p.fd(10, 14, "socket:[116]") // established, to this machine, IPv4 in IPv6
	p.fd(10, 15, "socket:[117]") // established, to this machine over IPv6
	p.fd(10, 16, "pipe:[118]")
	p.write(10, "net/tcp", header+
		row(column("192.0.2.7", 40000), column("203.0.113.9", 443), "01", 112)+
		row(column("127.0.0.1", 40001), column("127.0.0.1", 26271), "01", 113)+
		row(column("0.0.0.0", 8080), column("0.0.0.0", 0), "0A", 114)+
		row(column("192.0.2.7", 40002), column("203.0.113.9", 443), "02", 115)+
		// Another process's connection: not this one's socket.
		row(column("192.0.2.7", 40003), column("203.0.113.9", 443), "01", 999)+
		// A pipe's number is no socket's.
		row(column("192.0.2.7", 40004), column("203.0.113.9", 443), "01", 118))
	p.write(10, "net/tcp6", header+
		row(column("2001:db8::1", 39006), column("2001:db8:ffff::10", 443), "01", 111)+
		row(column("::ffff:127.0.0.1", 40005), column("::ffff:127.0.0.1", 9000), "01", 116)+
		row(column("::1", 40006), column("::1", 9000), "01", 117))
	n, err := Connections(p.root, 10)
	if err != nil || n != 2 {
		t.Fatalf("Connections = %d, %v; want 2", n, err)
	}
}

func TestConnectionsNone(t *testing.T) {
	p := proc{t, t.TempDir()}
	// No socket at all: the tables are not read (there is none here).
	p.fd(10, 0, "/dev/null")
	if n, err := Connections(p.root, 10); err != nil || n != 0 {
		t.Errorf("no socket: %d, %v", n, err)
	}
	// Sockets, and neither table to look them up in: not known.
	p.fd(14, 3, "socket:[5]")
	if _, err := Connections(p.root, 14); err == nil {
		t.Error("sockets and no table gave no error")
	}
	// Sockets, none of them TCP (a Unix socket is in neither table), and
	// no IPv6 table.
	p.fd(11, 3, "socket:[5]")
	p.write(11, "net/tcp", header)
	if n, err := Connections(p.root, 11); err != nil || n != 0 {
		t.Errorf("no TCP socket: %d, %v", n, err)
	}
	// A line that is not a socket's is passed over.
	p.fd(12, 3, "socket:[5]")
	p.write(12, "net/tcp", header+"garbage\n"+row("nothex:01BB", "nothex:01BB", "01", 5))
	if n, err := Connections(p.root, 12); err != nil || n != 0 {
		t.Errorf("garbage: %d, %v", n, err)
	}
	// A process that is gone is an error, not "no connection".
	if _, err := Connections(p.root, 13); err == nil {
		t.Error("a missing process gave no error")
	}
}

func TestBelow(t *testing.T) {
	p := proc{t, t.TempDir()}
	stat := func(pid, ppid int, name string) {
		p.write(pid, "stat", fmt.Sprintf("%d (%s) S %d 0 0\n", pid, name, ppid))
	}
	stat(100, 1, "claude")
	stat(101, 100, "2.1.339")
	// A name with a space and a bracket in it.
	stat(102, 101, "sh) (x")
	stat(200, 1, "claude")
	for _, c := range []struct {
		pid, ancestor int
		want          bool
	}{
		{101, 100, true}, {102, 100, true}, {102, 101, true},
		{100, 100, false}, {200, 100, false}, {100, 101, false},
		{999, 100, false}, // no such process
	} {
		if got := Below(p.root, c.pid, c.ancestor); got != c.want {
			t.Errorf("Below(%d, %d) = %v", c.pid, c.ancestor, got)
		}
	}
}

func TestChildren(t *testing.T) {
	p := proc{t, t.TempDir()}
	stat := func(pid, ppid int) { p.write(pid, "stat", fmt.Sprintf("%d (x) S %d 0 0\n", pid, ppid)) }
	stat(100, 1)
	stat(101, 100)
	stat(102, 100)
	stat(103, 101) // a grandchild is not a child
	stat(200, 1)
	p.write(0, "self", "") // not a process
	got := Children(p.root, 100)
	if len(got) != 2 || got[0]+got[1] != 203 {
		t.Errorf("Children(100) = %v", got)
	}
	if got := Children(p.root, 103); got != nil {
		t.Errorf("Children(103) = %v", got)
	}
}

// The kernel prints each 32-bit word of an address as the machine's own
// number: these are its lines on a little-endian machine, as written.
func TestAddressAsTheKernelPrintsIt(t *testing.T) {
	if binary.NativeEndian.Uint16([]byte{1, 0}) != 1 {
		t.Skip("a big-endian machine prints these the other way round")
	}
	for col, want := range map[string]string{
		"0100007F:1F90":                         "127.0.0.1",
		"0A01A8C0:01BB":                         "192.168.1.10",
		"00000000000000000000000001000000:01BB": "::1",
		"0000000000000000FFFF00000100007F:01BB": "::ffff:127.0.0.1",
		"B80D0120000000000000000001000000:01BB": "2001:db8::1",
	} {
		got, ok := address(col)
		if !ok || got != netip.MustParseAddr(want) {
			t.Errorf("address(%q) = %v, %v; want %s", col, got, ok, want)
		}
	}
	for _, bad := range []string{"", "0100007F", "010000:01BB", "0100007G:01BB"} {
		if _, ok := address(bad); ok {
			t.Errorf("address(%q) was read", bad)
		}
	}
}
