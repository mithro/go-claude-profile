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
	versions := filepath.Join(f.home, ".local", "share", "claude", "versions")
	f.write(filepath.Join(versions, installed), "#!/bin/sh\nexit 0\n", 0o755)
	if err := os.Remove(filepath.Join(f.bin, "claude")); err != nil {
		f.t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(versions, installed), filepath.Join(f.bin, "claude")); err != nil {
		f.t.Fatal(err)
	}
	target := filepath.Join(versions, running)
	if deleted {
		target += " (deleted)"
	}
	if err := os.Symlink(target, filepath.Join(f.d.ProcRoot, "500", "exe")); err != nil {
		f.t.Fatal(err)
	}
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
