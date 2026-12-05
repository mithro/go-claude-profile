package prep

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWriteJSONIsAtomic(t *testing.T) {
	t.Run("a new file is 0600", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "Local State")
		if err := writeJSON(path, Obj{"a": 1}); err != nil {
			t.Fatal(err)
		}
		if st, err := os.Stat(path); err != nil || st.Mode().Perm() != 0o600 {
			t.Errorf("%v %v", st, err)
		}
		if got := listDir(t, dir); len(got) != 1 {
			t.Errorf("left behind: %v", got)
		}
	})
	t.Run("an existing file keeps its mode", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "Local State")
		os.WriteFile(path, []byte(`{"old": true}`), 0o644)
		os.Chmod(path, 0o644)
		if err := writeJSON(path, Obj{"new": true}); err != nil {
			t.Fatal(err)
		}
		st, err := os.Stat(path)
		if err != nil || st.Mode().Perm() != 0o644 {
			t.Errorf("%v %v", st, err)
		}
		if p := readJSONT(t, path); p["new"] != true || p["old"] != nil {
			t.Errorf("%v", p)
		}
		if got := listDir(t, dir); len(got) != 1 {
			t.Errorf("left behind: %v", got)
		}
	})
	t.Run("a failed write leaves the old file whole and no temporary file", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "Local State")
		os.WriteFile(path, []byte(`{"old": true}`), 0o600)
		if err := writeJSON(path, Obj{"bad": make(chan int)}); err == nil {
			t.Fatal("no error")
		}
		if b, _ := os.ReadFile(path); string(b) != `{"old": true}` {
			t.Errorf("%q", b)
		}
		if got := listDir(t, dir); len(got) != 1 {
			t.Errorf("left behind: %v", got)
		}
	})
	t.Run("a directory it cannot write to is an error and nothing changes", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root writes anyway")
		}
		dir := t.TempDir()
		path := filepath.Join(dir, "Local State")
		os.WriteFile(path, []byte(`{"old": true}`), 0o600)
		os.Chmod(dir, 0o500)
		defer os.Chmod(dir, 0o700)
		if err := writeJSON(path, Obj{"new": true}); err == nil {
			t.Error("no error")
		}
		if b, _ := os.ReadFile(path); string(b) != `{"old": true}` {
			t.Errorf("%q", b)
		}
	})
}

func TestReadJSONEmptyFile(t *testing.T) {
	// A crash can leave a 0-byte file; Chrome starts afresh from one, and
	// so does claude-chrome rather than refuse every later start.
	for _, body := range []string{"", " \n"} {
		path := filepath.Join(t.TempDir(), "Local State")
		os.WriteFile(path, []byte(body), 0o600)
		o, ok, err := readJSON(path)
		if err != nil || !ok || o == nil || len(o) != 0 {
			t.Errorf("%q: %v %v %v", body, o, ok, err)
		}
	}
}
