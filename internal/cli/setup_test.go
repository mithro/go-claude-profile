package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mithro/go-claude-profile/internal/managed"
)

var (
	enableTimer = []string{"systemctl", "--user", "enable", "--now", "systemd-tmpfiles-clean.timer"}
	timerActive = []string{"systemctl", "--user", "is-active", "--quiet", "systemd-tmpfiles-clean.timer"}
)

// setup install makes one claude-XXX link in link_dir for each profile that
// can be started in and each config of config.json, and removes the links
// of its own that are named after nothing; status says what install would
// do and changes nothing; uninstall removes what install makes.
func TestSetupInstallStatusUninstall(t *testing.T) {
	f := newFixture(t)
	f.profile("default", "me@example.com")
	f.profile("work", "c@example.com")
	f.profile("home", "h@example.com")
	f.profile("me@example.com", "me@example.com")
	f.config(`{"link_dir": "~/bin", "configs": {"proj": {"from": "clean"}, "work": {"from": "clean"}}}`)
	// What is in link_dir already. Its own: claude-w, which names nothing
	// now (an earlier version made it for a launch preset), claude-work
	// and claude-clean, which someone made for the built-in config. Not
	// its own: a claude made by hand, a link to another program, a file.
	bin := filepath.Join(f.home, "bin")
	f.write(filepath.Join(bin, "claude-mine"), "#!/bin/sh\n", 0o755)
	for name, target := range map[string]string{
		"claude-w": f.d.Self, "claude-work": f.d.Self, "claude-clean": f.d.Self,
		"claude": f.d.Self, "claude-other": filepath.Join(f.bin, "claude"),
	} {
		if err := os.Symlink(target, filepath.Join(bin, name)); err != nil {
			t.Fatal(err)
		}
	}
	start := []string{"claude", "claude-clean", "claude-mine", "claude-other", "claude-w", "claude-work"}
	// The profile me@example.com is linked under its dashed spelling too.
	installed := []string{"claude", "claude-clean", "claude-home", "claude-me-example-com", "claude-me@example.com", "claude-mine", "claude-other", "claude-proj", "claude-work"}
	others := []string{"claude", "claude-clean", "claude-mine", "claude-other"}
	lines := func(what string, want map[string][]string) {
		t.Helper()
		n := 0
		for status, names := range want {
			for _, name := range names {
				n++
				if line := fmt.Sprintf("%-12s %s\n", status, filepath.Join(bin, name)); !strings.Contains(f.out.String(), line) {
					t.Errorf("%s lacks %q:\n%s", what, line, f.out)
				}
			}
		}
		if got := strings.Count(f.out.String(), bin+"/"); got != n {
			t.Errorf("%s has %d lines about %s, want %d:\n%s", what, got, bin, n, f.out)
		}
	}

	if code := f.run("claude-profile", "setup", "status"); code != exitFail {
		t.Errorf("status before install: exit %d, want %d", code, exitFail)
	}
	lines("status before install", map[string][]string{
		"would link": {"claude-home", "claude-me-example-com", "claude-me@example.com", "claude-proj"}, "ok": {"claude-work"},
		"kept": {"claude-clean"}, "would remove": {"claude-w"}})
	if got := dirNames(t, bin); !slices.Equal(got, start) {
		t.Errorf("status changed %s: %q", bin, got)
	}
	if code := f.run("claude-profile", "setup", "install"); code != exitOK {
		t.Fatalf("install: exit %d: %s%s", code, f.out, f.errb)
	}
	units := filepath.Join(f.home, ".config", "systemd", "user")
	for _, n := range []string{"claude.slice", "claude-default.slice", "claude-work.slice"} {
		if _, err := os.Stat(filepath.Join(units, n)); err != nil {
			t.Errorf("%s: %v", n, err)
		}
	}
	if _, err := os.Stat(filepath.Join(f.home, ".config", "user-tmpfiles.d", "claude-profile.conf")); err != nil {
		t.Errorf("tmpfiles rule: %v", err)
	}
	lines("install", map[string][]string{
		"linked": {"claude-home", "claude-me-example-com", "claude-me@example.com", "claude-proj"}, "ok": {"claude-work"},
		"kept": {"claude-clean"}, "removed": {"claude-w"}})
	if got := dirNames(t, bin); !slices.Equal(got, installed) {
		t.Errorf("after install %s holds %q, want %q", bin, got, installed)
	}
	for _, n := range []string{"claude-home", "claude-me-example-com", "claude-me@example.com", "claude-proj", "claude-work"} {
		if target, err := os.Readlink(filepath.Join(bin, n)); err != nil || target != f.d.Self {
			t.Errorf("%s -> %q, %v; want %s", n, target, err, f.d.Self)
		}
	}
	if !slices.ContainsFunc(f.runs, func(a []string) bool { return slices.Equal(a, reload) }) {
		t.Errorf("no daemon-reload in %q", f.runs)
	}

	if !slices.ContainsFunc(f.runs, func(a []string) bool { return slices.Equal(a, enableTimer) }) {
		t.Errorf("no timer enable in %q", f.runs)
	}

	f.runs = nil
	if code := f.run("claude-profile", "setup", "install"); code != exitOK {
		t.Errorf("second install: exit %d", code)
	}
	lines("second install", map[string][]string{
		"ok": {"claude-home", "claude-me-example-com", "claude-me@example.com", "claude-proj", "claude-work"}, "kept": {"claude-clean"}})
	if slices.ContainsFunc(f.runs, func(a []string) bool { return slices.Equal(a, reload) }) {
		t.Errorf("second install repeated daemon-reload: %q", f.runs)
	}
	if !strings.Contains(f.out.String(), "enabled  systemd-tmpfiles-clean.timer") {
		t.Errorf("install output lacks timer report: %q", f.out)
	}
	f.runs = nil
	if code := f.run("claude-profile", "setup", "status"); code != exitOK || len(f.runs) != 0 {
		t.Errorf("status: exit %d, runs %q", code, f.runs)
	}
	if code := f.run("claude-profile", "setup", "status"); code != exitOK {
		t.Errorf("status after install: exit %d: %s", code, f.out)
	}
	// A link that is missing, and one that would be removed, are each a
	// status of 1.
	if err := os.Remove(filepath.Join(bin, "claude-home")); err != nil {
		t.Fatal(err)
	}
	if code := f.run("claude-profile", "setup", "status"); code != exitFail || !strings.Contains(f.out.String(), "would link   "+filepath.Join(bin, "claude-home")+"\n") {
		t.Errorf("status with a link missing: exit %d: %s", code, f.out)
	}
	if code := f.run("claude-profile", "setup", "install"); code != exitOK {
		t.Errorf("install again: exit %d: %s%s", code, f.out, f.errb)
	}
	if err := os.Symlink(f.d.Self, filepath.Join(bin, "claude-stale")); err != nil {
		t.Fatal(err)
	}
	if code := f.run("claude-profile", "setup", "status"); code != exitFail || !strings.Contains(f.out.String(), "would remove "+filepath.Join(bin, "claude-stale")+"\n") {
		t.Errorf("status with a link to remove: exit %d: %s", code, f.out)
	}

	if code := f.run("claude-profile", "setup", "uninstall"); code != exitOK {
		t.Fatalf("uninstall: exit %d: %s", code, f.errb)
	}
	if _, err := os.Stat(filepath.Join(units, "claude.slice")); !os.IsNotExist(err) {
		t.Errorf("claude.slice still there: %v", err)
	}
	if got := dirNames(t, bin); !slices.Equal(got, others) {
		t.Errorf("after uninstall %s holds %q, want %q", bin, got, others)
	}
	lines("uninstall", map[string][]string{
		"removed": {"claude-home", "claude-me-example-com", "claude-me@example.com", "claude-proj", "claude-stale", "claude-work"}, "kept": {"claude-clean"}})
}

// setup uninstall removes the launcher links setup install makes and the
// ones it would remove, whether or not install ran first, and nothing else
// in link_dir: not a link under a name install never gives one, and not a
// link someone made that is named after the default profile.
func TestSetupUninstallRemovesItsOwnLinks(t *testing.T) {
	f := newFixture(t)
	f.profile("default", "me@example.com")
	f.profile("work", "c@example.com")
	bin := filepath.Join(f.home, "bin")
	f.write(filepath.Join(bin, "claude-mine"), "#!/bin/sh\n", 0o755)
	for _, name := range []string{"claude-w", "claude", "cc", "claude-work", "claude-default"} {
		if err := os.Symlink(f.d.Self, filepath.Join(bin, name)); err != nil {
			t.Fatal(err)
		}
	}
	if code := f.run("claude-profile", "setup", "uninstall"); code != exitOK {
		t.Fatalf("uninstall: exit %d: %s", code, f.errb)
	}
	for _, n := range []string{"claude-w", "claude-work"} {
		if want := "removed      " + filepath.Join(bin, n) + "\n"; !strings.Contains(f.out.String(), want) {
			t.Errorf("uninstall output lacks %q:\n%s", want, f.out)
		}
	}
	if got, want := dirNames(t, bin), []string{"cc", "claude", "claude-default", "claude-mine"}; !slices.Equal(got, want) {
		t.Errorf("after uninstall %s holds %q, want %q", bin, got, want)
	}
}

// What is in link_dir under a launcher's name and is not setup's own link
// is never replaced: a file, a link to another program, and a link to
// another copy of this one. Each is reported, the rest is done, and the
// status is 1 until it is out of the way.
func TestSetupInstallLeavesWhatIsNotItsOwnLink(t *testing.T) {
	f := newFixture(t)
	for _, n := range []string{"afile", "other", "copy", "fine"} {
		f.profile(n, n+"@example.com")
	}
	bin := filepath.Join(f.home, "bin")
	copyOf := filepath.Join(f.root, "elsewhere", "claude-profile")
	f.write(copyOf, "#!/bin/sh\nexit 0\n", 0o755)
	f.write(filepath.Join(bin, "claude-afile"), "#!/bin/sh\necho mine\n", 0o755)
	for name, target := range map[string]string{"claude-other": filepath.Join(f.bin, "claude"), "claude-copy": copyOf} {
		if err := os.Symlink(target, filepath.Join(bin, name)); err != nil {
			t.Fatal(err)
		}
	}
	foreign := func() []string {
		var out []string
		for _, line := range treeOf(t, bin) {
			if !strings.Contains(line, "claude-fine") {
				out = append(out, line)
			}
		}
		return out
	}
	before := foreign()
	check := func(what string, code int, fine string) {
		t.Helper()
		if code != exitFail {
			t.Errorf("%s: exit %d, want %d: %s%s", what, code, exitFail, f.out, f.errb)
		}
		for _, n := range []string{"claude-afile", "claude-copy", "claude-other"} {
			if want := "not managed  " + filepath.Join(bin, n) + "\n"; !strings.Contains(f.out.String(), want) {
				t.Errorf("%s lacks %q:\n%s", what, want, f.out)
			}
		}
		if want := fine + filepath.Join(bin, "claude-fine") + "\n"; !strings.Contains(f.out.String(), want) {
			t.Errorf("%s lacks %q:\n%s", what, want, f.out)
		}
		if after := foreign(); !slices.Equal(before, after) {
			t.Errorf("%s changed what is not its own:\n was %q\n now %q", what, before, after)
		}
	}
	check("status", f.run("claude-profile", "setup", "status"), "would link   ")
	check("install", f.run("claude-profile", "setup", "install"), "linked       ")
	// The rest of install was done all the same.
	if !slices.ContainsFunc(f.runs, func(a []string) bool { return slices.Equal(a, enableTimer) }) {
		t.Errorf("no timer enable in %q", f.runs)
	}
	check("status after install", f.run("claude-profile", "setup", "status"), "ok           ")
	if code := f.run("claude-profile", "setup", "uninstall"); code != exitOK {
		t.Errorf("uninstall: exit %d: %s%s", code, f.out, f.errb)
	}
	if got, want := dirNames(t, bin), []string{"claude-afile", "claude-copy", "claude-other"}; !slices.Equal(got, want) || !slices.Equal(before, foreign()) {
		t.Errorf("after uninstall %s holds %q, want %q unchanged", bin, got, want)
	}
}

// No link is made for what a launcher of that name would only refuse (the
// default profile, a profile in ignore_profiles), for the built-in configs,
// or under a program's name. With nothing to link, link_dir is not made.
func TestSetupInstallMakesNoLinkFor(t *testing.T) {
	f := newFixture(t)
	f.profile("default", "me@example.com")
	f.profile("old", "o@example.com")
	f.profile("chrome", "c@example.com")
	f.profile("profile", "p@example.com") // a directory, and no profile: the name is reserved
	// alias is another name for Claude Desktop's directory.
	if err := os.Symlink(filepath.Join(f.home, ".claude"), filepath.Join(f.root, "alias")); err != nil {
		t.Fatal(err)
	}
	f.config(`{"link_dir": "~/sub/bin", "ignore_profiles": ["old"], "extra_profiles": {"alias": "` + filepath.Join(f.root, "alias") + `"},
		"configs": {"old": {"from": "clean"}, "alias": {"from": "clean"}, "chrome": {"from": "clean"}}}`)
	if code := f.run("claude-profile", "setup", "install"); code != exitOK {
		t.Fatalf("install: exit %d: %s%s", code, f.out, f.errb)
	}
	if strings.Contains(f.out.String(), "linked") {
		t.Errorf("install linked something:\n%s", f.out)
	}
	if _, err := os.Lstat(filepath.Join(f.home, "sub")); !os.IsNotExist(err) {
		t.Errorf("link_dir was made for no link: %v", err)
	}
	if code := f.run("claude-profile", "setup", "status"); code != exitOK {
		t.Errorf("status: exit %d: %s%s", code, f.out, f.errb)
	}
}

// A link to this program under a name no link is ever given is removed
// even when a profile has the rest of the name (chrome): run as
// claude-chrome or claude-tmp the program only fails. The line says so.
func TestSetupRemovesAnOwnLinkUnderANameItNeverGives(t *testing.T) {
	for _, command := range []string{"install", "uninstall"} {
		f := newFixture(t)
		f.profile("default", "me@example.com")
		f.profile("chrome", "c@example.com")
		f.profile("work", "w@example.com")
		bin := filepath.Join(f.home, "bin")
		if err := os.MkdirAll(bin, 0o755); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"claude-chrome", "claude-tmp", "claude-profile", "claude-gone"} {
			if err := os.Symlink(f.d.Self, filepath.Join(bin, name)); err != nil {
				t.Fatal(err)
			}
		}
		if code := f.run("claude-profile", "setup", "status"); code != exitFail {
			t.Errorf("status: exit %d: %s", code, f.out)
		}
		for _, n := range []string{"claude-chrome", "claude-tmp"} {
			if want := "would remove " + filepath.Join(bin, n) + " (a launcher of that name can only fail)\n"; !strings.Contains(f.out.String(), want) {
				t.Errorf("status lacks %q:\n%s", want, f.out)
			}
		}
		if code := f.run("claude-profile", "setup", command); code != exitOK {
			t.Fatalf("%s: exit %d: %s%s", command, code, f.out, f.errb)
		}
		for n, note := range map[string]string{"claude-chrome": " (a launcher of that name can only fail)", "claude-tmp": " (a launcher of that name can only fail)", "claude-gone": ""} {
			if want := "removed      " + filepath.Join(bin, n) + note + "\n"; !strings.Contains(f.out.String(), want) {
				t.Errorf("%s lacks %q:\n%s", command, want, f.out)
			}
		}
		want := []string{"claude-profile", "claude-work"}
		if command == "uninstall" {
			want = []string{"claude-profile"}
		}
		if got := dirNames(t, bin); !slices.Equal(got, want) {
			t.Errorf("after %s %s holds %q, want %q", command, bin, got, want)
		}
	}
}

// A link_dir that does not exist is made when there is a link to put in it
// (not by status), a built-in config's name gets a link when a profile has
// it, and the link is the launcher of its profile.
func TestSetupInstallMakesLinkDirAndWorkingLinks(t *testing.T) {
	f := newFixture(t)
	f.profile("default", "me@example.com")
	f.profile("work", "c@example.com")
	f.profile("clean", "n@example.com")
	f.config(`{"link_dir": "~/sub/bin"}`)
	bin := filepath.Join(f.home, "sub", "bin")
	if code := f.run("claude-profile", "setup", "status"); code != exitFail || !strings.Contains(f.out.String(), "would link   "+filepath.Join(bin, "claude-work")+"\n") {
		t.Errorf("status: exit %d: %s%s", code, f.out, f.errb)
	}
	if _, err := os.Lstat(filepath.Join(f.home, "sub")); !os.IsNotExist(err) {
		t.Errorf("status made link_dir: %v", err)
	}
	if code := f.run("claude-profile", "setup", "install"); code != exitOK {
		t.Fatalf("install: exit %d: %s%s", code, f.out, f.errb)
	}
	if got, want := dirNames(t, bin), []string{"claude-clean", "claude-work"}; !slices.Equal(got, want) {
		t.Fatalf("%s holds %q, want %q", bin, got, want)
	}
	f.d.Env["CLAUDE_PROFILE"] = "clean"
	_, e, stderr := f.lastExec(filepath.Join(bin, "claude-work"), "hello")
	if env := envOf(e.env); env["CLAUDE_PROFILE"] != "work" || !slices.Contains(e.argv, "hello") {
		t.Errorf("the link started %q in %q; stderr %s", e.argv, env["CLAUDE_PROFILE"], stderr)
	}
}

// A link_dir that cannot be read stops nothing: it is said on stderr, and
// the units, the tmpfiles rule, the reload and the timer are done all the
// same. It is looked at before anything is written or removed.
func TestSetupWithALinkDirThatCannotBeRead(t *testing.T) {
	for name, make := range map[string]func(t *testing.T, bin string){
		"a file": func(t *testing.T, bin string) {
			if err := os.WriteFile(bin, []byte("x"), 0o644); err != nil {
				t.Fatal(err)
			}
		},
		"no permission": func(t *testing.T, bin string) {
			if os.Getuid() == 0 {
				t.Skip("root reads every directory")
			}
			if err := os.Mkdir(bin, 0o000); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { os.Chmod(bin, 0o755) })
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.profile("default", "me@example.com")
			f.profile("work", "c@example.com") // a link to make
			bin := filepath.Join(f.home, "bin")
			make(t, bin)
			f.config(`{"link_dir": "~/bin"}`)
			warning := "warning: launcher links in " + bin + " were not looked at: "
			units := filepath.Join(f.home, ".config", "systemd", "user")
			rule := filepath.Join(f.home, ".config", "user-tmpfiles.d", "claude-profile.conf")

			if code := f.run("claude-profile", "setup", "status"); code != exitFail || !strings.Contains(f.errb.String(), warning) {
				t.Errorf("status before install: exit %d, stderr %q", code, f.errb)
			}
			if code := f.run("claude-profile", "setup", "install"); code != exitOK {
				t.Errorf("install: exit %d: %s%s", code, f.out, f.errb)
			}
			if !strings.Contains(f.errb.String(), warning) {
				t.Errorf("install stderr lacks %q: %q", warning, f.errb)
			}
			for _, p := range []string{filepath.Join(units, "claude.slice"), rule} {
				if _, err := os.Stat(p); err != nil {
					t.Error(err)
				}
			}
			for _, want := range [][]string{reload, enableTimer} {
				if !slices.ContainsFunc(f.runs, func(a []string) bool { return slices.Equal(a, want) }) {
					t.Errorf("no %q in %q", want, f.runs)
				}
			}
			if code := f.run("claude-profile", "setup", "status"); code != exitOK || !strings.Contains(f.errb.String(), warning) {
				t.Errorf("status after install: exit %d, stderr %q", code, f.errb)
			}
			f.runs = nil
			if code := f.run("claude-profile", "setup", "uninstall"); code != exitOK {
				t.Errorf("uninstall: exit %d: %s%s", code, f.out, f.errb)
			}
			if !strings.Contains(f.errb.String(), warning) {
				t.Errorf("uninstall stderr lacks %q: %q", warning, f.errb)
			}
			for _, p := range []string{filepath.Join(units, "claude.slice"), rule} {
				if _, err := os.Stat(p); !os.IsNotExist(err) {
					t.Errorf("%s is still there: %v", p, err)
				}
			}
			if !slices.ContainsFunc(f.runs, func(a []string) bool { return slices.Equal(a, reload) }) {
				t.Errorf("uninstall: no daemon-reload in %q", f.runs)
			}
		})
	}
}

func TestSetupInstallFailsWhenTimerEnableFails(t *testing.T) {
	f := newFixture(t)
	f.profile("default", "me@example.com")
	f.d.Run = func(argv, env []string, stdin io.Reader, stdout, stderr io.Writer) error {
		f.runs = append(f.runs, argv)
		if slices.Equal(argv, enableTimer) {
			return errors.New("boom")
		}
		return nil
	}
	if code := f.run("claude-profile", "setup", "install"); code != exitFail {
		t.Errorf("exit %d, want %d", code, exitFail)
	}
	if !strings.Contains(f.errb.String(), "systemd-tmpfiles-clean.timer") {
		t.Errorf("stderr = %q", f.errb)
	}
}

func TestSetupReportsForeignFiles(t *testing.T) {
	f := newFixture(t)
	f.profile("default", "me@example.com")
	f.write(filepath.Join(f.home, ".config", "systemd", "user", "claude.slice"), "[Slice]\n", 0o644)
	if code := f.run("claude-profile", "setup", "install"); code != exitFail {
		t.Errorf("exit %d, want %d", code, exitFail)
	}
	if !strings.Contains(f.out.String(), "not managed") {
		t.Errorf("output = %q", f.out.String())
	}
	if data, _ := os.ReadFile(filepath.Join(f.home, ".config", "systemd", "user", "claude.slice")); string(data) != "[Slice]\n" {
		t.Error("a foreign unit was overwritten")
	}
}

func TestDoctor(t *testing.T) {
	f := newFixture(t)
	f.profile("default", "me@example.com")
	f.profile("work", "c@example.com")
	f.write(filepath.Join(f.root, "cgroup", "user.slice", "user-1000.slice", "user@1000.service", "cgroup.controllers"), "cpu memory pids\n", 0o644)
	f.config(`{"profiles": {"work": {"account": "c@example.com"}}}`)
	f.run("claude-profile", "setup", "install")

	if code := f.run("claude-profile", "doctor"); code != exitOK {
		t.Fatalf("doctor: exit %d:\n%s", code, f.out)
	}
	f.config(`{"profiles": {"work": {"account": "w@example.com"}}}`)
	if code := f.run("claude-profile", "doctor"); code != exitFail {
		t.Fatalf("doctor with problems: exit %d", code)
	}
	for _, want := range []string{"FAIL  profile work: logged in as c@example.com, expected w@example.com"} {
		if !strings.Contains(f.out.String(), want) {
			t.Errorf("doctor output lacks %q:\n%s", want, f.out)
		}
	}
}

func TestDoctorFailsWhenTmpfilesTimerInactive(t *testing.T) {
	f := newFixture(t)
	f.profile("default", "me@example.com")
	f.write(filepath.Join(f.root, "cgroup", "user.slice", "user-1000.slice", "user@1000.service", "cgroup.controllers"), "cpu memory pids\n", 0o644)
	f.run("claude-profile", "setup", "install")
	if code := f.run("claude-profile", "doctor"); code != exitOK {
		t.Fatalf("doctor: exit %d:\n%s", code, f.out)
	}
	if !slices.ContainsFunc(f.runs, func(a []string) bool { return slices.Equal(a, timerActive) }) {
		t.Errorf("no is-active check in %q", f.runs)
	}
	f.d.Run = func(argv, env []string, stdin io.Reader, stdout, stderr io.Writer) error {
		if slices.Equal(argv, timerActive) {
			return errors.New("inactive")
		}
		return nil
	}
	if code := f.run("claude-profile", "doctor"); code != exitFail {
		t.Fatalf("doctor: exit %d, want %d", code, exitFail)
	}
	for _, want := range []string{"FAIL  tmpfiles cleanup timer", "run: systemctl --user enable --now systemd-tmpfiles-clean.timer"} {
		if !strings.Contains(f.out.String(), want) {
			t.Errorf("doctor output lacks %q:\n%s", want, f.out)
		}
	}
}

// setup install links both spellings of an address, for a profile and for
// a config, and leaves either link while the profile or config is there.
func TestSetupInstallLinksBothSpellings(t *testing.T) {
	f := newFixture(t)
	f.profile("default", "d@example.com")
	f.profile("me-example-org", "me@example.org")
	f.profile("work", "w@example.com")
	f.config(`{"link_dir": "~/bin", "configs": {"cfg@example.net": {"from": "clean"}}}`)
	if code := f.run("claude-profile", "setup", "install"); code != exitOK {
		t.Fatalf("install: exit %d: %s%s", code, f.out, f.errb)
	}
	links := dirNames(t, filepath.Join(f.home, "bin"))
	for _, want := range []string{"claude-me-example-org", "claude-me@example.org", "claude-cfg@example.net", "claude-cfg-example-net", "claude-work"} {
		if !slices.Contains(links, want) {
			t.Errorf("no %s: %q", want, links)
		}
	}
	// Again: nothing is removed.
	if code := f.run("claude-profile", "setup", "install"); code != exitOK || strings.Contains(f.out.String(), "removed") {
		t.Errorf("install again: exit %d:\n%s%s", code, f.out, f.errb)
	}
	if got := dirNames(t, filepath.Join(f.home, "bin")); !slices.Equal(got, links) {
		t.Errorf("links now %q, were %q", got, links)
	}
}

// setup install writes the timer and service that run plugins update and
// enables the timer; status reports them; uninstall stops the timer and
// removes both.
func TestSetupPluginsUpdateTimer(t *testing.T) {
	f := newFixture(t)
	f.profile("default", "me@example.com")
	units := filepath.Join(f.home, ".config", "systemd", "user")
	service := filepath.Join(units, "claude-profile-plugins-update.service")
	timer := filepath.Join(units, "claude-profile-plugins-update.timer")
	enable := []string{"systemctl", "--user", "enable", "--now", "claude-profile-plugins-update.timer"}
	disable := []string{"systemctl", "--user", "disable", "--now", "claude-profile-plugins-update.timer"}
	ran := func(argv []string) bool {
		return slices.ContainsFunc(f.runs, func(a []string) bool { return slices.Equal(a, argv) })
	}

	if code := f.run("claude-profile", "setup", "status"); code != exitFail || !strings.Contains(f.out.String(), "would write  "+timer+"\n") {
		t.Errorf("status before install: exit %d:\n%s", code, f.out)
	}
	if code := f.run("claude-profile", "setup", "install"); code != exitOK {
		t.Fatalf("install: exit %d: %s%s", code, f.out, f.errb)
	}
	data, err := os.ReadFile(service)
	if err != nil || !strings.Contains(string(data), "ExecStart="+f.d.Self+" plugins update\n") {
		t.Errorf("service: %v:\n%s", err, data)
	}
	if _, err := os.Stat(timer); err != nil {
		t.Errorf("timer: %v", err)
	}
	if !ran(enable) || !ran(reload) || !strings.Contains(f.out.String(), "enabled  claude-profile-plugins-update.timer\n") {
		t.Errorf("install: runs %q:\n%s", f.runs, f.out)
	}
	if code := f.run("claude-profile", "setup", "status"); code != exitOK {
		t.Errorf("status after install: exit %d:\n%s", code, f.out)
	}
	// Installed again, with the timer file as it is, the timer is not
	// enabled again: one the user disabled stays off.
	f.runs = nil
	if code := f.run("claude-profile", "setup", "install"); code != exitOK || ran(enable) {
		t.Errorf("install again: exit %d, runs %q", code, f.runs)
	}
	// A timer file that changes (a new version's) is enabled again.
	os.WriteFile(timer, []byte(managed.Marker+"\n[Timer]\nOnCalendar=daily\n"), 0o644)
	f.runs = nil
	if code := f.run("claude-profile", "setup", "install"); code != exitOK || !ran(enable) {
		t.Errorf("install over an old timer: exit %d, runs %q", code, f.runs)
	}
	f.runs = nil
	if code := f.run("claude-profile", "setup", "uninstall"); code != exitOK {
		t.Fatalf("uninstall: exit %d: %s%s", code, f.out, f.errb)
	}
	for _, p := range []string{service, timer} {
		if _, err := os.Stat(p); !os.IsNotExist(err) || !strings.Contains(f.out.String(), "removed      "+p+"\n") {
			t.Errorf("%s after uninstall: %v:\n%s", p, err, f.out)
		}
	}
	if !ran(disable) || !ran(reload) {
		t.Errorf("uninstall: runs %q", f.runs)
	}

	// A timer of the user's own is left, and not enabled or disabled.
	f.write(timer, "[Timer]\nOnCalendar=daily\n", 0o644)
	f.runs = nil
	if code := f.run("claude-profile", "setup", "install"); code != exitFail || !strings.Contains(f.out.String(), "not managed  "+timer+"\n") || ran(enable) {
		t.Errorf("install over the user's timer: exit %d, runs %q:\n%s", code, f.runs, f.out)
	}
	f.runs = nil
	f.run("claude-profile", "setup", "uninstall")
	if data, _ := os.ReadFile(timer); string(data) != "[Timer]\nOnCalendar=daily\n" || ran(disable) {
		t.Errorf("uninstall changed the user's timer (runs %q): %q", f.runs, data)
	}
}

// Run from a file not named claude-profile, the program is a launcher: a
// service running it would start Claude. setup install writes no plugins
// update units then, and says why; doctor says it too.
func TestSetupPluginsUpdateTimerNeedsTheToolsName(t *testing.T) {
	f := newFixture(t)
	f.profile("default", "me@example.com")
	work := f.profile("work", "w@example.com")
	f.write(filepath.Join(work, "plugins", "installed_plugins.json"), `{"version": 2, "plugins": {"tidy@mine": [{"scope": "user"}]}}`, 0o644)
	f.d.Self = filepath.Join(f.root, "cc")
	f.write(f.d.Self, "#!/bin/sh\n", 0o755)
	timer := filepath.Join(f.home, ".config", "systemd", "user", "claude-profile-plugins-update.timer")
	if code := f.run("claude-profile", "setup", "install"); code != exitFail {
		t.Errorf("install: exit %d:\n%s", code, f.out)
	}
	if want := "not written  " + timer + " (this program's file is " + f.d.Self + ", and it was not run through a path named claude-profile… that leads to it"; !strings.Contains(f.out.String(), want) {
		t.Errorf("install output lacks %q:\n%s", want, f.out)
	}
	if _, err := os.Stat(timer); !os.IsNotExist(err) {
		t.Errorf("timer written: %v", err)
	}
	if slices.ContainsFunc(f.runs, func(a []string) bool { return slices.Contains(a, "claude-profile-plugins-update.timer") }) {
		t.Errorf("runs: %q", f.runs)
	}
	f.run("claude-profile", "doctor")
	if want := "note  the plugins of profile work are not updated by the timer: this program's file is " + f.d.Self; !strings.Contains(f.out.String(), want) {
		t.Errorf("doctor lacks %q:\n%s", want, f.out)
	}

	// Run through a link named claude-profile to that file (as a package
	// may install it), the units are written, and the service runs the link.
	link := filepath.Join(f.root, "linkbin", "claude-profile")
	os.MkdirAll(filepath.Dir(link), 0o755)
	if err := os.Symlink(f.d.Self, link); err != nil {
		t.Fatal(err)
	}
	if r, err := filepath.EvalSymlinks(f.d.Self); err == nil {
		f.d.Self = r
	}
	f.runs = nil
	if code := f.run(link, "setup", "install"); code != exitOK {
		t.Fatalf("install through the link: exit %d:\n%s%s", code, f.out, f.errb)
	}
	data, err := os.ReadFile(filepath.Join(f.home, ".config", "systemd", "user", "claude-profile-plugins-update.service"))
	if err != nil || !strings.Contains(string(data), "ExecStart="+link+" plugins update\n") {
		t.Errorf("service: %v:\n%s", err, data)
	}
}

// setup install writes a bash completion file for each launcher link it
// makes, status reports them, a link that goes takes its file with it, and
// uninstall removes them: only files of its own.
func TestSetupInstallWritesCompletion(t *testing.T) {
	f := newFixture(t)
	f.profile("default", "me@example.com")
	work := f.profile("work", "w@example.com")
	f.profile("me@example.com", "me@example.com")
	f.config(`{"link_dir": "~/bin"}`)
	dir := filepath.Join(f.home, ".local", "share", "bash-completion", "completions")
	names := []string{"claude-me-example-com", "claude-me@example.com", "claude-work"}
	if code := f.run("claude-profile", "setup", "install"); code != exitOK {
		t.Fatalf("install: exit %d: %s%s", code, f.out, f.errb)
	}
	if got := dirNames(t, dir); !slices.Equal(got, names) {
		t.Errorf("%s holds %q, want %q", dir, got, names)
	}
	for _, n := range names {
		if !strings.Contains(f.out.String(), fmt.Sprintf("%-12s %s\n", "wrote", filepath.Join(dir, n))) {
			t.Errorf("install does not report %s:\n%s", n, f.out)
		}
	}
	data, err := os.ReadFile(filepath.Join(dir, "claude-work"))
	if err != nil {
		t.Fatal(err)
	}
	want := managed.Marker + "\n# Tab completion for the launcher claude-work (claude-profile setup install).\n" +
		"# The claude-profile below answers for it while it is there, else the one on PATH.\n" +
		"[[ -x '" + f.d.Self + "' ]] && _claude_launcher_bin='" + f.d.Self + "'\n" +
		"declare -F _claude_launcher_complete >/dev/null ||\n" +
		"    eval \"$(\"${_claude_launcher_bin:-claude-profile}\" completion bash)\"\n" +
		"declare -F _claude_launcher_complete >/dev/null &&\n" +
		"    complete -F _claude_launcher_complete 'claude-work'\n"
	if string(data) != want {
		t.Errorf("claude-work:\n%s\nwant:\n%s", data, want)
	}
	if code := f.run("claude-profile", "setup", "status"); code != exitOK ||
		!strings.Contains(f.out.String(), fmt.Sprintf("%-12s %s\n", "ok", filepath.Join(dir, "claude-work"))) {
		t.Errorf("status: exit %d:\n%s", code, f.out)
	}
	// work goes: status would remove its file, install removes it.
	if err := os.RemoveAll(work); err != nil {
		t.Fatal(err)
	}
	if code := f.run("claude-profile", "setup", "status"); code != exitFail ||
		!strings.Contains(f.out.String(), fmt.Sprintf("%-12s %s\n", "would remove", filepath.Join(dir, "claude-work"))) {
		t.Errorf("status with work gone: exit %d:\n%s", code, f.out)
	}
	if code := f.run("claude-profile", "setup", "install"); code != exitOK ||
		!strings.Contains(f.out.String(), fmt.Sprintf("%-12s %s\n", "removed", filepath.Join(dir, "claude-work"))) {
		t.Errorf("install with work gone: exit %d:\n%s", code, f.out)
	}
	if got := dirNames(t, dir); !slices.Equal(got, names[:2]) {
		t.Errorf("%s holds %q, want %q", dir, got, names[:2])
	}
}

func TestSetupUninstallRemovesCompletion(t *testing.T) {
	f := newFixture(t)
	f.profile("work", "w@example.com")
	f.config(`{"link_dir": "~/bin"}`)
	dir := filepath.Join(f.home, ".local", "share", "bash-completion", "completions")
	// The user's own, and another program's, are not setup's.
	f.write(filepath.Join(dir, "claude-mine"), "complete -F _mine claude-mine\n", 0o644)
	f.write(filepath.Join(dir, "git"), managed.Marker+"\n", 0o644)
	if code := f.run("claude-profile", "setup", "install"); code != exitOK {
		t.Fatalf("install: exit %d: %s%s", code, f.out, f.errb)
	}
	if code := f.run("claude-profile", "setup", "uninstall"); code != exitOK {
		t.Fatalf("uninstall: exit %d: %s%s", code, f.out, f.errb)
	}
	if !strings.Contains(f.out.String(), fmt.Sprintf("%-12s %s\n", "removed", filepath.Join(dir, "claude-work"))) {
		t.Errorf("uninstall does not report claude-work:\n%s", f.out)
	}
	if got := dirNames(t, dir); !slices.Equal(got, []string{"claude-mine", "git"}) {
		t.Errorf("after uninstall %s holds %q", dir, got)
	}
}

func TestSetupCompletionForeign(t *testing.T) {
	f := newFixture(t)
	f.profile("work", "w@example.com")
	f.config(`{"link_dir": "~/bin"}`)
	// XDG_DATA_HOME moves it; BASH_COMPLETION_USER_DIR moves it again.
	f.d.Env["XDG_DATA_HOME"] = filepath.Join(f.home, "data")
	dir := filepath.Join(f.home, "data", "bash-completion", "completions")
	mine := "complete -F _mine claude-work\n"
	f.write(filepath.Join(dir, "claude-work"), mine, 0o644)
	if code := f.run("claude-profile", "setup", "install"); code != exitFail ||
		!strings.Contains(f.out.String(), fmt.Sprintf("%-12s %s\n", "not managed", filepath.Join(dir, "claude-work"))) {
		t.Errorf("install: exit %d:\n%s", code, f.out)
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "claude-work")); string(data) != mine {
		t.Errorf("the user's file was changed: %q", data)
	}
	f.d.Env["BASH_COMPLETION_USER_DIR"] = filepath.Join(f.home, "bc") + ":" + filepath.Join(f.home, "other")
	if code := f.run("claude-profile", "setup", "install"); code != exitOK {
		t.Errorf("install: exit %d:\n%s", code, f.out)
	}
	if _, err := os.Stat(filepath.Join(f.home, "bc", "completions", "claude-work")); err != nil {
		t.Error(err)
	}
}

// Without a path named claude-profile to run, no completion file is
// written: under a launcher's name every Tab would start Claude.
func TestSetupCompletionNeedsTheToolsName(t *testing.T) {
	f := newFixture(t)
	f.profile("work", "w@example.com")
	f.config(`{"link_dir": "~/bin"}`)
	f.d.Self = filepath.Join(f.root, "cc")
	f.write(f.d.Self, "#!/bin/sh\n", 0o755)
	dir := filepath.Join(f.home, ".local", "share", "bash-completion", "completions")
	if code := f.run("claude-profile", "setup", "install"); code != exitFail {
		t.Errorf("install: exit %d:\n%s", code, f.out)
	}
	if want := "not written  " + filepath.Join(dir, "claude-*") + " (this program's file is " + f.d.Self; !strings.Contains(f.out.String(), want) {
		t.Errorf("install output lacks %q:\n%s", want, f.out)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("%s made: %v", dir, err)
	}
}

// Only a link setup makes, or that is its own already, gets a completion
// file: not a user's own file under a link's name, and none at all when
// link_dir cannot be read. A file of its own for a link that is not its
// own (any more) goes.
func TestSetupCompletionOnlyForItsLinks(t *testing.T) {
	f := newFixture(t)
	f.profile("work", "w@example.com")
	f.profile("me@example.com", "me@example.com")
	f.config(`{"link_dir": "~/bin"}`)
	bin := filepath.Join(f.home, "bin")
	dir := filepath.Join(f.home, ".local", "share", "bash-completion", "completions")
	// The user's own script under the dashed spelling's link name, and a
	// completion file setup wrote for it earlier.
	f.write(filepath.Join(bin, "claude-me-example-com"), "#!/bin/sh\n", 0o755)
	f.write(filepath.Join(dir, "claude-me-example-com"), managed.Marker+"\n", 0o644)
	if code := f.run("claude-profile", "setup", "install"); code != exitFail {
		t.Errorf("install: exit %d:\n%s", code, f.out)
	}
	if got := dirNames(t, dir); !slices.Equal(got, []string{"claude-me@example.com", "claude-work"}) {
		t.Errorf("%s holds %q", dir, got)
	}
	if !strings.Contains(f.out.String(), fmt.Sprintf("%-12s %s\n", "removed", filepath.Join(dir, "claude-me-example-com"))) {
		t.Errorf("install does not report the file it removed:\n%s", f.out)
	}

	// link_dir cannot be read: no completion file is written or removed.
	g := newFixture(t)
	g.profile("work", "w@example.com")
	g.config(`{"link_dir": "~/bin"}`)
	g.write(filepath.Join(g.home, "bin"), "a file", 0o644)
	gdir := filepath.Join(g.home, ".local", "share", "bash-completion", "completions")
	g.write(filepath.Join(gdir, "claude-old"), managed.Marker+"\n", 0o644)
	g.run("claude-profile", "setup", "install")
	if got := dirNames(t, gdir); !slices.Equal(got, []string{"claude-old"}) {
		t.Errorf("with link_dir unread, %s holds %q:\n%s", gdir, got, g.out)
	}
}
