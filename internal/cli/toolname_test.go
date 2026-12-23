package cli

import (
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The program is the tool under claude-profile and under any name that
// starts claude-profile (a release's file, run as it was downloaded): the
// same commands, the same output and the same exit status, and it calls
// itself claude-profile.
func TestTheToolUnderALongerName(t *testing.T) {
	for _, argv0 := range []string{"claude-profile-linux-amd64", "./claude-profile-linux-arm64", "/home/u/bin/claude-profile-old", "claude-profile-",
		"claude-profileXXXXX", "claude-profile.new", "claude-profile_1.2", "claude-profiles", "claude-profile@example.com"} {
		for name, args := range map[string][]string{
			"--version":            {"--version"},
			"version":              {"version"},
			"help":                 {"help"},
			"an unknown command":   {"frobnicate"},
			"an unknown flag":      {"--frobnicate"},
			"list":                 {"list"},
			"list --json":          {"list", "--json"},
			"a refusal":            {"run", "--profile", "nosuch"},
			"run --profile":        {"run", "--profile", "work", "--", "-p", "hi"},
			"bare, at no terminal": {},
			"setup status":         {"setup", "status"},
		} {
			t.Run(argv0+"/"+name, func(t *testing.T) {
				f := bareFixture(t)
				wantCode, wantExec, wantErr := f.lastExec("claude-profile", args...)
				wantOut := f.out.String()
				code, e, stderr := f.lastExec(argv0, args...)
				if code != wantCode || stderr != wantErr || f.out.String() != wantOut {
					t.Errorf("exit %d, stdout %q, stderr %q\nclaude-profile: exit %d, stdout %q, stderr %q", code, f.out, stderr, wantCode, wantOut, wantErr)
				}
				if e.path != wantExec.path || !slices.Equal(e.argv, wantExec.argv) || !slices.Equal(e.env, wantExec.env) {
					t.Errorf("exec %+v, claude-profile's %+v", e, wantExec)
				}
				// It calls itself claude-profile, as the same output says.
				if strings.Contains(stderr, "run as") {
					t.Errorf("stderr = %q", stderr)
				}
			})
		}
	}
	f := bareFixture(t)
	if code := f.run("claude-profile-linux-amd64", "--version"); code != exitOK || f.out.String() != "claude-profile dev\n" {
		t.Errorf("--version: exit %d, %q", code, f.out)
	}
	if code := f.run("claude-profile-linux-amd64", "frobnicate"); code != exitUsage || !strings.Contains(f.errb.String(), `claude-profile: unknown command "frobnicate" (try claude-profile help)`) {
		t.Errorf("an unknown command: exit %d, %q", code, f.errb)
	}
}

// setup install run from a release's file makes the links point at that
// file, and a link is then the launcher of its profile.
func TestSetupInstallFromAReleasesFile(t *testing.T) {
	f := newFixture(t)
	f.profile("default", "me@example.com")
	f.profile("work", "w@example.com")
	release := filepath.Join(f.root, "dl", "claude-profile-linux-amd64")
	f.write(release, "#!/bin/sh\nexit 0\n", 0o755)
	f.d.Self = release
	if code := f.run(release, "setup", "install"); code != exitOK {
		t.Fatalf("install: exit %d: %s%s", code, f.out, f.errb)
	}
	link := filepath.Join(f.home, "bin", "claude-work")
	if target, err := os.Readlink(link); err != nil || target != release {
		t.Fatalf("claude-work -> %q, %v; want %s", target, err, release)
	}
	if code := f.run(release, "setup", "status"); code != exitOK {
		t.Errorf("status: exit %d: %s%s", code, f.out, f.errb)
	}
	_, e, stderr := f.lastExec(link, "hello")
	if envOf(e.env)["CLAUDE_PROFILE"] != "work" || !slices.Contains(e.argv, filepath.Join(f.bin, "claude")) {
		t.Errorf("the link started %q in %q; stderr %s", e.argv, envOf(e.env)["CLAUDE_PROFILE"], stderr)
	}
}

// A profile or config whose launcher link would have claude-chrome's name
// gets none, which setup install and status say on a line without
// failing. (No name starts with profile, so the tool's names never come
// up: TestProfileIsAReservedWord.)
func TestSetupSaysWhichNamesGetNoLink(t *testing.T) {
	f := newFixture(t)
	f.profile("default", "me@example.com")
	f.profile("chrome-x", "c@example.com")
	f.config(`{"configs": {"chrome": {"from": "clean"}}}`)
	bin := filepath.Join(f.home, "bin")
	for _, command := range []string{"install", "status"} {
		if code := f.run("claude-profile", "setup", command); code != exitOK {
			t.Errorf("setup %s: exit %d: %s%s", command, code, f.out, f.errb)
		}
		for _, want := range []string{
			"no link      " + filepath.Join(bin, "claude-chrome-x") + " (that name is claude-chrome's: start chrome-x with claude-profile run --profile chrome-x)\n",
			"no link      " + filepath.Join(bin, "claude-chrome") + " (that name is claude-chrome's: start chrome with claude-profile run --profile chrome)\n",
		} {
			if !strings.Contains(f.out.String(), want) {
				t.Errorf("setup %s lacks %q:\n%s", command, want, f.out)
			}
		}
	}
	if _, err := os.Lstat(bin); !os.IsNotExist(err) {
		t.Errorf("link_dir was made for no link: %v", err)
	}
}

// A link to this program under one of the tool's names is a working
// spelling of the tool and someone's: setup install, status and uninstall
// leave it alone and do not list it, whether or not a profile has the
// rest of its name.
func TestSetupLeavesALinkUnderAToolsName(t *testing.T) {
	f := newFixture(t)
	f.profile("default", "me@example.com")
	f.profile("profile-x", "x@example.com") // a directory: no name starts with profile
	bin := filepath.Join(f.home, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	names := []string{"claude-profile", "claude-profile-foo", "claude-profile-x", "claude-profile.new", "claude-profiles"}
	for _, n := range names {
		if err := os.Symlink(f.d.Self, filepath.Join(bin, n)); err != nil {
			t.Fatal(err)
		}
	}
	for _, command := range []string{"status", "install", "status", "uninstall"} {
		if code := f.run("claude-profile", "setup", command); code != exitOK && !(command == "status" && strings.Contains(f.out.String(), "would write")) {
			t.Errorf("setup %s: exit %d: %s%s", command, code, f.out, f.errb)
		}
		if got := dirNames(t, bin); !slices.Equal(got, names) {
			t.Errorf("after setup %s %s holds %q, want %q", command, bin, got, names)
		}
		for _, line := range strings.Split(f.out.String(), "\n") {
			if strings.Contains(line, bin+"/") && !strings.HasPrefix(line, "no link ") {
				t.Errorf("setup %s lists a link: %q", command, line)
			}
		}
	}
	if code := f.run(filepath.Join(bin, "claude-profile-foo"), "version"); code != exitOK || f.out.String() != "claude-profile dev\n" {
		t.Errorf("claude-profile-foo version: exit %d, %q", code, f.out)
	}
}

// listNames reports whether the output of list has a row for the profile
// name: a line whose first word is the name, or one with a path whose last
// element is .claude-<name>. A directory above the home does not count: the
// temporary directory of the tests may itself be under a ~/.claude-tmp.
func listNames(out, name string) bool {
	for _, line := range strings.Split(out, "\n") {
		for i, field := range strings.Fields(line) {
			if i == 0 && field == name || filepath.Base(field) == ".claude-"+name {
				return true
			}
		}
	}
	return false
}

// Every name that starts with profile is reserved, as tmp is: the program
// is the tool under every name that starts claude-profile, so nothing is
// called profile, profile-x or profiles. A directory ~/.claude-profile…
// that is there is not a profile (not listed, not started in, not offered) and is left
// exactly as it is; new does not make one; config.json cannot name one.
func TestProfileIsAReservedWord(t *testing.T) {
	const why = `"profile" is reserved: names that start with "profile" belong to the claude-profile program`
	for _, word := range []string{"profile", "profile-x", "profiles", "profile2", "profile@example.com", "tmp"} {
		t.Run(word, func(t *testing.T) {
			f := newFixture(t)
			f.profile("default", "me@example.com")
			f.profile("work", "w@example.com")
			f.profile(word, "p@example.com")
			f.write(filepath.Join(f.home, ".claude-"+word, "projects", "-src", sid+".jsonl"), "{}\n", 0o644)
			logins := 0
			f.d.Run = func(argv, env []string, stdin io.Reader, stdout, stderr io.Writer) error {
				if len(argv) > 1 && argv[1] == "auth" {
					logins++
				}
				return nil
			}
			before := treeOf(t, filepath.Join(f.home, ".claude-"+word))
			reserved := `"` + word + `" is reserved: `
			for name, tc := range map[string]struct {
				argv []string
				code int
				want string
			}{
				"new":                {[]string{"new", word}, exitUsage, "profile name " + reserved},
				"new --config":       {[]string{"new", "--config", word, "fresh"}, exitUsage, `"` + word + `"`},
				"run --profile":      {[]string{"run", "--profile", word}, exitUsage, `no profile named "` + word + `"`},
				"apply":              {[]string{"apply", word}, exitUsage, word},
				"apply --config":     {[]string{"apply", "--config", word, "work"}, exitUsage, word},
				"migrate --to":       {[]string{"migrate", "--copy", "--to", word, sid}, exitUsage, word},
				"show":               {[]string{"show", word}, exitUsage, word},
				"resume its session": {[]string{"resume", sid}, exitFail, "no session"},
			} {
				code := f.run("claude-profile", tc.argv...)
				if code != tc.code || !strings.Contains(f.errb.String(), tc.want) || len(f.execs) != 0 {
					t.Errorf("%s: exit %d, execs %d, stderr %q; want exit %d and %q", name, code, len(f.execs), f.errb, tc.code, tc.want)
				}
			}
			if code := f.run("claude-profile", "list"); code != exitOK || listNames(f.out.String(), word) {
				t.Errorf("list: exit %d:\n%s", code, f.out)
			}
			// The picker offers work alone: 1 is work, and there is no 2.
			f.pickerRun("1n", "claude-profile")
			if len(f.execs) != 1 || envOf(f.execs[0].env)["CLAUDE_PROFILE"] != "work" {
				t.Errorf("the picker: execs %+v; stderr %s", f.execs, f.errb)
			}
			if logins != 0 {
				t.Errorf("a login was run %d times", logins)
			}
			if after := treeOf(t, filepath.Join(f.home, ".claude-"+word)); !slices.Equal(before, after) {
				t.Errorf("~/.claude-%s changed:\n was %q\n now %q", word, before, after)
			}
			// config.json cannot name it: a profile, a config, an extra
			// profile.
			for key, body := range map[string]string{
				"profiles":       `{"profiles": {"` + word + `": {}}}`,
				"configs":        `{"configs": {"` + word + `": {"from": "clean"}}}`,
				"extra_profiles": `{"extra_profiles": {"` + word + `": "/x"}}`,
			} {
				f.config(body)
				if code := f.run("claude-profile", "list"); code != exitUsage || !strings.Contains(f.errb.String(), key+": ") || !strings.Contains(f.errb.String(), reserved) {
					t.Errorf("config.json with %s.%s: exit %d, stderr %q", key, word, code, f.errb)
				}
			}
			if word == "profile" {
				f.config(`{"configs": {"profile": {"from": "clean"}}}`)
				if f.run("claude-profile", "list"); !strings.Contains(f.errb.String(), "configs: config name "+why) {
					t.Errorf("stderr = %q", f.errb)
				}
			}
		})
	}
}

// A profile looked up by a name that no profile may have says why there is
// none: a ~/.claude-profile-x that was a profile before such names were
// reserved is not silently missing. A name that is only absent gets the
// message it always had. The exit status is the usage error's either way.
func TestNoProfileUnderAReservedNameSaysWhy(t *testing.T) {
	const reason = `no profile named "profile-x" (see claude-profile list): profile name "profile-x" is reserved: names that start with "profile" belong to the claude-profile program`
	f := newFixture(t)
	f.profile("default", "me@example.com")
	f.profile("work", "w@example.com")
	f.profile("profile-x", "x@example.com")
	for _, argv := range [][]string{
		{"run", "--profile", "profile-x"},
		{"show", "profile-x"},
		{"apply", "profile-x"},
		{"migrate", "--copy", "--to", "profile-x", sid},
		{"sessions", "--profile", "profile-x"},
		{"settings", "profile-x"},
		{"chrome", "profile-x"},
	} {
		if code := f.run("claude-profile", argv...); code != exitUsage || !strings.Contains(f.errb.String(), reason) {
			t.Errorf("%q: exit %d, stderr %q", argv, code, f.errb)
		}
	}
	if code := f.run("claude-profile", "show", "nope"); code != exitUsage || f.errb.String() != "claude-profile: no profile named \"nope\" (see claude-profile list)\n" {
		t.Errorf("show nope: exit %d, stderr %q", code, f.errb)
	}
	// An inherited CLAUDE_PROFILE is not used, and says why.
	f.d.Env["CLAUDE_PROFILE"] = "profile-x"
	if code := f.run("claude"); code != exitUsage || !strings.Contains(f.errb.String(),
		`The inherited CLAUDE_PROFILE=profile-x is not used: there is no such profile (profile name "profile-x" is reserved: names that start with "profile" belong to the claude-profile program).`) {
		t.Errorf("CLAUDE_PROFILE=profile-x claude: exit %d, stderr %q", code, f.errb)
	}
	f.d.Env["CLAUDE_PROFILE"] = "nope"
	if code := f.run("claude"); code != exitUsage || !strings.Contains(f.errb.String(), "The inherited CLAUDE_PROFILE=nope is not used: there is no such profile. ") {
		t.Errorf("CLAUDE_PROFILE=nope claude: exit %d, stderr %q", code, f.errb)
	}
}

// A directory ~/.claude-profile-x is a profile under a name it may have,
// given in extra_profiles, as ~/.claude-tmp always could be: that is how
// it is kept where it is (Upgrading in the README). It is listed under
// that name and launched in.
func TestAReservedDirectoryIsAProfileThroughExtraProfiles(t *testing.T) {
	f := newFixture(t)
	f.profile("default", "me@example.com")
	dir := f.profile("profile-x", "x@example.com")
	f.config(`{"extra_profiles": {"px": "~/.claude-profile-x"}}`)
	if code := f.run("claude-profile", "list"); code != exitOK || !strings.Contains(f.out.String(), "px") || !strings.Contains(f.out.String(), "x@example.com") {
		t.Errorf("list: exit %d:\n%s%s", code, f.out, f.errb)
	}
	for _, argv := range [][]string{{"claude-profile", "run", "--profile", "px"}, {"claude-px"}} {
		f.execs = nil
		f.run(argv[0], argv[1:]...)
		if len(f.execs) != 1 || envOf(f.execs[0].env)["CLAUDE_CONFIG_DIR"] != dir || envOf(f.execs[0].env)["CLAUDE_PROFILE"] != "px" {
			t.Errorf("%q: execs %+v; stderr %s", argv, f.execs, f.errb)
		}
	}
}
