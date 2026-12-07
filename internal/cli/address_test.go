package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/mithro/go-claude-profile/internal/term"
	"github.com/mithro/go-claude-profile/internal/tui"
)

// A profile may be named after its account (issue #39). addrSlice is its
// slice as systemd-escape writes it: the @ escaped, the dots as they are.
const (
	addr      = "me@example.com"
	addrSlice = `claude-me\x40example.com.slice`
)

// TestLaunchProfileNamedAfterAccount launches the profile me@example.com
// under each way of naming it, and then again from inside its slice.
func TestLaunchProfileNamedAfterAccount(t *testing.T) {
	limits := []string{"-p", "MemoryHigh=6G", "-p", "MemoryMax=8G", "-p", "MemorySwapMax=2G", "-p", "TasksMax=4096"}
	for name, tc := range map[string]struct {
		argv0  string
		args   []string
		env    string // CLAUDE_PROFILE
		desc   string
		passed []string // what Claude is given
	}{
		"--profile":      {"claude-profile", []string{"run", "--profile", addr, "--", "hello"}, "", "Claude " + addr, []string{"hello"}},
		"CLAUDE_PROFILE": {"claude-launch", []string{"hello"}, addr, "Claude " + addr, []string{"hello"}},
		"symlink":        {"/home/u/bin/claude-" + addr, []string{"hello"}, "", "Claude " + addr + " [claude-" + addr + "]", []string{"--model", "fable", "hello"}},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.profile("default", "desktop@example.com")
			f.profile("me", "other@example.com") // a name the address starts with
			dir := f.profile(addr, addr)
			if dir != filepath.Join(f.home, ".claude-me@example.com") {
				t.Fatalf("dir = %q", dir)
			}
			f.config(`{"configs": {"claude-me@example.com": {"profile": "me@example.com", "args": ["--model", "fable"]}}}`)
			if tc.env != "" {
				f.d.Env["CLAUDE_PROFILE"] = tc.env
			}

			if code := f.run(tc.argv0, tc.args...); code != exitFail || len(f.execs) != 1 {
				t.Fatalf("exit %d, %d execs; stderr %s", code, len(f.execs), f.errb)
			}
			claude := append([]string{filepath.Join(f.bin, "claude")}, tc.passed...)
			want := append([]string{"/usr/bin/systemd-run", "--user", "--scope", "--collect", "--quiet", "--same-dir",
				"--slice=" + addrSlice, "--description=" + tc.desc}, limits...)
			want = append(append(want, "--"), claude...)
			if got := f.execs[0].argv; !slices.Equal(got, want) {
				t.Errorf("argv:\n got %q\nwant %q", got, want)
			}
			env := envOf(f.execs[0].env)
			if env["CLAUDE_CONFIG_DIR"] != dir || env["CLAUDE_PROFILE"] != addr {
				t.Errorf("CLAUDE_CONFIG_DIR = %q, CLAUDE_PROFILE = %q", env["CLAUDE_CONFIG_DIR"], env["CLAUDE_PROFILE"])
			}
			unit, err := os.ReadFile(filepath.Join(f.home, ".config", "systemd", "user", addrSlice))
			if err != nil || !strings.Contains(string(unit), "Description=Claude Code profile "+addr+"\n") {
				t.Errorf("slice unit: %q, %v", unit, err)
			}

			// From inside the profile's slice (the kernel shows the unit's
			// escaped name) Claude is started directly, in no new scope.
			f.execs = nil
			f.write(filepath.Join(f.root, "proc", "self", "cgroup"),
				`0::/user.slice/user-1000.slice/user@1000.service/claude.slice/`+addrSlice+`/run-p1-i1.scope`+"\n", 0o644)
			f.run(tc.argv0, tc.args...)
			if len(f.execs) != 1 || !slices.Equal(f.execs[0].argv, claude) {
				t.Errorf("inside the slice: execs %+v, want only %q; stderr %s", f.execs, claude, f.errb)
			}

			// The slice of profile me is another slice.
			f.execs = nil
			f.write(filepath.Join(f.root, "proc", "self", "cgroup"),
				"0::/user.slice/user-1000.slice/user@1000.service/claude.slice/claude-me.slice/run-p1-i1.scope\n", 0o644)
			f.run(tc.argv0, tc.args...)
			if len(f.execs) != 1 || !slices.Equal(f.execs[0].argv, want) {
				t.Errorf("inside claude-me.slice: execs %+v, want a new scope; stderr %s", f.execs, f.errb)
			}
		})
	}
}

// TestNewProfileNamedAfterAccount: new makes ~/.claude-me@example.com, and
// setup install its slice and a launcher named after it; list --json and
// which --json give the name as it is.
func TestNewProfileNamedAfterAccount(t *testing.T) {
	f := newFixture(t)
	f.profile("default", "desktop@example.com")
	f.config(`{"link_dir": "~/bin", "configs": {"claude-me@example.com": {"profile": "me@example.com"}}}`)
	f.fakeLogin()
	if code := f.run("claude-profile", "new", addr); code != exitOK {
		t.Fatalf("new: exit %d: %s", code, f.errb)
	}
	dir := filepath.Join(f.home, ".claude-me@example.com")
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() || fi.Mode().Perm() != 0o700 {
		t.Fatalf("profile dir: %v, %v", fi, err)
	}
	if got := dirNames(t, f.home); slices.ContainsFunc(got, func(n string) bool {
		return strings.HasPrefix(n, ".claude-") && n != ".claude-me@example.com" && n != ".claude-tmp"
	}) {
		t.Errorf("home holds %q", got)
	}

	if code := f.run("claude-profile", "setup", "install"); code != exitOK {
		t.Fatalf("setup install: exit %d: %s%s", code, f.out, f.errb)
	}
	if _, err := os.Stat(filepath.Join(f.home, ".config", "systemd", "user", addrSlice)); err != nil {
		t.Errorf("slice unit: %v", err)
	}
	if target, err := os.Readlink(filepath.Join(f.home, "bin", "claude-me@example.com")); err != nil || target != f.d.Self {
		t.Errorf("launcher claude-me@example.com -> %q, %v", target, err)
	}
	if code := f.run("claude-profile", "setup", "status"); code != exitOK {
		t.Errorf("setup status: exit %d: %s%s", code, f.out, f.errb)
	}

	if code := f.run("claude-profile", "list", "--json"); code != exitOK {
		t.Fatalf("list --json: exit %d: %s", code, f.errb)
	}
	var listed struct {
		Profiles []struct{ Name, Dir string }
		Configs  []struct{ Name, Profile string }
	}
	if err := json.Unmarshal(f.out.Bytes(), &listed); err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(listed.Profiles, func(p struct{ Name, Dir string }) bool { return p.Name == addr && p.Dir == dir }) {
		t.Errorf("list --json profiles = %+v", listed.Profiles)
	}
	if len(listed.Configs) != 1 || listed.Configs[0].Name != "claude-"+addr || listed.Configs[0].Profile != addr {
		t.Errorf("list --json configs = %+v", listed.Configs)
	}
}

// TestNewRefusesLookAlikes: what discovery would not take as a profile, new
// does not make.
func TestNewRefusesLookAlikes(t *testing.T) {
	f := newFixture(t)
	f.profile("default", "desktop@example.com")
	f.fakeLogin()
	for name, want := range map[string]string{
		"work.bak":         "a dot is only allowed in an email address",
		"me@example.com.":  "invalid profile name",
		".me@example.com":  "invalid profile name",
		"@example.com":     "invalid profile name",
		"Me@example.com":   "invalid profile name",
		"me@example.com@x": "more than one @",
		"me@example..com":  "invalid profile name",
		"a/../b@c":         "invalid profile name",
	} {
		if code := f.run("claude-profile", "new", name); code != exitUsage || !strings.Contains(f.errb.String(), want) {
			t.Errorf("new %s: exit %d, stderr %q, want exit %d and %q", name, code, f.errb, exitUsage, want)
		}
	}
	if got := dirNames(t, f.home); slices.ContainsFunc(got, func(n string) bool { return strings.HasPrefix(n, ".claude-") }) {
		t.Errorf("home holds %q", got)
	}
}

// TestMigrateToProfileNamedAfterAccount: a session moves into such a
// profile, and which and a resume by its ID find it there.
func TestMigrateToProfileNamedAfterAccount(t *testing.T) {
	f, _, work := migrateFixture(t)
	dst := f.profile(addr, addr)
	if got := f.run("claude-profile", "migrate", "--move", "--to", addr, sid); got != exitOK {
		t.Fatalf("exit %d: %s", got, f.errb)
	}
	if want := "moved session " + sid + " from work to " + addr; !strings.Contains(f.out.String(), want) {
		t.Errorf("output lacks %q:\n%s", want, f.out)
	}
	rel := filepath.Join("projects", "-src", sid+".jsonl")
	if exists(filepath.Join(work, rel)) || !exists(filepath.Join(dst, rel)) {
		t.Errorf("%s did not move", rel)
	}
	if got := f.run("claude-profile", "which", sid); got != exitOK || !strings.HasPrefix(f.out.String(), addr+"\t") {
		t.Errorf("which: exit %d, %q", got, f.out)
	}
	f.run("claude-profile", "run", "--", "--resume", sid)
	if len(f.execs) != 1 || !slices.Contains(f.execs[0].argv, "--slice="+addrSlice) || envOf(f.execs[0].env)["CLAUDE_CONFIG_DIR"] != dst {
		t.Errorf("resume: execs %+v; stderr %s", f.execs, f.errb)
	}
}

// TestPickerDrawsProfileNamedAfterAccount: the picker selects such a
// profile from its remembered row and draws it in the cell every profile
// has (a name longer than the cell is cut, as any is): every line is
// exactly as wide as the terminal, at either of its layouts.
func TestPickerDrawsProfileNamedAfterAccount(t *testing.T) {
	const long = "first.last@mail.example.com"
	sgr := regexp.MustCompile(`\x1b\[[0-9;]*m`)
	f := newFixture(t)
	f.profile("default", "desktop@example.com")
	f.profile("work", "c@example.com")
	f.profile(long, long)
	w, err := load(f.d)
	if err != nil {
		t.Fatal(err)
	}
	for _, width := range []int{160, 80} {
		m := tui.New(pickerRows(w), pickerProfiles(w), "profile:"+long)
		m.Update(tui.MsgResize{W: width, H: 40})
		if got := m.Selected(); got != long {
			t.Errorf("width %d: the remembered profile:%s selects %q", width, long, got)
		}
		lines := m.View()
		if screen := sgr.ReplaceAllString(strings.Join(lines, "\n"), ""); !strings.Contains(screen, "2 first.last@") {
			t.Errorf("width %d: no row for %s:\n%s", width, long, screen)
		}
		for _, l := range lines {
			if n := term.Width(sgr.ReplaceAllString(l, "")); n != width {
				t.Errorf("width %d: a line of %d columns: %q", width, n, l)
			}
		}
	}
}
