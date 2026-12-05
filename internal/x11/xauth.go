package x11

import (
	"encoding/binary"
	"strconv"
)

// Xauthority address families.
const (
	familyLocal = 256
	familyWild  = 65535
)

// FindCookie finds the MIT-MAGIC-COOKIE-1 for local display n of host in
// the contents of an Xauthority file, or nil. A wildcard entry counts too.
func FindCookie(data []byte, n int, host string) *Cookie {
	num := strconv.Itoa(n)
	var wild *Cookie
	for len(data) >= 2 {
		family := binary.BigEndian.Uint16(data)
		data = data[2:]
		var fields [4][]byte
		ok := true
		for i := range fields {
			if len(data) < 2 {
				return wild
			}
			l := int(binary.BigEndian.Uint16(data))
			if len(data) < 2+l {
				ok = false
				break
			}
			fields[i] = data[2 : 2+l]
			data = data[2+l:]
		}
		if !ok {
			break
		}
		addr, number, name, cookie := fields[0], fields[1], fields[2], fields[3]
		if string(name) != "MIT-MAGIC-COOKIE-1" || (len(number) > 0 && string(number) != num) {
			continue
		}
		c := &Cookie{Name: string(name), Data: append([]byte(nil), cookie...)}
		switch {
		case family == familyLocal && string(addr) == host:
			return c
		case family == familyWild && wild == nil:
			wild = c
		}
	}
	return wild
}

// AppendWildCookie appends one entry for display n of any host: what
// clients use when their idea of the host name differs from the file's.
func AppendWildCookie(data []byte, n int, cookie []byte) []byte {
	data = binary.BigEndian.AppendUint16(data, familyWild)
	for _, f := range [][]byte{nil, []byte(strconv.Itoa(n)), []byte("MIT-MAGIC-COOKIE-1"), cookie} {
		data = binary.BigEndian.AppendUint16(data, uint16(len(f)))
		data = append(data, f...)
	}
	return data
}

// AppendCookie appends one FamilyLocal entry to an Xauthority file's
// contents.
func AppendCookie(data []byte, host string, n int, cookie []byte) []byte {
	data = binary.BigEndian.AppendUint16(data, familyLocal)
	for _, f := range [][]byte{[]byte(host), []byte(strconv.Itoa(n)), []byte("MIT-MAGIC-COOKIE-1"), cookie} {
		data = binary.BigEndian.AppendUint16(data, uint16(len(f)))
		data = append(data, f...)
	}
	return data
}
