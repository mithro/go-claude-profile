package cli

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// A profile's name may have a dot anywhere but first or last, with no @
// (issue #90, the owner: "I can't create a profile named
// platform.wafer.space").
const (
	dotted      = "platform.wafer.space"
	dottedSlice = "claude-platform.wafer.space.slice"
)

// TestNewDottedProfileAndItsLauncher: new platform.wafer.space makes
// ~/.claude-platform.wafer.space, setup install links
// claude-platform.wafer.space and writes its slice, and that launcher
// starts Claude in the profile.
func TestNewDottedProfileAndItsLauncher(t *testing.T) {
	f := newFixture(t)
	f.layer("config.base.json", `{"default_config": "clean"}`)
	f.profile("default", "desktop@example.com")
	f.profile("platform", "other@example.com") // a name the dotted one starts with
	f.config(`{"link_dir": "~/bin"}`)
	f.fakeLogin()
	if code := f.run("claude-profile", "new", dotted); code != exitOK {
		t.Fatalf("new: exit %d: %s", code, f.errb)
	}
	dir := filepath.Join(f.home, ".claude-"+dotted)
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() || fi.Mode().Perm() != 0o700 {
		t.Fatalf("profile dir: %v, %v", fi, err)
	}
	// One spelling: no dashed twin is made for a name with no @.
	if _, err := os.Lstat(filepath.Join(f.home, ".claude-platform-wafer-space")); !os.IsNotExist(err) {
		t.Errorf("~/.claude-platform-wafer-space: %v", err)
	}

	if code := f.run("claude-profile", "setup", "install"); code != exitOK {
		t.Fatalf("setup install: exit %d: %s%s", code, f.out, f.errb)
	}
	link := filepath.Join(f.home, "bin", "claude-"+dotted)
	if fi, err := os.Lstat(link); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("launcher %s: %v, %v", link, fi, err)
	}
	if _, err := os.Lstat(filepath.Join(f.home, "bin", "claude-platform-wafer-space")); !os.IsNotExist(err) {
		t.Errorf("a dashed launcher: %v", err)
	}
	if _, err := os.Stat(filepath.Join(f.home, ".config", "systemd", "user", dottedSlice)); err != nil {
		t.Errorf("slice unit: %v", err)
	}

	f.execs = nil
	if code := f.run(link, "hello"); code != exitFail || len(f.execs) != 1 {
		t.Fatalf("launcher: exit %d, %d execs; stderr %s", code, len(f.execs), f.errb)
	}
	want := []string{"/usr/bin/systemd-run", "--user", "--scope", "--collect", "--quiet", "--same-dir",
		"--slice=" + dottedSlice, "--description=Claude " + dotted}
	if got := f.execs[0].argv; len(got) < len(want) || !slices.Equal(got[:len(want)], want) ||
		!slices.Equal(got[len(got)-2:], []string{filepath.Join(f.bin, "claude"), "hello"}) {
		t.Errorf("argv: %q", got)
	}
	env := envOf(f.execs[0].env)
	if env["CLAUDE_CONFIG_DIR"] != dir || env["CLAUDE_PROFILE"] != dotted {
		t.Errorf("CLAUDE_CONFIG_DIR = %q, CLAUDE_PROFILE = %q", env["CLAUDE_CONFIG_DIR"], env["CLAUDE_PROFILE"])
	}
}
