package launch

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// FindClaude looks where Claude Code installs itself: each PATH entry,
// then the native installer's ~/.local/bin/claude, then a local npm
// install's ~/.claude/local/claude (a non-interactive ssh's PATH often
// lacks ~/.local/bin).
func TestFindClaude(t *testing.T) {
	const home = "/home/u"
	for _, tc := range []struct {
		name, path, home string
		execs            []string
		want             string
	}{
		{"on PATH", "/a:/opt/bin", home, []string{"/opt/bin/claude", home + "/.local/bin/claude"}, "/opt/bin/claude"},
		{"native installer", "/a", home, []string{home + "/.local/bin/claude", home + "/.claude/local/claude"}, home + "/.local/bin/claude"},
		{"local npm install", "", home, []string{home + "/.claude/local/claude"}, home + "/.claude/local/claude"},
		{"nowhere", "/a", home, nil, ""},
		// A relative HOME (or none) names no place to look.
		{"relative HOME", "", "home/u", []string{"home/u/.local/bin/claude"}, ""},
		{"no HOME", "", "", []string{".local/bin/claude"}, ""},
		// Relative PATH entries are read against the working directory, as
		// exec.LookPath refuses them (ErrDot): passed over.
		{"relative PATH entries", ".:bin:/opt/bin", "", []string{"claude", "bin/claude", "/opt/bin/claude"}, "/opt/bin/claude"},
		{"only relative PATH entries", ".:bin", "", []string{"claude", "bin/claude"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := FindClaude(tc.path, tc.home, func(p string) bool { return slices.Contains(tc.execs, p) }, nil)
			if got != tc.want || (err != nil) != (tc.want == "") {
				t.Fatalf("FindClaude = %q, %v; want %q", got, err, tc.want)
			}
			if err != nil && tc.home == home && (!strings.Contains(err.Error(), "~/.local/bin/claude") ||
				!strings.Contains(err.Error(), "~/.claude/local/claude")) {
				t.Errorf("the error does not say where it looked: %v", err)
			}
		})
	}
}

// A claude that is really claude-profile (a symlink to it) is skipped,
// on PATH as under HOME.
func TestFindClaudeSkipsClaudeProfile(t *testing.T) {
	root := t.TempDir()
	cp := filepath.Join(root, "bin", "claude-profile")
	shadow := filepath.Join(root, "shadow")
	home := filepath.Join(root, "home")
	real := filepath.Join(home, ".claude", "local", "claude")
	for _, d := range []string{filepath.Dir(cp), shadow, filepath.Join(home, ".local", "bin"), filepath.Dir(real)} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{cp, real} {
		if err := os.WriteFile(f, []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, l := range []string{filepath.Join(shadow, "claude"), filepath.Join(home, ".local", "bin", "claude")} {
		if err := os.Symlink(cp, l); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := FindClaude(shadow, home, IsExecutable, IsClaudeProfile); err != nil || got != real {
		t.Fatalf("FindClaude = %q, %v; want %q", got, err, real)
	}
}

// claude-profile is the tool under any name that starts claude-profile (a
// release's file as it was downloaded): a claude that leads to one is not
// Claude Code.
func TestIsToolName(t *testing.T) {
	for name, want := range map[string]bool{
		"claude-profile": true, "claude-profile-linux-amd64": true, "claude-profile-old": true, "claude-profile-": true,
		"claude-profileXXXXX": true, "claude-profiles": true, "claude-profile.new": true, "claude-profile_1.2": true,
		"claude": false, "claude-pro": false, "claude-work": false, "my-claude-profile": false, "claude-chrome": false, "cc": false, "": false,
	} {
		if got := IsToolName(name); got != want {
			t.Errorf("IsToolName(%q) = %v, want %v", name, got, want)
		}
		if got := IsClaudeProfile("/opt/x/" + name); got != want {
			t.Errorf("IsClaudeProfile(/opt/x/%s) = %v, want %v", name, got, want)
		}
	}
}
