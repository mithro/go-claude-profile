package cli

import (
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// namedFixture is bareFixture (the profiles home and work, and an
// inherited CLAUDE_PROFILE=home) with the default profile and one named
// after an address.
func namedFixture(t *testing.T) *fixture {
	t.Helper()
	f := bareFixture(t)
	f.profile("default", "d@example.com")
	f.profile("me@example.com", "me@example.com")
	return f
}

// lastExec runs the program and returns what it exec'd: nothing when it
// exec'd nothing.
func (f *fixture) lastExec(argv0 string, args ...string) (code int, e execCall, stderr string) {
	f.t.Helper()
	f.execs = nil
	code = f.run(argv0, args...)
	if len(f.execs) > 1 {
		f.t.Fatalf("%s %q: %d execs", argv0, args, len(f.execs))
	}
	if len(f.execs) == 1 {
		e = f.execs[0]
	}
	return code, e, f.errb.String()
}

// claude-XXX is claude-profile run --profile XXX -- under another name: the
// same program is started, with the same arguments and environment, or the
// same refusal is given. The inherited CLAUDE_PROFILE (home) is not looked
// at.
func TestALauncherNamedAfterAProfileIsRunProfile(t *testing.T) {
	for _, name := range []string{"work", "me@example.com", "default", "home"} {
		for aname, args := range map[string][]string{
			"no arguments": {},
			"a prompt":     {"-p", "fix the bug"},
			"--":           {"--model", "sonnet", "--", "--resume"},
		} {
			t.Run(name+"/"+aname, func(t *testing.T) {
				f := namedFixture(t)
				wantCode, want, wantErr := f.lastExec("claude-profile", append([]string{"run", "--profile", name, "--"}, args...)...)
				code, got, stderr := f.lastExec(filepath.Join(f.home, "bin", "claude-"+name), args...)
				if code != wantCode || stderr != wantErr {
					t.Errorf("exit %d, stderr %q\nrun --profile: exit %d, stderr %q", code, stderr, wantCode, wantErr)
				}
				if got.path != want.path || !slices.Equal(got.argv, want.argv) || !slices.Equal(got.env, want.env) {
					t.Errorf("exec:\n got %+v\nwant %+v", got, want)
				}
				// The default profile is Claude Desktop's: both refuse it.
				if started := got.path != ""; started != (name != "default") {
					t.Errorf("started %v; stderr %s", started, stderr)
				}
				if name != "default" && envOf(got.env)["CLAUDE_PROFILE"] != name {
					t.Errorf("CLAUDE_PROFILE = %q, want %q", envOf(got.env)["CLAUDE_PROFILE"], name)
				}
				if name == "default" && (code != exitUsage || !strings.Contains(stderr, "reserved for Claude Desktop")) {
					t.Errorf("claude-default: exit %d, stderr %q", code, stderr)
				}
			})
		}
	}
}

// A session that --resume names is Claude's to find: claude-XXX does not
// look for it in the profiles, and starts in XXX with the arguments as
// they are when another profile holds it (run --profile refuses that).
func TestALauncherNamedAfterAProfileDoesNotLookTheSessionUp(t *testing.T) {
	for name, args := range map[string][]string{
		"--resume":         {"--resume", sid},
		"-r":               {"-r", sid, "--model", "opus"},
		"--resume=":        {"--resume=" + sid},
		"a name":           {"--resume", "past-one"},
		"a session nobody": {"--resume", "no-such-session"},
	} {
		t.Run(name, func(t *testing.T) {
			f := namedFixture(t)
			home := filepath.Join(f.home, ".claude-home")
			f.write(filepath.Join(home, "projects", "-src", sid+".jsonl"), "{}\n", 0o644)
			f.transcript(home, sidPast, filepath.Join(f.root, "src", "past"), "past-one", 0)
			_, e, stderr := f.lastExec("claude-work", args...)
			if e.path == "" {
				t.Fatalf("nothing started; stderr %s", stderr)
			}
			i := slices.Index(e.argv, "--")
			if want := append([]string{filepath.Join(f.bin, "claude")}, args...); i < 0 || !slices.Equal(e.argv[i+1:], want) {
				t.Errorf("argv %q, want … -- %q", e.argv, want)
			}
			if env := envOf(e.env); env["CLAUDE_PROFILE"] != "work" || env["CLAUDE_CONFIG_DIR"] != filepath.Join(f.home, ".claude-work") {
				t.Errorf("started in %q (%q), want work", env["CLAUDE_PROFILE"], env["CLAUDE_CONFIG_DIR"])
			}
			// Nothing is said but what the test's exec says of itself.
			if strings.Count(stderr, "\n") != 1 || !strings.Contains(stderr, errExecRecorded.Error()) {
				t.Errorf("stderr = %q", stderr)
			}
		})
	}
}

// A name that starts with claude- and names no profile is a usage error
// that says why, and starts and makes nothing: it is not taken for claude.
func TestALauncherNamedAfterNoProfile(t *testing.T) {
	for name, tc := range map[string]struct {
		argv0 string
		want  []string
	}{
		"the other program":           {"claude-chrome", []string{"this is claude-profile run as claude-chrome: claude-chrome is another program, and a name of its is not a launcher's. For a profile called chrome use claude-profile run --profile chrome\n"}},
		"the other program's release": {"/home/u/claude-chrome-linux-amd64", []string{"this is claude-profile run as claude-chrome-linux-amd64: claude-chrome is another program", "For a profile called chrome-linux-amd64 use claude-profile run --profile chrome-linux-amd64"}},
		// The rest is no profile's name: run --profile is not suggested.
		// (chrome- is one.)
		"the other program, capitals": {"claude-chrome-Old", []string{"this is claude-profile run as claude-chrome-Old: claude-chrome is another program, and a name of its is not a launcher's\n"}},
		"the other program, a dash":   {"claude-chrome-", []string{"For a profile called chrome- use claude-profile run --profile chrome-\n"}},
		"the temp directory":          {"/home/u/bin/claude-tmp", []string{"run as claude-tmp, which names no profile", `profile name "tmp" is reserved`}},
		"nothing after the dash":      {"claude-", []string{"run as claude-, which names no profile"}},
		"capitals":                    {"claude-Work", []string{"run as claude-Work, which names no profile", "invalid profile name"}},
		"a dot last":                  {"claude-work.", []string{"run as claude-work., which names no profile"}},
		"two dots":                    {"claude-a..b", []string{"run as claude-a..b, which names no profile"}},
		// claude-chrome.x is not one of claude-chrome's names: it is the
		// launcher of the profile chrome.x (issue #90).
		"a dotted chrome": {"claude-chrome.x", []string{
			"run as claude-chrome.x: no profile chrome.x and no config chrome.x"}},
		"neither a profile nor a config": {"claude-nosuch", []string{
			"run as claude-nosuch: no profile nosuch and no config nosuch (profiles: home, me@example.com, work; configs: default, clean, old, proj). Make the profile with claude-profile new nosuch"}},
		// As run --profile says of one: it is not a profile.
		"an ignored profile": {"claude-old", []string{`run as claude-old: profile "old" is in ignore_profiles in config.json`}},
	} {
		t.Run(name, func(t *testing.T) {
			f := namedFixture(t)
			f.profile("old", "o@example.com")
			f.config(`{"ignore_profiles": ["old"], "configs": {"proj": {"from": "clean"}, "old": {"from": "clean"}}}`)
			before := treeOf(t, f.home)
			for _, args := range [][]string{nil, {"-p", "hi"}, {"--version"}} {
				code, e, stderr := f.lastExec(tc.argv0, args...)
				if code != exitUsage || e.path != "" || len(f.runs) != 0 {
					t.Errorf("%q: exit %d, exec %+v, ran %q", args, code, e, f.runs)
				}
				for _, want := range tc.want {
					if !strings.Contains(stderr, want) {
						t.Errorf("%q: stderr %q lacks %q", args, stderr, want)
					}
				}
				if strings.Count(stderr, "\n") != 1 {
					t.Errorf("%q: stderr is not one line: %q", args, stderr)
				}
			}
			if after := treeOf(t, f.home); !slices.Equal(before, after) {
				t.Errorf("the home directory changed:\n was %q\n now %q", before, after)
			}
		})
	}
}

// treeOf lists everything under dir: each path with its mode, and a file's
// content or a link's target.
func treeOf(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	err := filepath.Walk(dir, func(path string, fi os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		line := fi.Mode().String() + " " + path
		switch {
		case fi.Mode()&os.ModeSymlink != 0:
			target, _ := os.Readlink(path)
			line += " -> " + target
		case fi.Mode().IsRegular():
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			line += " " + string(data)
		}
		out = append(out, line)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

const newConfigFile = `{"configs": {"new": {"from": "clean", "account": "new@example.com", "settings": {"model": "opus"}}, "full": {"from": "default"}}}`

// claude-XXX with no profile XXX and a config XXX, typed at a terminal:
// one line says so, the profile is made as claude-profile new XXX makes it
// (logged in with the config's account, given the config, both recorded),
// and Claude is started in it with the arguments given. The default
// profile, which the config is worked out from, is only read.
func TestALauncherMakesItsMissingProfileFromTheConfigOfItsName(t *testing.T) {
	for name, tc := range map[string]struct {
		login string
		model any
	}{
		"new":   {"auth login --claudeai --email new@example.com", "opus"},
		"clean": {"auth login --claudeai", nil}, // the built-in config
	} {
		t.Run(name, func(t *testing.T) {
			f, c, _ := configsFixture(t)
			f.config(newConfigFile)
			before := f.desktop()
			args := []string{"--model", "sonnet", "-p", "fix the bug"}
			f.terminalRun(filepath.Join(f.home, "bin", "claude-"+name), args...)
			if len(f.execs) != 1 {
				t.Fatalf("%d execs; stderr %s", len(f.execs), f.errb)
			}
			said := "claude-profile: no profile " + name + ": making it from the config " + name + ", as claude-profile new " + name + " does\n"
			if !strings.HasPrefix(f.errb.String(), said) {
				t.Errorf("stderr does not start with %q:\n%s", said, f.errb)
			}
			if len(c.calls) == 0 || c.calls[0] != tc.login {
				t.Errorf("claude was run as %q, want first %q", c.calls, tc.login)
			}
			if got := f.recordedConfig(name); got != name {
				t.Errorf("profiles.%s.config = %q", name, got)
			}
			if got, want := f.recordedAccount(name), strings.TrimPrefix(strings.TrimPrefix(tc.login, "auth login --claudeai"), " --email "); got != want {
				t.Errorf("profiles.%s.account = %q, want %q", name, got, want)
			}
			dir := filepath.Join(f.home, ".claude-"+name)
			var model any
			if _, err := os.Stat(filepath.Join(dir, "settings.json")); err == nil {
				model = readJSON(t, filepath.Join(dir, "settings.json"))["model"]
			}
			if model != tc.model {
				t.Errorf("model = %v, want %v", model, tc.model)
			}
			if after := f.desktop(); !maps.Equal(before, after) {
				t.Errorf("the default profile changed")
			}
			// The launch is the one run --profile makes in the profile.
			made := f.execs[0]
			i := slices.Index(made.argv, "--")
			if want := append([]string{filepath.Join(f.bin, "claude")}, args...); i < 0 || !slices.Equal(made.argv[i+1:], want) {
				t.Errorf("argv %q, want … -- %q", made.argv, want)
			}
			if env := envOf(made.env); env["CLAUDE_PROFILE"] != name || env["CLAUDE_CONFIG_DIR"] != dir {
				t.Errorf("started in %q (%q)", env["CLAUDE_PROFILE"], env["CLAUDE_CONFIG_DIR"])
			}
			_, again, stderr := f.lastExec("claude-profile", append([]string{"run", "--profile", name, "--"}, args...)...)
			if !slices.Equal(again.argv, made.argv) || !slices.Equal(again.env, made.env) {
				t.Errorf("exec:\n got %+v\nrun --profile: %+v (%s)", made, again, stderr)
			}
			// The next time the profile is there: nothing is made or said.
			c.calls = nil
			if _, _, stderr := f.lastExec("claude-"+name, args...); len(c.calls) != 0 || strings.Contains(stderr, "making") {
				t.Errorf("the second launch ran %q and said %q", c.calls, stderr)
			}
		})
	}
}

// Without someone at a terminal nothing is made: a usage error that names
// the command that makes the profile.
func TestALauncherMakesNoProfileWithoutATerminal(t *testing.T) {
	for name, tc := range map[string]struct {
		where func(f *fixture, p *terminal)
		why   string
	}{
		"no terminal at all": {func(f *fixture, p *terminal) {}, "stdin is not a terminal"},
		"stdin is a pipe, the terminal is there": {func(f *fixture, p *terminal) {
			f.d.OpenTTY = p.open
		}, "stdin is not a terminal"},
		"stdin is a terminal, there is no controlling terminal": {func(f *fixture, p *terminal) {
			f.d.StdinTTY = func() bool { return true }
		}, "there is no terminal"},
		"TERM is dumb": {func(f *fixture, p *terminal) {
			f.d.StdinTTY = func() bool { return true }
			f.d.OpenTTY = p.open
			f.d.Env["TERM"] = "dumb"
		}, "TERM is dumb"},
	} {
		t.Run(name, func(t *testing.T) {
			f, c, _ := configsFixture(t)
			f.config(newConfigFile)
			f.d.Env["TERM"] = "xterm-256color"
			tc.where(f, openTerminal(t))
			before := treeOf(t, f.home)
			for _, args := range [][]string{nil, {"-p", "hi"}} {
				code, e, stderr := f.lastExec("claude-new", args...)
				want := "claude-profile: run as claude-new: no profile new. It is made from the config new only at a terminal (" + tc.why + "): make it with claude-profile new new\n"
				if code != exitUsage || e.path != "" || stderr != want {
					t.Errorf("%q: exit %d, exec %+v, stderr:\n got %q\nwant %q", args, code, e, stderr, want)
				}
			}
			if len(c.calls) != 0 {
				t.Errorf("claude was run: %q", c.calls)
			}
			if after := treeOf(t, f.home); !slices.Equal(before, after) {
				t.Errorf("the home directory changed:\n was %q\n now %q", before, after)
			}
		})
	}
}

// terminalRunWith is terminalRun with one thing about the terminal changed.
func (f *fixture) terminalRunWith(change func(d *Deps), argv0 string, args ...string) int {
	f.t.Helper()
	p := openTerminal(f.t)
	d := f.pickerDeps(p)
	change(&d)
	f.out.Reset()
	f.errb.Reset()
	code := RunMultiCall(argv0, args, d)
	if p.pickerShown() {
		f.t.Errorf("%s %q: the picker was shown", argv0, args)
	}
	return code
}

// The login is done on the launcher's own output. With someone at the
// terminal and that output captured (x=$(claude-new -p hi), claude-new -p
// hi | jq, 2>log), nothing is made: the login's address would go where
// Claude's answer was wanted.
func TestALauncherMakesNoProfileWhenItsOutputIsNotATerminal(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(d *Deps)
		why    string
	}{
		"stdout is a pipe": {func(d *Deps) { d.StdoutTTY = func() bool { return false } }, "stdout is not a terminal"},
		"stderr is a pipe": {func(d *Deps) { d.StderrTTY = func() bool { return false } }, "stderr is not a terminal"},
	} {
		t.Run(name, func(t *testing.T) {
			f, c, _ := configsFixture(t)
			f.config(newConfigFile)
			before := treeOf(t, f.home)
			code := f.terminalRunWith(tc.change, "claude-new", "-p", "hi")
			want := "claude-profile: run as claude-new: no profile new. It is made from the config new only at a terminal (" + tc.why + "): make it with claude-profile new new\n"
			if code != exitUsage || len(f.execs) != 0 || f.errb.String() != want {
				t.Errorf("exit %d, execs %+v, stderr:\n got %q\nwant %q", code, f.execs, f.errb, want)
			}
			if len(c.calls) != 0 {
				t.Errorf("claude was run: %q", c.calls)
			}
			if after := treeOf(t, f.home); !slices.Equal(before, after) {
				t.Errorf("the home directory changed:\n was %q\n now %q", before, after)
			}
			// The profile that is there is started all the same: only
			// making one needs the terminal.
			f.profile("new", "new@example.com")
			if f.terminalRunWith(tc.change, "claude-new", "-p", "hi"); len(f.execs) != 1 {
				t.Errorf("with the profile there: %d execs; stderr %s", len(f.execs), f.errb)
			}
		})
	}
}

// A launch that only prints Claude's help or version makes no profile, at
// a terminal either: it says there is none and what makes it.
func TestAHelpOrVersionRequestMakesNoProfile(t *testing.T) {
	for _, args := range [][]string{{"--version"}, {"-v"}, {"--help"}, {"-h"}, {"-p", "hi", "--version"}} {
		for _, launcher := range []string{"claude-new", "claude-clean"} {
			t.Run(launcher+" "+strings.Join(args, " "), func(t *testing.T) {
				f, c, _ := configsFixture(t)
				f.config(newConfigFile)
				before := treeOf(t, f.home)
				name := strings.TrimPrefix(launcher, "claude-")
				want := "claude-profile: run as " + launcher + ": no profile " + name + ", and a help or version request makes none: make it with claude-profile new " + name + "\n"
				for where, code := range map[string]int{"at a terminal": f.terminalRun(launcher, args...)} {
					if code != exitUsage || len(f.execs) != 0 || f.errb.String() != want {
						t.Errorf("%s: exit %d, execs %+v, stderr:\n got %q\nwant %q", where, code, f.execs, f.errb, want)
					}
				}
				if code := f.run(launcher, args...); code != exitUsage || f.errb.String() != want {
					t.Errorf("without a terminal: exit %d, stderr %q", code, f.errb)
				}
				if len(c.calls) != 0 || len(f.execs) != 0 {
					t.Errorf("claude was run: %q, execs %+v", c.calls, f.execs)
				}
				if after := treeOf(t, f.home); !slices.Equal(before, after) {
					t.Errorf("the home directory changed:\n was %q\n now %q", before, after)
				}
			})
		}
	}
	// After --, --version is a prompt: the profile is made.
	f, c, _ := configsFixture(t)
	f.config(newConfigFile)
	if f.terminalRun("claude-new", "--", "--version"); len(f.execs) != 1 || len(c.calls) == 0 {
		t.Errorf("claude-new -- --version: %d execs, claude ran %q; stderr %s", len(f.execs), c.calls, f.errb)
	}
}

// When the profile cannot be made the launch does not happen, and the exit
// status is the one claude-profile new gives for the same failure.
func TestALauncherStartsNothingWhenItsProfileIsNotMade(t *testing.T) {
	for name, tc := range map[string]struct {
		launcher, fail string
		left           bool // the profile is there afterwards
	}{
		"the login fails or is abandoned": {"new", "auth login", false},
		"a step of the config fails":      {"full", "plugin install", true},
	} {
		t.Run(name, func(t *testing.T) {
			f, c, _ := configsFixture(t)
			f.config(newConfigFile)
			c.fail[tc.fail] = true
			before := f.desktop()
			code := f.terminalRun("claude-"+tc.launcher, "-p", "hi")
			stderr := f.errb.String()
			if len(f.execs) != 0 {
				t.Errorf("something was started: %+v", f.execs)
			}
			_, err := os.Lstat(filepath.Join(f.home, ".claude-"+tc.launcher))
			if left := err == nil; left != tc.left {
				t.Errorf("the profile directory: %v; stderr %s", err, stderr)
			}
			if after := f.desktop(); !maps.Equal(before, after) {
				t.Errorf("the default profile changed")
			}
			// The same failure of new, in a fixture of its own.
			g, gc, _ := configsFixture(t)
			g.config(newConfigFile)
			gc.fail[tc.fail] = true
			if want := g.run("claude-profile", "new", tc.launcher); code != want || code == exitOK {
				t.Errorf("exit %d, new's is %d; stderr %s", code, want, stderr)
			}
		})
	}
}

// A login that fails after Claude wrote its own files leaves the directory
// as it is: a profile nobody is logged in to, with no config recorded. The
// launcher starts Claude in it the next time, and says first what new
// said when it left it: how to finish it.
func TestALauncherSaysItsProfileLooksUnfinished(t *testing.T) {
	f, c, _ := configsFixture(t)
	f.config(newConfigFile)
	dir := filepath.Join(f.home, ".claude-new")
	// The config new names the account the login is for.
	finish := "log it in with CLAUDE_CONFIG_DIR=" + dir + " claude auth login --claudeai --email new@example.com, then finish its config with claude-profile apply --config new new"
	f.d.Run = func(argv, env []string, stdin io.Reader, stdout, stderr io.Writer) error {
		if len(argv) > 2 && argv[1] == "auth" {
			if err := os.WriteFile(filepath.Join(envOf(env)["CLAUDE_CONFIG_DIR"], ".claude.json"), []byte("{}"), 0o600); err != nil {
				return err
			}
			return errors.New("exit status 1")
		}
		return c.run(argv, env, stdin, stdout, stderr)
	}
	if code := f.terminalRun("claude-new", "-p", "hi"); code != exitFail || len(f.execs) != 0 {
		t.Fatalf("the first run: exit %d, execs %+v; stderr %s", code, f.execs, f.errb)
	}
	if !strings.Contains(f.errb.String(), dir+" is left as it is: "+finish) {
		t.Errorf("new's refusal does not say %q:\n%s", finish, f.errb)
	}
	for where, run := range map[string]func() int{
		"at a terminal":      func() int { return f.terminalRun("claude-new", "-p", "hi") },
		"without a terminal": func() int { return f.run("claude-new", "-p", "hi") },
	} {
		f.execs = nil
		run()
		if len(f.execs) != 1 || envOf(f.execs[0].env)["CLAUDE_PROFILE"] != "new" {
			t.Fatalf("%s: execs %+v; stderr %s", where, f.execs, f.errb)
		}
		want := "claude-profile: warning: profile new looks unfinished (it is not logged in, and no config is recorded for it): " + finish +
			" (which records profiles.new.config in config.json; recording it there by hand also stops this warning)\n"
		if !strings.HasPrefix(f.errb.String(), want) {
			t.Errorf("%s: stderr does not start with %q:\n%s", where, want, f.errb)
		}
	}
	// The advice is followed in its order: the login, then apply, which
	// refuses a profile that is not logged in; after it nothing is said.
	if code := f.run("claude-profile", "apply", "--config", "new", "new"); code != exitUsage || !strings.Contains(f.errb.String(), "not logged in") {
		t.Errorf("apply before the login: exit %d, stderr %s", code, f.errb)
	}
	f.write(filepath.Join(dir, ".claude.json"), `{"oauthAccount": {"emailAddress": "new@example.com"}}`, 0o600)
	if code := f.run("claude-profile", "apply", "--config", "new", "new"); code != exitOK {
		t.Errorf("apply after the login: exit %d, stderr %s", code, f.errb)
	}
	if _, e, stderr := f.lastExec("claude-new"); e.path == "" || strings.Contains(stderr, "unfinished") {
		t.Errorf("claude-new after the advice: exec %+v, stderr %s", e, stderr)
	}
	// Nothing is said of a profile that is logged in, of one with its
	// config recorded, of one that no config is named after, or of one
	// whose .claude.json cannot be read (whether it is logged in is not
	// known: doctor says why).
	f.profile("new", "new@example.com")
	f.profile("plain", "")
	f.profile("full", "")
	f.write(filepath.Join(f.home, ".claude-broken", ".claude.json"), "{", 0o600)
	f.config(`{"configs": {"new": {"from": "clean"}, "full": {"from": "default"}, "broken": {"from": "clean"}}, "profiles": {"full": {"config": "full"}}}`)
	for _, launcher := range []string{"claude-new", "claude-plain", "claude-full", "claude-broken"} {
		if _, e, stderr := f.lastExec(launcher); e.path == "" || strings.Contains(stderr, "unfinished") {
			t.Errorf("%s: exec %+v, stderr %s", launcher, e, stderr)
		}
	}
}

// What claude-profile new refuses to make is refused before anyone is told
// that a profile is being made, at a terminal too: default names
// ~/.claude, and a directory may be in the way.
func TestALauncherDoesNotMakeWhatNewRefuses(t *testing.T) {
	for name, tc := range map[string]struct {
		launcher, want string
	}{
		"default":                {"claude-default", `no profile default, and none can be made from the config default: profile name "default" is reserved`},
		"a directory in the way": {"claude-new", ".claude-new already exists and is not a profile (a claude-profile new that was interrupted during the login leaves such a directory): remove it if nothing in it is to be kept, then run claude-profile new new\n"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.profile("work", "w@example.com")
			f.config(newConfigFile)
			f.write(filepath.Join(f.home, ".claude-new", "notes.txt"), "mine", 0o644)
			c := &fakeClaude{f: f, fail: map[string]bool{}}
			f.d.Run = c.run
			before := treeOf(t, f.home)
			code := f.terminalRun(tc.launcher)
			if code != exitUsage || len(f.execs) != 0 || len(c.calls) != 0 {
				t.Errorf("exit %d, execs %+v, claude ran %q", code, f.execs, c.calls)
			}
			if !strings.Contains(f.errb.String(), tc.want) || strings.Contains(f.errb.String(), "making it") {
				t.Errorf("stderr = %q, want %q", f.errb, tc.want)
			}
			if after := treeOf(t, f.home); !slices.Equal(before, after) {
				t.Errorf("the home directory changed:\n was %q\n now %q", before, after)
			}
		})
	}
}
