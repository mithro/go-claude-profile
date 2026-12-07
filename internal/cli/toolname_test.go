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
// starts claude-profile- (a release's file, run as it was downloaded): the
// same commands, the same output and the same exit status, and it calls
// itself claude-profile.
func TestTheToolUnderALongerName(t *testing.T) {
	for _, argv0 := range []string{"claude-profile-linux-amd64", "./claude-profile-linux-arm64", "/home/u/bin/claude-profile-old", "claude-profile-"} {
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

// A profile whose name starts profile- is a profile like any other: new
// makes it, run --profile and the picker start it. It has no launcher
// link (claude-profile-x is the tool), which setup install and status say
// on a line without failing; so has a config of such a name, and a
// profile whose link would have claude-chrome's name.
func TestAProfileNamedProfileSomething(t *testing.T) {
	f := newFixture(t)
	f.profile("default", "me@example.com")
	f.config(`{"configs": {"profile-y": {"from": "clean"}}}`)
	f.d.Run = func(argv, env []string, stdin io.Reader, stdout, stderr io.Writer) error {
		if len(argv) > 2 && argv[1] == "auth" {
			return os.WriteFile(filepath.Join(envOf(env)["CLAUDE_CONFIG_DIR"], ".claude.json"), []byte(`{"oauthAccount": {"emailAddress": "x@example.com"}}`), 0o600)
		}
		return nil
	}
	if code := f.run("claude-profile", "new", "--config", "clean", "profile-x"); code != exitOK {
		t.Fatalf("new profile-x: exit %d: %s", code, f.errb)
	}
	f.profile("chrome-x", "c@example.com")
	dir := filepath.Join(f.home, ".claude-profile-x")
	if _, e, stderr := f.lastExec("claude-profile", "run", "--profile", "profile-x", "--", "hi"); envOf(e.env)["CLAUDE_CONFIG_DIR"] != dir {
		t.Errorf("run --profile profile-x: exec %+v; stderr %s", e, stderr)
	}
	// In the picker it is the second of the two profiles that can be
	// started in (chrome-x, profile-x).
	f.execs = nil
	if f.pickerRun("2n", "claude-profile"); len(f.execs) != 1 || envOf(f.execs[0].env)["CLAUDE_CONFIG_DIR"] != dir {
		t.Errorf("the picker: execs %+v; stderr %s", f.execs, f.errb)
	}
	// Run as claude-profile-x the program is the tool, not the profile's
	// launcher.
	if code, e, _ := f.lastExec("claude-profile-x", "version"); code != exitOK || e.path != "" || f.out.String() != "claude-profile dev\n" {
		t.Errorf("claude-profile-x version: exit %d, exec %+v, %q", code, e, f.out)
	}
	bin := filepath.Join(f.home, "bin")
	for _, command := range []string{"install", "status"} {
		if code := f.run("claude-profile", "setup", command); code != exitOK {
			t.Errorf("setup %s: exit %d: %s%s", command, code, f.out, f.errb)
		}
		for _, want := range []string{
			"no link      " + filepath.Join(bin, "claude-profile-x") + " (that name is claude-profile itself: start profile-x with claude-profile run --profile profile-x)\n",
			"no link      " + filepath.Join(bin, "claude-profile-y") + " (that name is claude-profile itself: start profile-y with claude-profile run --profile profile-y)\n",
			"no link      " + filepath.Join(bin, "claude-chrome-x") + " (that name is claude-chrome's: start chrome-x with claude-profile run --profile chrome-x)\n",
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
	f.profile("profile-x", "x@example.com")
	bin := filepath.Join(f.home, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	names := []string{"claude-profile", "claude-profile-foo", "claude-profile-x"}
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
