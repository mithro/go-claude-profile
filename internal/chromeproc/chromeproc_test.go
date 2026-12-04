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

	got, err := Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	want := []Process{
		{PID: 100, UserDataDir: "/h/.config/chrome-nested-a", DebugPort: 9222, Display: ":2"},
		{PID: 102, UserDataDir: "/h/.config/chrome-purpose-d/"},
		{PID: 105},
		{PID: 106},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Scan =\n %+v\nwant\n %+v", got, want)
	}

	if p, ok := ByUserDataDir(got, "/h/.config/chrome-purpose-d"); !ok || p.PID != 102 {
		t.Errorf("ByUserDataDir(purpose-d) = %+v, %v", p, ok)
	}
	if p, ok := ByUserDataDir(got, "/h/.config/chrome-nested-a/"); !ok || p.PID != 100 {
		t.Errorf("ByUserDataDir(nested-a/) = %+v, %v", p, ok)
	}
	if _, ok := ByUserDataDir(got, "/h/.config/chrome-nested-b"); ok {
		t.Error("ByUserDataDir found a Chrome that is not running")
	}
	if _, ok := ByUserDataDir(got, ""); ok {
		t.Error("ByUserDataDir(\"\") matched a Chrome without --user-data-dir")
	}
}

func TestScanMissingRoot(t *testing.T) {
	if _, err := Scan(filepath.Join(t.TempDir(), "absent")); err == nil {
		t.Error("Scan of a missing root succeeded")
	}
}
