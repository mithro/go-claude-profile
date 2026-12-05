package chromeproc

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// fakeProc writes one process: its exe link (if exe is set), cmdline,
// environ and a stat with this start time.
func fakeProc(t *testing.T, root string, pid int, exe, cmdline, environ string, start int) {
	t.Helper()
	dir := filepath.Join(root, fmt.Sprint(pid))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if exe != "" {
		if err := os.Symlink(exe, filepath.Join(dir, "exe")); err != nil {
			t.Fatal(err)
		}
	}
	files := map[string]string{"cmdline": cmdline, "environ": environ,
		"stat": fmt.Sprintf("%d (x y) S 1 1 1 0 -1 0 0 0 0 0 0 0 0 0 20 0 1 0 %d 0 0", pid, start)}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// The union of what the launcher's and discovery's scanners each knew.
func TestScanUnion(t *testing.T) {
	root := t.TempDir()
	udd := t.TempDir()
	if err := os.WriteFile(filepath.Join(udd, "DevToolsActivePort"), []byte("41234\n/devtools/browser/x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Found by its executable although started under another name.
	fakeProc(t, root, 10, "/opt/google/chrome/chrome", "renamed\x00--user-data-dir="+udd+"\x00--remote-debugging-port=0\x00", "DISPLAY=:7\x00", 50)
	// A later browser on the same directory (a `chrome URL` handing over).
	fakeProc(t, root, 5, "/opt/google/chrome/chrome", "/opt/google/chrome/chrome\x00--user-data-dir="+udd+"\x00https://example.com/\x00", "", 90)
	// Found by its launcher name although the executable is unreadable.
	fakeProc(t, root, 11, "", "google-chrome-beta\x00-user-data-dir=/h/b\x00", "", 51)
	// The old headless shell.
	fakeProc(t, root, 12, "/opt/x/chrome-headless-shell", "/opt/x/chrome-headless-shell\x00--user-data-dir=/h/c\x00", "", 52)
	// Spaced: the single-dash form of a known switch is still split off,
	// and nothing after a bare -- counts.
	fakeProc(t, root, 13, "/opt/google/chrome/chrome", "/opt/google/chrome/chrome -user-data-dir=/h/d -- --type=renderer", "", 53)
	// Not a browser: a child, and another program.
	fakeProc(t, root, 14, "/opt/google/chrome/chrome", "/opt/google/chrome/chrome -type=gpu-process --user-data-dir=/h/e", "", 54)
	fakeProc(t, root, 15, "/usr/bin/python3", "python3\x00--user-data-dir=/h/f\x00", "", 55)

	ps, err := Scan(Roots{ProcRoot: root, UID: os.Getuid(), Home: "/h", ConfigHome: "/h/.config"})
	if err != nil {
		t.Fatal(err)
	}
	got := map[int]Process{}
	for _, p := range ps {
		got[p.PID] = p
	}
	if len(got) != 5 {
		t.Fatalf("got %d processes: %+v", len(got), ps)
	}
	if p := got[10]; p.CDPPort != 41234 || p.Display() != ":7" || p.Exe != "/opt/google/chrome/chrome" {
		t.Errorf("10: %+v", p)
	}
	if p := got[11]; p.UserDataDir != "/h/b" || p.Exe != "google-chrome-beta" {
		t.Errorf("11: %+v", p)
	}
	if p := got[12]; !p.IsHeadlessShell() {
		t.Errorf("12 is not a headless shell: %+v", p)
	}
	if p := got[13]; p.UserDataDir != "/h/d" {
		t.Errorf("13: %+v", p)
	}
	real := Realpath(udd)
	bs := Browsers(Roots{ProcRoot: root, UID: os.Getuid(), Home: "/h", ConfigHome: "/h/.config"})
	if b := bs[real]; b.PID != 10 {
		t.Errorf("oldest on the directory: %+v", b)
	}
	if b, ok := ByUserDataDir(ps, udd); !ok || b.PID != 10 {
		t.Errorf("ByUserDataDir: %+v %v", b, ok)
	}
}

// A FIFO where a /proc file should be is not read (that would block).
func TestScanSkipsFIFO(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "20")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(dir, "cmdline"), 0o644); err != nil {
		t.Fatal(err)
	}
	ps, err := Scan(Roots{ProcRoot: root, UID: os.Getuid()})
	if err != nil || len(ps) != 0 {
		t.Errorf("Scan = %+v, %v", ps, err)
	}
}
