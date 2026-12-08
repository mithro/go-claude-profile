package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// nativeInstall makes PATH's claude the native installer's link to
// versions/<installed>, and the running session (PID 500 of sessionWorld)
// run versions/<running>, deleted when deleted is set.
func nativeInstall(f *fixture, installed, running string, deleted bool) {
	f.t.Helper()
	versions := f.nativeClaude(installed)
	target := filepath.Join(versions, running)
	if deleted {
		target += " (deleted)"
	}
	if err := os.Symlink(target, filepath.Join(f.d.ProcRoot, "500", "exe")); err != nil {
		f.t.Fatal(err)
	}
}

// nativeClaude makes PATH's claude the native installer's link to
// versions/<installed> in the fake home, and returns that directory: the
// installed version is then read from the link, and claude --version is
// never run (by the picker's loaders either, beside a test's own runs).
func (f *fixture) nativeClaude(installed string) string {
	f.t.Helper()
	versions := filepath.Join(f.home, ".local", "share", "claude", "versions")
	f.write(filepath.Join(versions, installed), "#!/bin/sh\nexit 0\n", 0o755)
	if err := os.Remove(filepath.Join(f.bin, "claude")); err != nil {
		f.t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(versions, installed), filepath.Join(f.bin, "claude")); err != nil {
		f.t.Fatal(err)
	}
	return versions
}

// ranVersion says whether claude --version was run.
func ranVersion(f *fixture) bool {
	for _, argv := range f.runs {
		if len(argv) == 2 && argv[1] == "--version" {
			return true
		}
	}
	return false
}

func TestSessionsOnADeletedVersion(t *testing.T) {
	f, _ := sessionWorld(t)
	nativeInstall(f, "2.1.339", "2.1.309", true)
	if code := f.run("claude-profile", "sessions", "--json"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	var out struct {
		InstalledVersion string `json:"installed_version"`
		Sessions         []map[string]any
	}
	if err := json.Unmarshal(f.out.Bytes(), &out); err != nil {
		t.Fatalf("%v\n%s", err, f.out)
	}
	// The installed version is the link's: claude is not run for it.
	if out.InstalledVersion != "2.1.339" || ranVersion(f) {
		t.Errorf("installed %q, runs %q", out.InstalledVersion, f.runs)
	}
	if len(out.Sessions) != 2 {
		t.Fatalf("sessions: %v", out.Sessions)
	}
	// The version is the file it runs, not the registry's 2.1.300.
	r, s := out.Sessions[0], out.Sessions[1]
	if r["version"] != "2.1.309" || r["binary_deleted"] != true || r["outdated"] != true {
		t.Errorf("running: %v", r)
	}
	if v, ok := s["binary_deleted"]; !ok || v != false || s["outdated"] != false {
		t.Errorf("suspended: binary_deleted %v (present %v), outdated %v", v, ok, s["outdated"])
	}

	if code := f.run("claude-profile", "sessions"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	if !strings.Contains(f.out.String(), "2.1.309 (deleted; installed 2.1.339)") {
		t.Errorf("text:\n%s", f.out)
	}
	if code := f.run("claude-profile", "show", "work"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	if !strings.Contains(f.out.String(), "1 not on the installed Claude Code 2.1.339 (1 on a deleted one)") {
		t.Errorf("show:\n%s", f.out)
	}
}

func TestSessionsOnTheInstalledVersion(t *testing.T) {
	f, _ := sessionWorld(t)
	nativeInstall(f, "2.1.339", "2.1.339", false)
	if code := f.run("claude-profile", "sessions", "--json"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	var out struct{ Sessions []map[string]any }
	if err := json.Unmarshal(f.out.Bytes(), &out); err != nil {
		t.Fatalf("%v\n%s", err, f.out)
	}
	if r := out.Sessions[0]; r["version"] != "2.1.339" || r["binary_deleted"] != false || r["outdated"] != false {
		t.Errorf("running: %v", r)
	}
}

func TestDoctorNotesOldVersions(t *testing.T) {
	f, _ := sessionWorld(t)
	nativeInstall(f, "2.1.339", "2.1.309", true)
	f.run("claude-profile", "doctor", "--configs=skip")
	want := "note  session " + sidRun + " (profile work, pid 500) runs Claude Code 2.1.309, whose file has been deleted (installed: 2.1.339): " +
		"type /restart in it to start it again on the installed one\n"
	if !strings.Contains(f.out.String(), want) {
		t.Errorf("doctor:\n%s", f.out)
	}

	f, _ = sessionWorld(t)
	nativeInstall(f, "2.1.339", "2.1.339", false)
	f.run("claude-profile", "doctor", "--configs=skip")
	if strings.Contains(f.out.String(), "/restart") {
		t.Errorf("doctor with every session up to date:\n%s", f.out)
	}
}

func TestMonitorOnADeletedVersion(t *testing.T) {
	f, _ := sessionWorld(t)
	nativeInstall(f, "2.1.339", "2.1.309", true)
	if code := f.run("claude-profile", "monitor", "--once", "--sample", "0"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	text := f.out.String()
	if !strings.Contains(text, "2.1.309!") ||
		!strings.HasSuffix(text, "\n1 session runs an old Claude Code (1 deleted): type /restart in it to start it again on 2.1.339, keeping the conversation.\n") {
		t.Errorf("--once:\n%s", text)
	}
	if code := f.run("claude-profile", "monitor", "--json", "--sample", "0"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	var out struct {
		Installed string `json:"installed_version"`
		Sessions  []map[string]any
	}
	if err := json.Unmarshal(f.out.Bytes(), &out); err != nil {
		t.Fatalf("%v\n%s", err, f.out)
	}
	if out.Installed != "2.1.339" || len(out.Sessions) == 0 {
		t.Fatalf("json: %+v", out)
	}
	for _, s := range out.Sessions {
		if s["session_id"] == sidRun && (s["binary_deleted"] != true || s["outdated"] != true || s["version"] != "2.1.309") {
			t.Errorf("the running session: %v", s)
		}
		if _, ok := s["binary_deleted"]; !ok {
			t.Errorf("binary_deleted missing: %v", s)
		}
	}
}

// The same version installed again: the session's file was deleted and
// another put in its place. It is counted (a /restart takes the new
// file), and said so without naming one version as two.
func TestSessionsOnAReplacedFile(t *testing.T) {
	f, _ := sessionWorld(t)
	nativeInstall(f, "2.1.339", "2.1.339", true)
	if code := f.run("claude-profile", "sessions"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	if !strings.Contains(f.out.String(), "2.1.339 (file replaced)") || strings.Contains(f.out.String(), "installed 2.1.339") {
		t.Errorf("text:\n%s", f.out)
	}
	f.run("claude-profile", "doctor", "--configs=skip")
	want := "note  session " + sidRun + " (profile work, pid 500) runs Claude Code 2.1.339, whose file has since been replaced by another install of it: " +
		"type /restart in it to start it again on the installed one\n"
	if !strings.Contains(f.out.String(), want) {
		t.Errorf("doctor:\n%s", f.out)
	}
}
