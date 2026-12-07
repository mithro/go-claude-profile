package cli

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

var (
	enableTimer = []string{"systemctl", "--user", "enable", "--now", "systemd-tmpfiles-clean.timer"}
	timerActive = []string{"systemctl", "--user", "is-active", "--quiet", "systemd-tmpfiles-clean.timer"}
)

func TestSetupInstallStatusUninstall(t *testing.T) {
	f := newFixture(t)
	f.profile("default", "me@example.com")
	f.profile("work", "c@example.com")
	f.config(`{"link_dir": "~/bin", "configs": {"proj": {"from": "clean"}}}`)
	// What an earlier version's setup install left in link_dir for launch
	// presets: claude-w names nothing now, the three after it name a
	// profile, a config of config.json and a built-in config. Beside them
	// is what is not its own: a claude made by hand, a link to another
	// program, and a file.
	bin := filepath.Join(f.home, "bin")
	f.write(filepath.Join(bin, "claude-mine"), "#!/bin/sh\n", 0o755)
	for name, target := range map[string]string{
		"claude-w": f.d.Self, "claude-work": f.d.Self, "claude-proj": f.d.Self, "claude-clean": f.d.Self,
		"claude": f.d.Self, "claude-other": filepath.Join(f.bin, "claude"),
	} {
		if err := os.Symlink(target, filepath.Join(bin, name)); err != nil {
			t.Fatal(err)
		}
	}
	others := []string{"claude", "claude-clean", "claude-mine", "claude-other", "claude-proj", "claude-work"}

	if code := f.run("claude-profile", "setup", "status"); code != exitFail {
		t.Errorf("status before install: exit %d, want %d", code, exitFail)
	}
	if want := "would remove " + filepath.Join(bin, "claude-w") + "\n"; !strings.Contains(f.out.String(), want) {
		t.Errorf("status before install lacks %q:\n%s", want, f.out)
	}
	if got, want := dirNames(t, bin), []string{"claude", "claude-clean", "claude-mine", "claude-other", "claude-proj", "claude-w", "claude-work"}; !slices.Equal(got, want) {
		t.Errorf("status changed %s: %q", bin, got)
	}
	for _, n := range []string{"claude-clean", "claude-proj", "claude-work"} {
		if want := "kept         " + filepath.Join(bin, n) + "\n"; !strings.Contains(f.out.String(), want) {
			t.Errorf("status lacks %q:\n%s", want, f.out)
		}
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
	// The link that names nothing is gone, no link is made, and the rest is
	// as it was: the links that name a profile or a config too.
	if want := "removed      " + filepath.Join(bin, "claude-w") + "\n"; !strings.Contains(f.out.String(), want) {
		t.Errorf("install output lacks %q:\n%s", want, f.out)
	}
	if got := dirNames(t, bin); !slices.Equal(got, others) {
		t.Errorf("after install %s holds %q, want %q", bin, got, others)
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

	if code := f.run("claude-profile", "setup", "uninstall"); code != exitOK {
		t.Fatalf("uninstall: exit %d: %s", code, f.errb)
	}
	if _, err := os.Stat(filepath.Join(units, "claude.slice")); !os.IsNotExist(err) {
		t.Errorf("claude.slice still there: %v", err)
	}
	if got := dirNames(t, bin); !slices.Equal(got, others) {
		t.Errorf("after uninstall %s holds %q, want %q", bin, got, others)
	}
	if want := "kept         " + filepath.Join(bin, "claude-work") + "\n"; !strings.Contains(f.out.String(), want) {
		t.Errorf("uninstall lacks %q:\n%s", want, f.out)
	}
}

// setup uninstall removes the launcher links setup install would remove,
// whether or not install ran first, and nothing else in link_dir: not a
// link named after a profile or a config, which no version of install
// that removes links made.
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
	if want := "removed      " + filepath.Join(bin, "claude-w") + "\n"; !strings.Contains(f.out.String(), want) {
		t.Errorf("uninstall output lacks %q:\n%s", want, f.out)
	}
	if got, want := dirNames(t, bin), []string{"cc", "claude", "claude-default", "claude-mine", "claude-work"}; !slices.Equal(got, want) {
		t.Errorf("after uninstall %s holds %q, want %q", bin, got, want)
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
