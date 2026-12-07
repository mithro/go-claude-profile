package cli

import (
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
		"the other program":      {"claude-chrome", []string{"run as claude-chrome, which is another program"}},
		"the temp directory":     {"/home/u/bin/claude-tmp", []string{"run as claude-tmp, which names no profile", `profile name "tmp" is reserved`}},
		"nothing after the dash": {"claude-", []string{"run as claude-, which names no profile"}},
		"capitals":               {"claude-Work", []string{"run as claude-Work, which names no profile", "invalid profile name"}},
		"a dot":                  {"claude-work.bak", []string{"run as claude-work.bak, which names no profile"}},
		"a release's file name":  {"claude-profile-linux-amd64", []string{"no profile profile-linux-amd64 and no config profile-linux-amd64"}},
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
