package discovery

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"testing"
	"time"
)

// recorder is a Roots.Open that notes every path opened.
type recorder struct{ opened []string }

func (rec *recorder) open(path string) (*os.File, error) {
	rec.opened = append(rec.opened, path)
	return OpenForRead(path)
}

// Only Chrome's preference files, DevToolsActivePort and /proc are ever
// opened: never extension storage, site data, cookies, saved passwords or
// tokens. Readable canaries in all of those would show in the output if
// anything read them.
func TestReadsOnlyChromeFiles(t *testing.T) {
	w := newWorld(t)
	ext := map[string]any{"extensions": map[string]any{"settings": map[string]any{
		ExtensionID: map[string]any{"manifest": map[string]any{"version": "1.0"}}}}}
	udd := w.userDataDir(filepath.Join(w.r.ConfigHome, "google-chrome"), map[string]profileSpec{
		"Default":   {info: map[string]any{"user_name": "user@example.com"}, prefs: map[string]any{}},
		"Profile 1": {prefs: ext},
	})
	w.writeJSON(filepath.Join(udd, "Default", "Secure Preferences"), ext)
	canaries := []string{
		filepath.Join("Local Extension Settings", ExtensionID, "000003.log"),
		filepath.Join("Local Extension Settings", ExtensionID, "000005.ldb"),
		filepath.Join("Local Extension Settings", ExtensionID, "LOCK"),
		filepath.Join("IndexedDB", "https_claude.ai_0.indexeddb.leveldb", "000003.log"),
		"Cookies", filepath.Join("Network", "Cookies"), "Extension Cookies", "Safe Browsing Cookies",
		"Login Data", "Login Data For Account", "Web Data",
	}
	for _, prof := range []string{"Default", "Profile 1"} {
		for _, f := range canaries {
			w.write(filepath.Join(udd, prof, f), "secret-canary")
		}
	}
	w.write(filepath.Join(udd, "DevToolsActivePort"), "41234\n")
	w.browser(100, udd, "--remote-debugging-port=0")
	w.symlink(lockHost+"-100", filepath.Join(udd, "SingletonLock"))

	rec := &recorder{}
	r := w.r
	r.Open = rec.open
	rep := Collect(r)
	out, err := json.Marshal(rep)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "secret-canary") {
		t.Error("extension storage or credentials leaked into the report")
	}
	allowed := map[string]bool{"Local State": true, "Preferences": true, "Secure Preferences": true,
		"DevToolsActivePort": true}
	procFiles := map[string]bool{"cmdline": true, "environ": true, "stat": true, "status": true}
	seen := map[string]bool{}
	for _, p := range rec.opened {
		base := filepath.Base(p)
		if strings.HasPrefix(p, w.r.ProcRoot+"/") {
			if !procFiles[base] {
				t.Errorf("opened %s", p)
			}
			continue
		}
		if !allowed[base] {
			t.Errorf("opened %s", p)
		}
		seen[base] = true
	}
	var names []string
	for n := range seen {
		names = append(names, n)
	}
	sort.Strings(names)
	if got := strings.Join(names, ","); got != "DevToolsActivePort,Local State,Preferences,Secure Preferences" {
		t.Errorf("opened %s: the hook is not on every read", got)
	}
	d := find(t, rep, udd)
	if d.Running == nil || d.Running.CDPPort == nil || *d.Running.CDPPort != 41234 || d.Lock.State != "live" {
		t.Errorf("dir = %+v", d)
	}
}

// A FIFO where Chrome keeps a file is reported, not waited on.
func TestFIFOsAreNotRead(t *testing.T) {
	w := newWorld(t)
	udd := w.userDataDir(filepath.Join(w.r.ConfigHome, "fifo"), map[string]profileSpec{"Default": {}})
	for _, p := range []string{filepath.Join(udd, "Default", "Preferences"), filepath.Join(udd, "DevToolsActivePort")} {
		if err := syscall.Mkfifo(p, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	w.browser(100, udd, "--remote-debugging-port=9222")
	done := make(chan Report)
	go func() { done <- Collect(w.r) }()
	select {
	case rep := <-done:
		if len(rep.Errors) != 1 || rep.Errors[0].Error != "Default/Preferences: not a regular file" {
			t.Errorf("errors = %+v", rep.Errors)
		}
		if b := find(t, rep, udd).Running; b == nil || b.CDPPort == nil || *b.CDPPort != 9222 {
			t.Errorf("running = %+v", b)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("blocked on a FIFO")
	}
}

// A JSON file larger than Chrome writes is not read.
func TestJSONSizeLimit(t *testing.T) {
	w := newWorld(t)
	udd := w.userDataDir(filepath.Join(w.r.ConfigHome, "big"), map[string]profileSpec{"Default": {prefs: map[string]any{}}})
	if err := os.Truncate(filepath.Join(udd, "Default", "Preferences"), maxJSONFile+1); err != nil {
		t.Fatal(err)
	}
	rep := Collect(w.r)
	if len(rep.Errors) != 1 || rep.Errors[0].Error != "Default/Preferences: too large to be one of Chrome's files; not read" {
		t.Errorf("errors = %+v", rep.Errors)
	}
	if err := os.Truncate(filepath.Join(udd, "Default", "Preferences"), maxJSONFile); err != nil {
		t.Fatal(err)
	}
	rep = Collect(w.r)
	if len(rep.Errors) != 1 || strings.Contains(rep.Errors[0].Error, "too large") {
		t.Errorf("at the limit: errors = %+v", rep.Errors)
	}
}
