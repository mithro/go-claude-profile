package cli

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

var timerEnabled = []string{"systemctl", "--user", "is-enabled", "--quiet", "systemd-tmpfiles-clean.timer"}

// controllers delegates cpu, memory and pids to the fake user manager.
func (f *fixture) controllers() {
	f.t.Helper()
	f.write(filepath.Join(f.root, "cgroup", "user.slice", "user-1000.slice", "user@1000.service", "cgroup.controllers"), "cpu memory pids\n", 0o644)
}

// claudeIsProfile puts a claude symlink to claude-profile ahead of the real
// claude on PATH, as the README says to, and returns it.
func (f *fixture) claudeIsProfile() string {
	f.t.Helper()
	dir := filepath.Join(f.root, "links")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		f.t.Fatal(err)
	}
	link := filepath.Join(dir, "claude")
	if err := os.Symlink(f.d.Self, link); err != nil {
		f.t.Fatal(err)
	}
	f.d.Env["PATH"] = dir + ":" + f.bin
	return link
}

// failRuns makes the fake Run fail for each argv given, recording every run.
func (f *fixture) failRuns(argvs ...[]string) {
	f.d.Run = func(argv, env []string, stdin io.Reader, stdout, stderr io.Writer) error {
		f.runs = append(f.runs, argv)
		for _, a := range argvs {
			if slices.Equal(a, argv) {
				return errors.New("exit status 3")
			}
		}
		return nil
	}
}

func (f *fixture) wantOut(want, dontWant []string) {
	f.t.Helper()
	for _, w := range want {
		if !strings.Contains(f.out.String(), w) {
			f.t.Errorf("output lacks %q:\n%s", w, f.out)
		}
	}
	for _, w := range dontWant {
		if strings.Contains(f.out.String(), w) {
			f.t.Errorf("output has %q:\n%s", w, f.out)
		}
	}
}

// On a host where setup install never ran, doctor says so, rather than
// calling the files out of date.
func TestDoctorNotSetUp(t *testing.T) {
	f := newFixture(t)
	f.profile("default", "me@example.com")
	f.controllers()
	f.claudeIsProfile()
	f.failRuns(timerActive, timerEnabled)
	if code := f.run("claude-profile", "doctor"); code != exitFail {
		t.Fatalf("doctor: exit %d, want %d:\n%s", code, exitFail, f.out)
	}
	f.wantOut([]string{
		"FAIL  slice units: not set up; run claude-profile setup install\n",
		"FAIL  tmpfiles rule: not set up; run claude-profile setup install\n",
		"FAIL  tmpfiles cleanup timer: not enabled; run claude-profile setup install (or run: systemctl --user enable --now systemd-tmpfiles-clean.timer)\n",
	}, []string{"out of date"})
}

// Files setup install wrote that no longer match the config are out of
// date, and doctor names what differs.
func TestDoctorOutOfDate(t *testing.T) {
	f := newFixture(t)
	f.profile("default", "me@example.com")
	f.controllers()
	f.claudeIsProfile()
	f.run("claude-profile", "setup", "install")
	if code := f.run("claude-profile", "doctor"); code != exitOK {
		t.Fatalf("doctor after install: exit %d:\n%s", code, f.out)
	}
	f.wantOut([]string{"ok    slice units\n", "ok    tmpfiles rule\n", "ok    tmpfiles cleanup timer\n"}, nil)

	f.profile("work", "c@example.com")
	f.config(`{"tmp_dir": "~/other-tmp", "profiles": {"default": {"slice_limits": {"MemoryMax": "20G"}}}}`)
	if code := f.run("claude-profile", "doctor"); code != exitFail {
		t.Fatalf("doctor: exit %d, want %d:\n%s", code, exitFail, f.out)
	}
	f.wantOut([]string{
		"FAIL  slice units: out of date (claude-default.slice differs, claude-work.slice is missing); run claude-profile setup install; " +
			"until then profiles.default.slice_limits do not take effect\n",
		"FAIL  tmpfiles rule: out of date (claude-profile.conf differs); run claude-profile setup install\n",
	}, []string{"not set up"})
}

// A timer that is enabled but not running is not called "not set up".
func TestDoctorTimerEnabledNotActive(t *testing.T) {
	f := newFixture(t)
	f.profile("default", "me@example.com")
	f.controllers()
	f.claudeIsProfile()
	f.run("claude-profile", "setup", "install")
	f.failRuns(timerActive)
	if code := f.run("claude-profile", "doctor"); code != exitFail {
		t.Fatalf("doctor: exit %d, want %d:\n%s", code, exitFail, f.out)
	}
	f.wantOut([]string{"FAIL  tmpfiles cleanup timer: enabled but not active: exit status 3 (run: systemctl --user enable --now systemd-tmpfiles-clean.timer)\n"},
		[]string{"not set up"})
}

// Doctor says whether the claude a user types is claude-profile. When it
// is not, sessions get no scope, limits or temp dir: a warning, or a
// failure when config.json sets limits that then do not take effect.
func TestDoctorClaudeCommand(t *testing.T) {
	const bypass = "is not claude-profile, so sessions started as claude get no scope, limits or temp dir"
	cases := map[string]struct {
		config    string
		isProfile bool
		native    bool // the real claude only at ~/.local/bin/claude, PATH without it
		code      int
		want      []string
		dontWant  []string
	}{
		"is claude-profile": {`{}`, true, false, exitOK,
			[]string{"ok    claude command ", "/links/claude is claude-profile\n"}, []string{"warn", "FAIL"}},
		"is claude-profile, with limits": {`{"profiles": {"default": {"slice_limits": {"MemoryMax": "20G"}}}}`, true, false, exitOK,
			[]string{"ok    claude command "}, []string{"warn", "FAIL"}},
		"bypassed, default limits only": {`{}`, false, false, exitOK,
			[]string{"warn  claude command: ", "/bin/claude " + bypass + "; to fix, put a symlink named claude to ",
				", or start sessions with claude-profile (the profile picker), claude-profile run"}, []string{"FAIL"}},
		"bypassed by ~/.local/bin/claude": {`{}`, false, true, exitOK,
			[]string{"ok    claude binary ", "/home/.local/bin/claude\n", "warn  claude command: ", "/home/.local/bin/claude " + bypass}, []string{"FAIL"}},
		"bypassed, slice_limits": {`{"profiles": {"default": {"slice_limits": {"MemoryMax": "20G"}}}}`, false, false, exitFail,
			[]string{"FAIL  claude command: ", bypass + ", and profiles.default.slice_limits do not take effect for them; to fix"}, nil},
		"bypassed, session_limits": {`{"session_limits": {"MemoryMax": "4G"}, "profiles": {"work": {"session_limits": {"TasksMax": "10"}}}}`, false, false, exitFail,
			[]string{"FAIL  claude command: ", ", and profiles.work.session_limits, session_limits do not take effect for them"}, nil},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.profile("default", "me@example.com")
			f.profile("work", "w@example.com")
			f.controllers()
			f.config(tc.config)
			if tc.isProfile {
				f.claudeIsProfile()
			}
			if tc.native {
				if err := os.Rename(filepath.Join(f.bin, "claude"), filepath.Join(f.home, "claude")); err != nil {
					t.Fatal(err)
				}
				f.write(filepath.Join(f.home, ".local", "bin", "claude"), "#!/bin/sh\nexit 0\n", 0o755)
			}
			f.run("claude-profile", "setup", "install")
			if code := f.run("claude-profile", "doctor"); code != tc.code {
				t.Errorf("doctor: exit %d, want %d:\n%s%s", code, tc.code, f.out, f.errb)
			}
			f.wantOut(tc.want, tc.dontWant)
		})
	}
}

// Only the profiles whose own slice unit is missing or stale are named;
// all are when claude.slice itself is.
func TestDoctorNamesOnlyAffectedSliceLimits(t *testing.T) {
	f := newFixture(t)
	f.profile("default", "me@example.com")
	f.profile("work", "c@example.com")
	f.controllers()
	f.claudeIsProfile()
	f.config(`{"profiles": {"default": {"slice_limits": {"MemoryMax": "20G"}}, "work": {"slice_limits": {"MemoryMax": "10G"}}}}`)
	f.run("claude-profile", "setup", "install")
	units := filepath.Join(f.home, ".config", "systemd", "user")
	if err := os.Remove(filepath.Join(units, "claude-work.slice")); err != nil {
		t.Fatal(err)
	}
	if code := f.run("claude-profile", "doctor"); code != exitFail {
		t.Fatalf("doctor: exit %d, want %d:\n%s", code, exitFail, f.out)
	}
	f.wantOut([]string{"FAIL  slice units: out of date (claude-work.slice is missing); run claude-profile setup install; " +
		"until then profiles.work.slice_limits do not take effect\n"}, []string{"profiles.default.slice_limits"})
	f.run("claude-profile", "list")
	want := "claude-profile: warning: profiles.work.slice_limits do not take effect: the slice units are out of date"
	if !strings.Contains(f.errb.String(), want) || strings.Contains(f.errb.String(), "profiles.default") {
		t.Errorf("list stderr = %q, want only %q", f.errb, want)
	}

	f.run("claude-profile", "setup", "install")
	if err := os.Remove(filepath.Join(units, "claude.slice")); err != nil {
		t.Fatal(err)
	}
	f.run("claude-profile", "doctor")
	f.wantOut([]string{"until then profiles.default.slice_limits, profiles.work.slice_limits do not take effect\n"}, nil)
}

// claude-profile is recognised by its path (Self, whatever its name) and
// through a hard link, not only by the name claude-profile.
func TestDoctorClaudeCommandIsSelf(t *testing.T) {
	for _, hard := range []bool{false, true} {
		f := newFixture(t)
		f.profile("default", "me@example.com")
		f.controllers()
		f.d.Self = filepath.Join(f.root, "cprof")
		f.write(f.d.Self, "#!/bin/sh\nexit 0\n", 0o755)
		link := filepath.Join(f.home, "bin", "claude")
		if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
			t.Fatal(err)
		}
		mk := os.Symlink
		if hard {
			mk = os.Link
		}
		if err := mk(f.d.Self, link); err != nil {
			t.Fatal(err)
		}
		f.d.Env["PATH"] = filepath.Dir(link) + ":" + f.bin
		f.run("claude-profile", "setup", "install")
		if code := f.run("claude-profile", "doctor"); code != exitOK {
			t.Errorf("hard link %v: doctor exit %d:\n%s", hard, code, f.out)
		}
		f.wantOut([]string{"ok    claude binary " + filepath.Join(f.bin, "claude") + "\n",
			"ok    claude command " + link + " is claude-profile\n"}, []string{"warn"})
	}
}

// A claude found only at a home fallback is not on this PATH: the advice
// does not say to get ahead of it "on PATH" as if it were.
func TestDoctorClaudeCommandFallbackAdvice(t *testing.T) {
	f := newFixture(t)
	f.profile("default", "me@example.com")
	f.controllers()
	if err := os.Remove(filepath.Join(f.bin, "claude")); err != nil {
		t.Fatal(err)
	}
	native := filepath.Join(f.home, ".local", "bin", "claude")
	f.write(native, "#!/bin/sh\nexit 0\n", 0o755)
	f.run("claude-profile", "setup", "install")
	f.run("claude-profile", "doctor")
	f.wantOut([]string{native + " is not claude-profile", "; it is not on this PATH, but where Claude Code installs itself; to fix, put a symlink named claude to " +
		f.d.Self + " in a directory on PATH, ahead of " + filepath.Dir(native) + " where a login shell's PATH has it"},
		[]string{"in a directory ahead of"})
}

// A user manager that cannot be reached is not called "not enabled".
func TestDoctorTimerNoUserManager(t *testing.T) {
	f := newFixture(t)
	f.profile("default", "me@example.com")
	f.controllers()
	f.claudeIsProfile()
	f.run("claude-profile", "setup", "install")
	f.failRuns(timerActive, timerEnabled, []string{"systemctl", "--user", "show-environment"})
	f.run("claude-profile", "doctor")
	f.wantOut([]string{"FAIL  tmpfiles cleanup timer: cannot reach the systemd user manager (systemctl --user show-environment: exit status 3)"},
		[]string{"not enabled"})
}

// A directory ~/.claude-profile… that holds a profile's files was a
// profile before every name that starts with profile was reserved: doctor
// says it is not one now, and where the README says what to do. It is a
// note, and the exit status is what it would be without it. A directory
// holding neither file gets nothing, nor does ~/.claude-tmp (reserved
// always), nor one that extra_profiles names under another name, which is
// a profile.
func TestDoctorNotesAProfileUnderAReservedName(t *testing.T) {
	f := newFixture(t)
	f.profile("default", "me@example.com")
	f.controllers()
	f.claudeIsProfile()
	f.profile("profile-x", "x@example.com")
	f.write(filepath.Join(f.home, ".claude-profiles", ".credentials.json"), "{}", 0o600)
	f.write(filepath.Join(f.home, ".claude-profile-empty", "settings.json"), "{}", 0o644)
	f.profile("tmp", "t@example.com")
	f.run("claude-profile", "setup", "install")
	if code := f.run("claude-profile", "doctor"); code != exitOK {
		t.Fatalf("doctor: exit %d:\n%s", code, f.out)
	}
	note := func(name string) string {
		return "note  ~/.claude-" + name + " is not a profile: profile name \"" + name + "\" is reserved: " +
			"names that start with \"profile\" belong to the claude-profile program " +
			"(the README's Upgrading section says how to rename it or keep it under another name)\n"
	}
	f.wantOut([]string{note("profile-x"), note("profiles")}, []string{"profile-empty", "~/.claude-tmp"})

	f.config(`{"extra_profiles": {"px": "~/.claude-profile-x"}}`)
	f.run("claude-profile", "setup", "install")
	if code := f.run("claude-profile", "doctor"); code != exitOK {
		t.Fatalf("doctor with extra_profiles: exit %d:\n%s", code, f.out)
	}
	f.wantOut([]string{"ok    profile px (x@example.com)\n", note("profiles")}, []string{".claude-profile-x "})

	// One that ignore_profiles names is passed over, as discovery does.
	f.config(`{"extra_profiles": {"px": "~/.claude-profile-x"}, "ignore_profiles": ["profiles"]}`)
	f.run("claude-profile", "doctor")
	f.wantOut(nil, []string{"~/.claude-profile"})
}

// config.json that names a profile or a config with a name that starts
// with profile was valid before such names were reserved: doctor fails it,
// as any config.json it cannot load, and points at Upgrading. A name
// reserved always (tmp) gets no pointer.
func TestDoctorPointsAReservedKeyAtUpgrading(t *testing.T) {
	const pointer = "      %q was allowed before every name that starts with \"profile\" was reserved: " +
		"the README's Upgrading section says how to rename it, or keep its directory under another name\n"
	for body, name := range map[string]string{
		`{"profiles": {"profile-x": {}}}`:                  "profile-x",
		`{"configs": {"profile-x": {}}}`:                   "profile-x",
		`{"extra_profiles": {"profiles": "~/.claude-px"}}`: "profiles",
		`{"profiles": {"tmp": {}}}`:                        "",
	} {
		f := newFixture(t)
		f.profile("work", "w@example.com")
		f.config(body)
		if code := f.run("claude-profile", "doctor"); code != exitFail || !strings.Contains(f.out.String(), "FAIL  configuration: ") {
			t.Errorf("%s: exit %d, stdout %q", body, code, f.out)
		}
		if want := fmt.Sprintf(pointer, name); name != "" && !strings.Contains(f.out.String(), want) {
			t.Errorf("%s: stdout lacks %q:\n%s", body, want, f.out)
		}
		if name == "" && strings.Contains(f.out.String(), "README") {
			t.Errorf("%s: a pointer to Upgrading:\n%s", body, f.out)
		}
	}
}

// doctor says, as a note, when a profile has plugins and the timer that
// updates them is not installed or not active; with no plugins it says
// nothing about it.
func TestDoctorPluginsTimer(t *testing.T) {
	f := newFixture(t)
	f.profile("default", "me@example.com")
	work := f.profile("work", "w@example.com")
	f.write(filepath.Join(f.root, "cgroup", "user.slice", "user-1000.slice", "user@1000.service", "cgroup.controllers"), "cpu memory pids\n", 0o644)
	f.run("claude-profile", "doctor")
	f.wantOut(nil, []string{"plugins update timer", "are not updated"})

	f.write(filepath.Join(work, "plugins", "installed_plugins.json"),
		`{"version": 2, "plugins": {"data@synced": [{"scope": "user"}], "proj@mine": [{"scope": "project", "projectPath": "/p"}]}}`, 0o644)
	f.run("claude-profile", "doctor")
	f.wantOut(nil, []string{"are not updated"})

	f.write(filepath.Join(work, "plugins", "installed_plugins.json"), `{"version": 2, "plugins": {"tidy@mine": [{"scope": "user"}]}}`, 0o644)
	f.run("claude-profile", "doctor")
	f.wantOut([]string{"note  the plugins of profile work are not updated by the timer: not set up; run claude-profile setup install\n"}, nil)

	f.run("claude-profile", "setup", "install")
	if code := f.run("claude-profile", "doctor"); code != exitOK {
		t.Errorf("doctor after install: exit %d:\n%s", code, f.out)
	}
	f.wantOut([]string{"ok    plugins update timer\n"}, []string{"are not updated"})

	inactive := []string{"systemctl", "--user", "is-active", "--quiet", "claude-profile-plugins-update.timer"}
	f.failRuns(inactive)
	if code := f.run("claude-profile", "doctor"); code != exitOK {
		t.Errorf("doctor with the timer stopped: exit %d:\n%s", code, f.out)
	}
	f.wantOut([]string{"note  the plugins of profile work are not updated by the timer: claude-profile-plugins-update.timer is not active"}, nil)
}

// doctorFixture is a fixture in which every other check of doctor passes,
// so that its exit status is about the profiles: work, logged in, with the
// config base.
func doctorFixture(t *testing.T) (f *fixture, work string) {
	t.Helper()
	f = newFixture(t)
	f.controllers()
	f.config(`{"configs": {"base": {}}, "profiles": {"work": {"config": "base"}}}`)
	work = f.profile("work", "w@example.com")
	f.run("claude-profile", "setup", "install")
	if code := f.run("claude-profile", "doctor", "--configs=skip"); code != exitOK {
		t.Fatalf("doctor in a new fixture: exit %d:\n%s", code, f.out)
	}
	return f, work
}

func TestDoctorNamesTheSource(t *testing.T) {
	f, work := doctorFixture(t)
	f.layer("configs/base/settings.base.json", `{"model": "opus", "theme": "dark"}`)
	f.layer("profiles/work/settings.local.json", `{"theme": "light"}`)
	f.layer("configs/base/claude.host.json", `{"mcpServers": {"srv": {"command": "srv"}, "gone": null}}`)
	f.write(filepath.Join(work, "settings.json"), `{"model": "sonnet"}`, 0o644)
	f.write(filepath.Join(work, ".claude.json"), `{"oauthAccount": {"emailAddress": "w@example.com"}, "mcpServers": {"gone": {"command": "x"}}}`, 0o644)
	if code := f.run("claude-profile", "doctor"); code != exitFail {
		t.Errorf("exit %d", code)
	}
	f.wantOut([]string{
		"FAIL  profile work config (base): 4 differences; ",
		"      settings.json model: differs (from configs/base/settings.base.json)\n",
		"      settings.json theme: missing (from profiles/work/settings.local.json)\n",
		"      MCP server srv: missing (from configs/base/claude.host.json)\n",
		"      MCP server gone: present, and must be absent (from configs/base/claude.host.json)\n",
	}, nil)
}

// A listed file that is a link to nothing, or does not parse, or names a
// key of .claude.json that is not configuration, fails its profile, and the
// others are still checked.
func TestDoctorBrokenLink(t *testing.T) {
	for name, tc := range map[string]struct{ path, body, want string }{
		"a broken link": {"configs/base/settings.host.json", "", "configs/base/settings.host.json: a link that leads nowhere"},
		"a typo":        {"configs/base/settings.host.json", `{"model": `, "configs/base/settings.host.json: not a JSON object"},
		"a refused key": {"configs/base/claude.base.json", `{"projects": {}}`, "configs/base/claude.base.json: projects"},
	} {
		t.Run(name, func(t *testing.T) {
			f, _ := doctorFixture(t)
			f.config(`{"configs": {"base": {}}, "profiles": {"work": {"config": "base"}, "xtra": {"config": "clean"}}}`)
			f.profile("xtra", "x@example.com")
			f.run("claude-profile", "setup", "install")
			if tc.body != "" {
				f.layer(tc.path, tc.body)
			} else {
				f.layer("configs/base/settings.base.json", `{}`)
				if err := os.Symlink(filepath.Join(f.home, "nowhere"), f.layerPath(tc.path)); err != nil {
					t.Fatal(err)
				}
			}
			if code := f.run("claude-profile", "doctor"); code != exitFail {
				t.Errorf("exit %d", code)
			}
			f.wantOut([]string{"FAIL  profile work config (base): " + tc.want, "ok    profile xtra config (clean)\n"}, nil)
		})
	}
}

// A directory of listed files that is a link to nothing fails its profile
// too: its files are not merely missing.
func TestDoctorBrokenDirectoryLink(t *testing.T) {
	f, _ := doctorFixture(t)
	if err := os.MkdirAll(f.layerPath("configs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(f.home, "nonexistent", "dir"), f.layerPath("configs/base")); err != nil {
		t.Fatal(err)
	}
	if code := f.run("claude-profile", "doctor"); code != exitFail {
		t.Errorf("exit %d", code)
	}
	f.wantOut([]string{"FAIL  profile work config (base): configs/base/settings.base.json: " + f.layerPath("configs/base") + ": a link that leads nowhere"}, []string{"none of its settings files exists"})
}

// A profile with no config recorded, and no entry at all, has its files
// all the same.
func TestDoctorChecksAProfileWithNoConfig(t *testing.T) {
	f, work := doctorFixture(t)
	f.config(`{}`)
	f.layer("configs/base/settings.base.json", `{"model": "opus"}`)
	if code := f.run("claude-profile", "doctor"); code != exitFail {
		t.Errorf("exit %d", code)
	}
	f.wantOut([]string{"FAIL  profile work settings files: 1 difference; to mend, run claude-profile apply work ",
		"      settings.json model: missing (from configs/base/settings.base.json)\n"}, nil)
	f.write(filepath.Join(work, "settings.json"), `{"model": "opus"}`, 0o644)
	if code := f.run("claude-profile", "doctor"); code != exitOK {
		t.Errorf("matching: exit %d", code)
	}
	f.wantOut([]string{"ok    profile work settings files\n"}, nil)
	// One that ignore_profiles names is not looked at, whatever is recorded.
	f.write(filepath.Join(work, "settings.json"), `{}`, 0o644)
	f.config(`{"configs": {"base": {}}, "profiles": {"work": {"config": "base"}}, "ignore_profiles": ["work"]}`)
	f.run("claude-profile", "doctor")
	f.wantOut(nil, []string{"profile work"})
}

func TestDoctorUnmanagedIsANote(t *testing.T) {
	f, work := doctorFixture(t)
	f.config(`{}`)
	f.write(filepath.Join(work, "settings.json"), `{"model": "x"}`, 0o644)
	if code := f.run("claude-profile", "doctor"); code != exitOK {
		t.Errorf("exit %d", code)
	}
	f.wantOut([]string{"note  profile work: none of its settings files exists, so nothing is checked\n"}, []string{"profile work settings files", "FAIL"})
}

// Something recorded for a profile that is not there has no effect: said,
// for a list as for a config.
func TestDoctorEntryOfNoProfile(t *testing.T) {
	f, _ := doctorFixture(t)
	f.config(`{"profiles": {"wrok": {"settings_files": ["a.json"]}, "bare": {}}}`)
	if code := f.run("claude-profile", "doctor"); code != exitFail {
		t.Errorf("exit %d", code)
	}
	f.wantOut([]string{"FAIL  profile wrok settings files: the profile does not exist\n"}, []string{"profile bare"})
}

// ~/.claude is Claude Desktop's: that it differs from base is nothing to
// report.
func TestDoctorLeavesDefaultAlone(t *testing.T) {
	f, work := doctorFixture(t)
	f.layer("configs/base/settings.base.json", `{"model": "opus"}`)
	f.write(filepath.Join(work, "settings.json"), `{"model": "opus"}`, 0o644)
	def := f.profile("default", "me@example.com")
	f.write(filepath.Join(def, "settings.json"), `{"model": "sonnet"}`, 0o644)
	f.run("claude-profile", "setup", "install")
	before := f.desktop()
	if code := f.run("claude-profile", "doctor"); code != exitOK {
		t.Errorf("exit %d:\n%s", code, f.out)
	}
	var lines []string
	for _, l := range strings.Split(f.out.String(), "\n") {
		if strings.Contains(l, "profile default") {
			lines = append(lines, l)
		}
	}
	if want := []string{"note  profile default (me@example.com) is reserved for Claude Desktop: nothing is started or changed in it"}; !slices.Equal(lines, want) {
		t.Errorf("doctor says of default:\n%q\nwant %q", lines, want)
	}
	if !maps.Equal(before, f.desktop()) {
		t.Error("doctor changed ~/.claude")
	}
}

// The single file of before is read by nothing, which is said once; the
// profiles are checked by what is read.
func TestDoctorOldConfigJSON(t *testing.T) {
	f, work := doctorFixture(t)
	f.layer("configs/base/settings.base.json", `{"model": "opus"}`)
	f.write(filepath.Join(work, "settings.json"), `{"model": "opus"}`, 0o644)
	f.layer("config.json", `{"configs": {"old": {"from": "default"}}}`)
	if code := f.run("claude-profile", "doctor"); code != exitFail {
		t.Errorf("exit %d", code)
	}
	f.wantOut([]string{
		"FAIL  " + f.layerPath("config.json") + " is no longer read: move what it holds into config.local.json and settings files (see Configs in the README), then remove it\n",
		"ok    profile work config (base)\n",
	}, nil)
	if n := strings.Count(f.out.String(), "FAIL  "); n != 1 {
		t.Errorf("%d failed checks, want 1:\n%s", n, f.out)
	}
}

// apply refuses a profile that is not logged in, so doctor does not check
// it: with a config recorded or not, and whatever its files are like.
func TestDoctorDoesNotCheckAProfileNotLoggedIn(t *testing.T) {
	for name, body := range map[string]string{
		"with a config": `{"configs": {"base": {}}, "profiles": {"work": {"config": "base"}, "out": {"config": "base"}}}`,
		"with none":     `{"configs": {"base": {}}, "profiles": {"work": {"config": "base"}}}`,
	} {
		t.Run(name, func(t *testing.T) {
			f, work := doctorFixture(t)
			f.config(body)
			f.layer("configs/base/settings.base.json", `{"model": "opus"}`)
			f.write(filepath.Join(work, "settings.json"), `{"model": "opus"}`, 0o644)
			f.profile("out", "")
			f.run("claude-profile", "setup", "install")
			if code := f.run("claude-profile", "doctor"); code != exitOK {
				t.Errorf("exit %d", code)
			}
			f.wantOut([]string{"note  profile out: it is not logged in, so it is not checked; it can be applied only once it is logged in\n",
				"ok    profile work config (base)\n"}, []string{"FAIL", "apply out", "profile out config"})
		})
	}
}
