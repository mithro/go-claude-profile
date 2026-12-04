package chromeproc

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func writeProc(t *testing.T, root, pid, file string, fields ...string) {
	t.Helper()
	dir := filepath.Join(root, pid)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := ""
	if len(fields) > 0 {
		body = strings.Join(fields, "\x00") + "\x00"
	}
	if err := os.WriteFile(filepath.Join(dir, file), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestScan(t *testing.T) {
	root := t.TempDir()
	writeProc(t, root, "100", "cmdline", "/opt/google/chrome/chrome", "--user-data-dir=/h/.config/chrome-nested-a",
		"--remote-debugging-port=9222", "--no-first-run")
	writeProc(t, root, "100", "environ", "HOME=/h", "DISPLAY=:2", "XAUTHORITY=/h/.Xauthority")
	writeProc(t, root, "101", "cmdline", "/opt/google/chrome/chrome", "--type=renderer", "--user-data-dir=/h/.config/chrome-nested-a")
	writeProc(t, root, "102", "cmdline", "/usr/lib/chromium/chromium", "--user-data-dir=/h/.config/chrome-purpose-d/",
		"--remote-debugging-port=abc")
	writeProc(t, root, "103", "cmdline", "/usr/bin/bash", "--user-data-dir=/x")
	writeProc(t, root, "104", "cmdline")
	writeProc(t, root, "105", "cmdline", "google-chrome-stable")
	writeProc(t, root, "105", "environ", "HOME=/h")
	writeProc(t, root, "106", "cmdline", "/opt/google/chrome/chrome", "--user-data-dir", "/separate/not/accepted")
	writeProc(t, root, "self", "cmdline", "/opt/google/chrome/chrome")
	writeProc(t, root, "abc", "cmdline", "/opt/google/chrome/chrome")

	got, err := scan(root, os.Getuid())
	if err != nil {
		t.Fatal(err)
	}
	want := []seen{
		{PID: 100, UserDataDir: "/h/.config/chrome-nested-a", DebugPort: 9222, Display: ":2"},
		{PID: 102, UserDataDir: "/h/.config/chrome-purpose-d/"},
		{PID: 105},
		{PID: 106},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Scan =\n %+v\nwant\n %+v", got, want)
	}

	if p, ok := byDir(got, "/h/.config/chrome-purpose-d"); !ok || p.PID != 102 {
		t.Errorf("ByUserDataDir(purpose-d) = %+v, %v", p, ok)
	}
	if p, ok := byDir(got, "/h/.config/chrome-nested-a/"); !ok || p.PID != 100 {
		t.Errorf("ByUserDataDir(nested-a/) = %+v, %v", p, ok)
	}
	if _, ok := byDir(got, "/h/.config/chrome-nested-b"); ok {
		t.Error("ByUserDataDir found a Chrome that is not running")
	}
	if _, ok := byDir(got, ""); ok {
		t.Error("ByUserDataDir(\"\") matched a Chrome without --user-data-dir")
	}
}

func TestScanMissingRoot(t *testing.T) {
	if _, err := scan(filepath.Join(t.TempDir(), "absent"), os.Getuid()); err == nil {
		t.Error("Scan of a missing root succeeded")
	}
}

func TestScanSwitchForms(t *testing.T) {
	root := t.TempDir()
	writeProc(t, root, "200", "cmdline", "chrome", "-type=renderer")
	writeProc(t, root, "201", "cmdline", "chrome", "-user-data-dir=/h/single", "-remote-debugging-port=9333")
	writeProc(t, root, "202", "cmdline", "chrome", "--user-data-dir=/h/before", "--", "--type=renderer", "--user-data-dir=/h/after")
	got, err := scan(root, os.Getuid())
	if err != nil {
		t.Fatal(err)
	}
	want := []seen{
		{PID: 201, UserDataDir: "/h/single", DebugPort: 9333},
		{PID: 202, UserDataDir: "/h/before"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Scan =\n %+v\nwant\n %+v", got, want)
	}
}

func TestScanRelativeDirAndSymlinks(t *testing.T) {
	root := t.TempDir()
	work := t.TempDir()
	real := filepath.Join(work, "profiles", "real")
	if err := os.MkdirAll(real, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(work, "link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	writeProc(t, root, "300", "cmdline", "chrome", "--user-data-dir=profiles/real")
	if err := os.Symlink(work, filepath.Join(root, "300", "cwd")); err != nil {
		t.Fatal(err)
	}
	writeProc(t, root, "301", "cmdline", "chrome", "--user-data-dir=rel/no-cwd")
	writeProc(t, root, "302", "cmdline", "chrome", "--user-data-dir="+link)

	got, err := scan(root, os.Getuid())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[0].UserDataDir != real || got[1].UserDataDir != "rel/no-cwd" || got[2].UserDataDir != link {
		t.Fatalf("Scan = %+v", got)
	}
	if p, ok := byDir(got[:1], link); !ok || p.PID != 300 {
		t.Errorf("ByUserDataDir(link) over the real dir = %+v, %v", p, ok)
	}
	if p, ok := byDir(got[2:], real); !ok || p.PID != 302 {
		t.Errorf("ByUserDataDir(real) over the link = %+v, %v", p, ok)
	}
	if _, ok := byDir(got[1:2], "rel/no-cwd"); ok {
		t.Error("ByUserDataDir matched a relative user-data-dir with no known cwd")
	}
}

func TestScanOnlyOurUID(t *testing.T) {
	root := t.TempDir()
	writeProc(t, root, "400", "cmdline", "chrome", "--user-data-dir=/h/a")
	got, err := scan(root, os.Getuid()+1)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Errorf("Scan for another uid = %+v, want nothing", got)
	}
}

// seen is what these tests check of a Process.
type seen struct {
	PID         int
	UserDataDir string
	DebugPort   int
	Display     string
}

func scan(root string, uid int) ([]seen, error) {
	ps, err := Scan(Roots{ProcRoot: root, UID: uid, Home: "/h", ConfigHome: "/h/.config"})
	var out []seen
	for _, p := range ps {
		out = append(out, seen{p.PID, p.UserDataDir, p.DebugPort, p.Display()})
	}
	return out, err
}

func byDir(ss []seen, dir string) (seen, bool) {
	var ps []Process
	for _, s := range ss {
		ps = append(ps, Process{PID: s.PID, UserDataDir: s.UserDataDir})
	}
	p, ok := ByUserDataDir(ps, dir)
	if !ok {
		return seen{}, false
	}
	for _, s := range ss {
		if s.PID == p.PID {
			return s, true
		}
	}
	return seen{}, false
}
