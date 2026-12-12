// Package remote says, from /proc alone, what a Remote Control server
// (`claude remote-control`) is doing: whether it holds a connection out of
// the machine, and which processes it started. It reads and never writes,
// and runs no program.
package remote

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// tcpEstablished is TCP_ESTABLISHED as /proc/<pid>/net/tcp prints it.
const tcpEstablished = "01"

// Connections counts the TCP connections process pid itself holds that are
// established and whose other end is not on this machine. A Remote Control
// server that is connected holds at least one (it waits on a long-lived
// request for work); one that has lost its login or its network holds none.
// Connections of the processes it started are not counted: a session has
// its own, and stays connected while the server that started it is not.
// An error is that it could not be read (the process is gone, or neither
// table of its sockets can be read), never that there is none.
//
// It is what the kernel says, not what the service says: a connection whose
// other end went away without a word stays "established" until the kernel
// gives up on it.
func Connections(procRoot string, pid int) (int, error) {
	dir := filepath.Join(procRoot, strconv.Itoa(pid))
	fds, err := os.ReadDir(filepath.Join(dir, "fd"))
	if err != nil {
		return 0, err
	}
	own := map[string]bool{}
	for _, fd := range fds {
		target, err := os.Readlink(filepath.Join(dir, "fd", fd.Name()))
		if err != nil {
			continue // closed since it was listed
		}
		if inode, ok := strings.CutPrefix(target, "socket:["); ok {
			own[strings.TrimSuffix(inode, "]")] = true
		}
	}
	if len(own) == 0 {
		return 0, nil
	}
	n, tables := 0, 0
	var tableErr error
	for _, table := range []string{"tcp", "tcp6"} {
		// The process's own network namespace: /proc/net is the reader's.
		data, err := os.ReadFile(filepath.Join(dir, "net", table))
		if err != nil {
			tableErr = err
			continue // no IPv6, or a kernel without the table
		}
		tables++
		sc := bufio.NewScanner(bytes.NewReader(data))
		for sc.Scan() {
			// sl local rem st tx:rx tr:when retrnsmt uid timeout inode …
			f := strings.Fields(sc.Text())
			if len(f) < 10 || f[3] != tcpEstablished || !own[f[9]] {
				continue
			}
			if peer, ok := address(f[2]); ok && !peer.Unmap().IsLoopback() {
				n++
			}
		}
	}
	if tables == 0 {
		// Sockets and no table to look them up in: not known, which is
		// not "none".
		return 0, tableErr
	}
	return n, nil
}

// address is the address of an "ADDRESS:PORT" column of /proc/net/tcp or
// tcp6: 8 or 32 hex digits, each 8 a 32-bit word of the address printed as
// the machine's own number (so 127.0.0.1 is 0100007F on a little-endian
// machine).
func address(col string) (netip.Addr, bool) {
	hexAddr, _, ok := strings.Cut(col, ":")
	if !ok || (len(hexAddr) != 8 && len(hexAddr) != 32) {
		return netip.Addr{}, false
	}
	raw, err := hex.DecodeString(hexAddr)
	if err != nil {
		return netip.Addr{}, false
	}
	for i := 0; i < len(raw); i += 4 {
		binary.NativeEndian.PutUint32(raw[i:], binary.BigEndian.Uint32(raw[i:]))
	}
	return netip.AddrFromSlice(raw)
}

// Below reports whether process pid was started by ancestor, directly or
// through other processes: ancestor is its parent, or its parent's parent,
// and so on. A process is not below itself.
func Below(procRoot string, pid, ancestor int) bool {
	// A bound, in case /proc changes under the walk into a loop.
	for range 64 {
		pid = parent(procRoot, pid)
		if pid <= 1 {
			return false
		}
		if pid == ancestor {
			return true
		}
	}
	return false
}

// parent is field 4 of /proc/<pid>/stat, counted from after the command
// name, which may itself hold spaces and brackets; 0 when it cannot be read.
func parent(procRoot string, pid int) int {
	data, err := os.ReadFile(filepath.Join(procRoot, strconv.Itoa(pid), "stat"))
	if err != nil {
		return 0
	}
	i := bytes.LastIndexByte(data, ')')
	fields := bytes.Fields(data[i+1:])
	if i < 0 || len(fields) < 2 {
		return 0
	}
	ppid, _ := strconv.Atoi(string(fields[1]))
	return ppid
}

// Children are the processes that pid started itself and that are still
// its own: those whose parent it is.
func Children(procRoot string, pid int) []int {
	entries, _ := os.ReadDir(procRoot)
	var out []int
	for _, e := range entries {
		child, err := strconv.Atoi(e.Name())
		if err != nil || child <= 0 {
			continue
		}
		if parent(procRoot, child) == pid {
			out = append(out, child)
		}
	}
	return out
}
