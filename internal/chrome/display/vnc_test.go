package display

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// The VNC password file is TigerVNC's: the password, zero-padded to 8
// bytes, DES-encrypted with d3des's fixed key. The vector is `printf
// dummy-pw | vncpasswd -f`.
func TestObfuscatePassword(t *testing.T) {
	got := ObfuscatePassword([]byte("dummy-pw"))
	want := []byte{0xbb, 0x33, 0x03, 0x36, 0x12, 0x92, 0xca, 0xbe}
	if !bytes.Equal(got[:], want) {
		t.Errorf("%x, want %x", got, want)
	}
	if back := DeobfuscatePassword(got[:]); string(back) != "dummy-pw" {
		t.Errorf("round trip %q", back)
	}
	short := ObfuscatePassword([]byte("ab"))
	if back := DeobfuscatePassword(short[:]); string(back) != "ab" {
		t.Errorf("short %q", back)
	}
}

func TestPasswordFile(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a"), filepath.Join(dir, "b")
	for _, p := range []string{a, b} {
		if err := writePasswordFile(p); err != nil {
			t.Fatal(err)
		}
		fi, err := os.Stat(p)
		if err != nil || fi.Mode().Perm() != 0o600 || fi.Size() != 8 {
			t.Fatalf("%v %v", fi, err)
		}
		data, _ := os.ReadFile(p)
		pw := DeobfuscatePassword(data)
		if len(pw) != 8 {
			t.Errorf("password of %d characters", len(pw))
		}
		for _, c := range pw {
			if !bytes.ContainsRune([]byte(passwordAlphabet), rune(c)) {
				t.Errorf("character %q not from the alphabet", c)
			}
		}
	}
	da, _ := os.ReadFile(a)
	db, _ := os.ReadFile(b)
	if bytes.Equal(da, db) {
		t.Error("two password files are the same")
	}
	// An existing file is replaced, not appended to or followed.
	if err := writePasswordFile(a); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(a); fi.Size() != 8 {
		t.Errorf("size %d", fi.Size())
	}
}
