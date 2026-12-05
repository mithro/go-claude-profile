package display

import (
	"crypto/des"
	"crypto/rand"
	"os"
)

// vncKey is TigerVNC's fixed d3des key for password files,
// {23,82,107,6,35,78,88,7}, with each byte's bits reversed: d3des numbers
// a byte's bits from the low end, standard DES from the high end.
var vncKey = []byte{0xe8, 0x4a, 0xd6, 0x60, 0xc4, 0x72, 0x1a, 0xe0}

// ObfuscatePassword is a VNC password file's content for pw: its first 8
// bytes, zero-padded, DES-encrypted with the fixed key, as `vncpasswd -f`
// writes it. It is obfuscation, not encryption: the file's mode protects it.
func ObfuscatePassword(pw []byte) [8]byte {
	var in, out [8]byte
	copy(in[:], pw)
	c, _ := des.NewCipher(vncKey) // a fixed 8-byte key cannot fail
	c.Encrypt(out[:], in[:])
	return out
}

// DeobfuscatePassword is the password in a VNC password file's first 8
// bytes, without its zero padding.
func DeobfuscatePassword(b []byte) []byte {
	var in, out [8]byte
	copy(in[:], b)
	c, _ := des.NewCipher(vncKey)
	c.Decrypt(out[:], in[:])
	n := 0
	for n < 8 && out[n] != 0 {
		n++
	}
	return out[:n]
}

// passwordAlphabet has no characters that read alike (0/O, 1/l/I).
const passwordAlphabet = "abcdefghijkmnopqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789"

// writePasswordFile writes a new random 8-character VNC password (VNC
// uses only 8) to path, mode 0600, replacing the file whole: the password
// exists nowhere else.
func writePasswordFile(path string) error {
	pw := make([]byte, 8)
	raw := make([]byte, 8)
	for i := 0; i < len(pw); {
		if _, err := rand.Read(raw); err != nil {
			return err
		}
		for _, r := range raw {
			// Rejection sampling keeps the characters uniform.
			if int(r) < 256-256%len(passwordAlphabet) && i < len(pw) {
				pw[i] = passwordAlphabet[int(r)%len(passwordAlphabet)]
				i++
			}
		}
	}
	data := ObfuscatePassword(pw)
	clear(pw)
	tmp := path + ".new"
	os.Remove(tmp)
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(data[:]); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, path)
}
