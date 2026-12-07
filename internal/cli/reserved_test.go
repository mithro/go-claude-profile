package cli

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mithro/go-claude-profile/internal/menu"
)

// The default profile (~/.claude) is reserved for Claude Desktop:
// claude-profile reports on it, and starts, resumes and changes nothing in
// it. These tests are that rule, command by command.

const reservedText = "reserved for Claude Desktop"

// tree is every file, directory and link under the paths given, with its
// mode and content: two trees are equal when nothing was added, removed or
// written.
func (f *fixture) tree(paths ...string) map[string]string {
	f.t.Helper()
	out := map[string]string{}
	for _, root := range paths {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				if os.IsNotExist(err) && path == root {
					out[path] = "(absent)"
					return nil
				}
				return err
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			entry := info.Mode().String()
			switch {
			case info.Mode()&fs.ModeSymlink != 0:
				target, err := os.Readlink(path)
				if err != nil {
					return err
				}
				entry += " -> " + target
			case info.Mode().IsRegular():
				data, err := os.ReadFile(path)
				if err != nil {
					return err
				}
				entry += " " + string(data)
			}
			out[path] = entry
			return nil
		})
		if err != nil {
			f.t.Fatal(err)
		}
	}
	return out
}

// desktop is the default profile's directory and its ~/.claude.json: what
// nothing may change.
func (f *fixture) desktop() map[string]string {
	f.t.Helper()
	return f.tree(filepath.Join(f.home, ".claude"), filepath.Join(f.home, ".claude.json"))
}

// refused checks that the last command was refused as a usage error that
// says why, that it started nothing, and that the default profile is as it
// was before.
func (f *fixture) refused(what string, code int, before map[string]string) {
	f.t.Helper()
	if code != exitUsage {
		f.t.Errorf("%s: exit %d, want %d; stderr %s", what, code, exitUsage, f.errb)
	}
	if !strings.Contains(f.errb.String(), reservedText) {
		f.t.Errorf("%s: stderr does not say %q: %s", what, reservedText, f.errb)
	}
	if len(f.execs) != 0 {
		f.t.Errorf("%s: something was started: %+v", what, f.execs)
	}
	if after := f.desktop(); !maps.Equal(before, after) {
		f.t.Errorf("%s: the default profile changed:\nbefore %q\n after %q", what, before, after)
	}
}

// reservedFixture has the default profile, with a session sid named
// "desk-session" in it, and no other profile.
func reservedFixture(t *testing.T) (f *fixture, def string) {
	t.Helper()
	f = newFixture(t)
	def = f.profile("default", "me@example.com")
	f.write(filepath.Join(def, "projects", "-src", sid+".jsonl"),
		`{"type":"custom-title","customTitle":"desk-session","sessionId":"`+sid+`"}`+"\n", 0o600)
	f.write(filepath.Join(def, "file-history", sid, "abc@v1"), "old", 0o644)
	f.write(filepath.Join(def, "settings.json"), `{}`, 0o644)
	return f, def
}

func TestRunRefusesTheReservedProfile(t *testing.T) {
	f, _ := reservedFixture(t)
	before := f.desktop()
	// With no other profile, the message says how to make one.
	code := f.run("claude-profile", "run", "--profile", "default")
	f.refused("run --profile default", code, before)
	if want := "claude-profile: profile default (~/.claude) is reserved for Claude Desktop: claude-profile starts nothing there (make a profile with claude-profile new NAME)\n"; f.errb.String() != want {
		t.Errorf("stderr:\n got %q\nwant %q", f.errb.String(), want)
	}
	// With others, it names them, and not the default.
	f.profile("work", "w@example.com")
	f.profile("solo", "")
	for _, args := range [][]string{
		{"run", "--profile", "default"},
		{"run", "--profile", "default", "--", "-p", "hi"},
		{"run", "--profile", "default", "--window", "here"},
		{"run", "--profile", "default", "--", "--resume", sid},
	} {
		code := f.run("claude-profile", args...)
		f.refused(strings.Join(args, " "), code, before)
		if want := "claude-profile starts nothing there (use another profile: solo, work)\n"; !strings.HasSuffix(f.errb.String(), want) {
			t.Errorf("%q: stderr %q, want it to end %q", args, f.errb.String(), want)
		}
	}
	// Nor in a new tmux window: tmux is not started to be refused there.
	f.d.Env["TMUX"] = "/sock,1,0"
	code = f.run("claude-profile", "run", "--profile", "default", "--window", "new")
	f.refused("run --profile default --window new", code, before)
	// Nothing was prepared for a launch either.
	if len(f.runs) != 0 {
		t.Errorf("programs were run: %q", f.runs)
	}
	for _, p := range []string{filepath.Join(f.home, ".config", "systemd", "user"), filepath.Join(f.home, ".claude-tmp")} {
		if exists(p) {
			t.Errorf("%s was created", p)
		}
	}
	if got := f.lastChoice(); got != "" {
		t.Errorf("the refused choice was remembered: %q", got)
	}
	// The other profile still launches.
	f.run("claude-profile", "run", "--profile", "work")
	if len(f.execs) != 1 || envOf(f.execs[0].env)["CLAUDE_CONFIG_DIR"] != filepath.Join(f.home, ".claude-work") {
		t.Errorf("run --profile work: %+v; stderr %s", f.execs, f.errb)
	}
}

// A config whose profile is the default cannot be launched, under run
// --config or under its own name.
func TestConfigOfTheReservedProfileIsRefused(t *testing.T) {
	f, _ := reservedFixture(t)
	f.profile("work", "w@example.com")
	f.config(`{"configs": {"claude-d": {"profile": "default", "args": ["--model", "opus"]}, "claude-w": {"profile": "work"}}}`)
	before := f.desktop()
	for name, run := range map[string]func() int{
		"run --config":         func() int { return f.run("claude-profile", "run", "--config", "claude-d") },
		"run --config, args":   func() int { return f.run("claude-profile", "run", "--config", "claude-d", "--", "-p", "hi") },
		"under its name":       func() int { return f.run("/home/u/bin/claude-d", "hello") },
		"under its name, bare": func() int { return f.run("claude-d") },
		"its name, a resume":   func() int { return f.run("claude-d", "--resume", sid) },
	} {
		code := run()
		f.refused(name, code, before)
		if want := "claude-profile: config claude-d names profile default: profile default (~/.claude) is reserved for Claude Desktop: " +
			"claude-profile starts nothing there (use another profile: work)\n"; f.errb.String() != want {
			t.Errorf("%s: stderr\n got %q\nwant %q", name, f.errb.String(), want)
		}
	}
	if len(f.runs) != 0 {
		t.Errorf("programs were run: %q", f.runs)
	}
	// The config of another profile launches.
	f.run("claude-w")
	if len(f.execs) != 1 || envOf(f.execs[0].env)["CLAUDE_CONFIG_DIR"] != filepath.Join(f.home, ".claude-work") {
		t.Errorf("claude-w: %+v; stderr %s", f.execs, f.errb)
	}
}

// CLAUDE_PROFILE=default inherited (a session a bare claude started) chooses
// nothing: without a terminal that is an error, with one the menu asks.
func TestInheritedReservedProfileIsNotTaken(t *testing.T) {
	launches := map[string][]string{
		"a launcher": {"claude-launch"},
		"claude -p":  {"claude", "-p", "hi"},
		"run":        {"claude-profile", "run"},
		"run -- -p":  {"claude-profile", "run", "--", "-p", "hi"},
	}
	for name, argv := range launches {
		t.Run(name+", no terminal", func(t *testing.T) {
			f, _ := reservedFixture(t)
			f.profile("work", "w@example.com")
			f.d.Env["CLAUDE_PROFILE"] = "default"
			before := f.desktop()
			code := f.run(argv[0], argv[1:]...)
			if code != exitUsage || len(f.execs) != 0 || len(f.runs) != 0 {
				t.Errorf("exit %d, execs %+v, runs %q; stderr %s", code, f.execs, f.runs, f.errb)
			}
			// The profiles to use instead do not include the default.
			// And it says why the inherited profile was not used.
			if want := "claude-profile: The inherited CLAUDE_PROFILE=default is not used: that profile is reserved for Claude Desktop. no profile selected and no terminal for the menu; use claude-profile run --profile NAME (profiles: work)\n"; f.errb.String() != want {
				t.Errorf("stderr:\n got %q\nwant %q", f.errb.String(), want)
			}
			if after := f.desktop(); !maps.Equal(before, after) {
				t.Errorf("the default profile changed: %q", after)
			}
			// The same launch with a profile that is not reserved inherited
			// is taken: it is the default that made the difference.
			f.d.Env["CLAUDE_PROFILE"] = "work"
			f.run(argv[0], argv[1:]...)
			if len(f.execs) != 1 || envOf(f.execs[0].env)["CLAUDE_CONFIG_DIR"] != filepath.Join(f.home, ".claude-work") {
				t.Errorf("CLAUDE_PROFILE=work: %+v; stderr %s", f.execs, f.errb)
			}
		})
		t.Run(name+", a terminal", func(t *testing.T) {
			f, _ := reservedFixture(t)
			work := f.profile("work", "w@example.com")
			f.d.Env["CLAUDE_PROFILE"] = "default"
			before := f.desktop()
			// default has no number: 1 new for me@, 2 work, 3 new for w@, 4 new.
			f.tty = "2\n"
			f.run(argv[0], argv[1:]...)
			if !strings.Contains(f.errb.String(), "Choose 1-4, q to quit: ") {
				t.Errorf("no menu: %s", f.errb)
			}
			if len(f.execs) != 1 || envOf(f.execs[0].env)["CLAUDE_CONFIG_DIR"] != work || envOf(f.execs[0].env)["CLAUDE_PROFILE"] != "work" {
				t.Errorf("execs %+v; stderr %s", f.execs, f.errb)
			}
			if after := f.desktop(); !maps.Equal(before, after) {
				t.Errorf("the default profile changed: %q", after)
			}
		})
	}
}

// The numbered menu shows the default profile and a config of it without a
// number; no number, and no remembered choice, starts anything in it.
func TestNumberedMenuDoesNotOfferTheReservedProfile(t *testing.T) {
	setup := func(t *testing.T) *fixture {
		f, _ := reservedFixture(t)
		f.profile("work", "w@example.com")
		f.config(`{"configs": {"claude-d": {"profile": "default"}, "claude-w": {"profile": "work"}}}`)
		return f
	}
	f := setup(t)
	f.tty = "q\n"
	f.run("claude-profile")
	want := fmt.Sprintf(`me@example.com
       default          %[1]s/.claude  (reserved for Claude Desktop)
         claude-d  (config)
    1) + new profile for me@example.com
w@example.com
    2) work             %[1]s/.claude-work
    3)   claude-w  (config)
    4) + new profile for w@example.com
not logged in
    5) + new profile
Choose 1-5, q to quit: `, f.home)
	if !strings.HasPrefix(f.errb.String(), want) {
		t.Errorf("menu:\n got %q\nwant %q", f.errb.String(), want)
	}
	// Each number, and what comes after the last: nothing is started in
	// the default profile, and the numbers of the profile and the config
	// start them.
	started := map[string]string{}
	for n := 0; n <= 6; n++ {
		for _, argv := range [][]string{{"claude-profile"}, {"claude-profile", "run"}, {"claude-launch"}} {
			f := setup(t)
			before := f.desktop()
			// A new profile's name is asked for: no answer cancels it.
			f.tty = fmt.Sprintf("%d\n", n)
			f.run(argv[0], argv[1:]...)
			for _, e := range f.execs {
				env := envOf(e.env)
				dir, ok := env["CLAUDE_CONFIG_DIR"]
				if !ok || dir == filepath.Join(f.home, ".claude") || env["CLAUDE_PROFILE"] == "default" {
					t.Errorf("%q, %d: started in the default profile: %q", argv, n, e.env)
				}
				started[fmt.Sprint(n)] = env["CLAUDE_PROFILE"] + "/" + env["CLAUDE_PROFILE_CONFIG"]
			}
			if after := f.desktop(); !maps.Equal(before, after) {
				t.Errorf("%q, %d: the default profile changed: %q", argv, n, after)
			}
		}
	}
	if want := map[string]string{"2": "work/", "3": "work/claude-w"}; !maps.Equal(started, want) {
		t.Errorf("started by number: %v, want %v", started, want)
	}

	// A default remembered from before it was reserved, or a config of it:
	// Enter chooses nothing.
	for _, last := range []string{"profile:default", "config:claude-d"} {
		f := setup(t)
		if err := menu.SaveLast(menu.StatePath(f.d.Env, f.home), last); err != nil {
			t.Fatal(err)
		}
		before := f.desktop()
		f.tty = "\n"
		code := f.run("claude-profile")
		if code == exitOK || len(f.execs) != 0 || !strings.Contains(f.errb.String(), "Choose 1-5, q to quit: ") {
			t.Errorf("last %s: exit %d, execs %+v; stderr %s", last, code, f.execs, f.errb)
		}
		if after := f.desktop(); !maps.Equal(before, after) {
			t.Errorf("last %s: the default profile changed: %q", last, after)
		}
		// A remembered choice that is not reserved is what Enter chooses.
		if err := menu.SaveLast(menu.StatePath(f.d.Env, f.home), "profile:work"); err != nil {
			t.Fatal(err)
		}
		f.run("claude-profile")
		if len(f.execs) != 1 || !strings.Contains(f.errb.String(), "Choose 1-5 [2], q to quit: ") {
			t.Errorf("last profile:work: execs %+v; stderr %s", f.execs, f.errb)
		}
	}
}

// A session that only the default profile holds is not resumed; one that a
// named profile holds too is resumed there.
func TestResumeOfASessionInTheReservedProfile(t *testing.T) {
	resumes := map[string][]string{
		"resume ID":         {"claude-profile", "resume", sid},
		"resume NAME":       {"claude-profile", "resume", "desk-session"},
		"resume --window":   {"claude-profile", "resume", "--window", "new", sid},
		"run -- --resume":   {"claude-profile", "run", "--", "--resume", sid},
		"run -- --resume=":  {"claude-profile", "run", "--", "--resume=" + sid},
		"run -- -r":         {"claude-profile", "run", "--", "-r", sid},
		"claude --resume":   {"claude", "--resume", sid},
		"launcher --resume": {"claude-launch", "--resume", sid, "--model", "opus"},
	}
	for name, argv := range resumes {
		t.Run(name+", only in default", func(t *testing.T) {
			f, _ := reservedFixture(t)
			f.profile("work", "w@example.com")
			f.d.Env["TMUX"] = "/sock,1,0"
			f.d.Env["TMUX_TMPDIR"] = f.root
			// Even with a terminal, and with a profile inherited: there is
			// nothing to ask.
			f.tty = "2\n"
			f.d.Env["CLAUDE_PROFILE"] = "work"
			before := f.desktop()
			code := f.run(argv[0], argv[1:]...)
			f.refused(name, code, before)
			if want := "claude-profile: session " + sid + " is in profile default (~/.claude), which is reserved for Claude Desktop: " +
				"claude-profile resumes nothing there (move it out with claude-profile migrate --move --to PROFILE " + sid + ")\n"; f.errb.String() != want {
				t.Errorf("stderr:\n got %q\nwant %q", f.errb.String(), want)
			}
			if len(f.chdirs) != 0 {
				t.Errorf("changed directory: %q", f.chdirs)
			}
		})
		t.Run(name+", in default and in work", func(t *testing.T) {
			f, _ := reservedFixture(t)
			work := f.profile("work", "w@example.com")
			f.write(filepath.Join(work, "projects", "-src", sid+".jsonl"),
				`{"type":"custom-title","customTitle":"desk-session","sessionId":"`+sid+`"}`+"\n", 0o600)
			f.d.Env["TMUX"] = "/sock,1,0"
			f.d.Env["TMUX_TMPDIR"] = f.root
			before := f.desktop()
			f.run(argv[0], argv[1:]...)
			if len(f.execs) != 1 {
				t.Fatalf("%d execs; stderr %s", len(f.execs), f.errb)
			}
			e := f.execs[0]
			if slices.Contains(argv, "--window") {
				// tmux is given the launch in work.
				if got := strings.Join(e.argv, " "); !strings.Contains(got, " run --profile work -- --resume "+sid) {
					t.Errorf("argv: %s", got)
				}
			} else {
				if env := envOf(e.env); env["CLAUDE_CONFIG_DIR"] != work || env["CLAUDE_PROFILE"] != "work" {
					t.Errorf("not resumed in work: %q", e.env)
				}
				if got := strings.Join(e.argv, " "); !strings.Contains(got, sid) {
					t.Errorf("argv does not resume the session: %s", got)
				}
			}
			if strings.Contains(f.errb.String(), "several") || strings.Contains(f.errb.String(), "Choose") {
				t.Errorf("asked which profile: %s", f.errb)
			}
			if after := f.desktop(); !maps.Equal(before, after) {
				t.Errorf("the default profile changed: %q", after)
			}
		})
	}
	// A session that is running in the default profile: refused as reserved,
	// with nothing started.
	t.Run("running in default", func(t *testing.T) {
		f, def := reservedFixture(t)
		f.process(500, 1, "4242", "claude")
		f.write(filepath.Join(def, "sessions", "500.json"), `{"pid":500,"sessionId":"`+sid+`","procStart":"4242","status":"idle"}`, 0o644)
		before := f.desktop()
		code := f.run("claude-profile", "resume", sid)
		if code == exitOK || len(f.execs) != 0 {
			t.Errorf("exit %d, execs %+v; stderr %s", code, f.execs, f.errb)
		}
		if after := f.desktop(); !maps.Equal(before, after) {
			t.Errorf("the default profile changed: %q", after)
		}
	})
}

func TestMigrateNeverPutsASessionInTheReservedProfile(t *testing.T) {
	for _, args := range [][]string{
		{"--move", "--to", "default", sid2},
		{"--copy", "--to", "default", sid2},
		{"--copy", "--to", "default", "work-session"},
		{"--move", "--from", "work", "--to", "default", sid2},
		{"--move", "--dry-run", "--to", "default", sid2},
		{"--copy", "--json", "--to", "default", sid2},
		// With the session left to be picked, too: before anything is asked.
		{"--move", "--to", "default"},
		{"--copy", "--from", "work", "--to", "default"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			f, _ := reservedFixture(t)
			work := f.profile("work", "w@example.com")
			f.profile("third", "t@example.com")
			f.write(filepath.Join(work, "projects", "-src", sid2+".jsonl"),
				`{"type":"custom-title","customTitle":"work-session","sessionId":"`+sid2+`"}`+"\n", 0o600)
			f.write(filepath.Join(work, "history.jsonl"), `{"display":"hi","sessionId":"`+sid2+`"}`+"\n", 0o600)
			f.tty = "1\ny\n"
			before, workBefore := f.desktop(), f.tree(work)
			code := f.run("claude-profile", append([]string{"migrate"}, args...)...)
			f.refused("migrate", code, before)
			if want := "claude-profile: profile default (~/.claude) is reserved for Claude Desktop: claude-profile puts no session there (use another profile: third, work)\n"; f.errb.String() != want {
				t.Errorf("stderr:\n got %q\nwant %q", f.errb.String(), want)
			}
			if f.out.Len() != 0 {
				t.Errorf("stdout: %s", f.out)
			}
			if after := f.tree(work); !maps.Equal(workBefore, after) {
				t.Errorf("the source profile changed: %q", after)
			}
			if len(f.runs) != 0 {
				t.Errorf("programs were run: %q", f.runs)
			}
		})
	}
}

// A session can be taken out of the default profile: that is the one thing
// done there.
func TestMigrateOutOfTheReservedProfile(t *testing.T) {
	rel := filepath.Join("projects", "-src", sid+".jsonl")
	t.Run("move", func(t *testing.T) {
		f, def := reservedFixture(t)
		work := f.profile("work", "w@example.com")
		if got := f.run("claude-profile", "migrate", "--move", "--from", "default", "--to", "work", sid); got != exitOK {
			t.Fatalf("exit %d: %s", got, f.errb)
		}
		if !strings.Contains(f.out.String(), "moved session "+sid+" from default to work") {
			t.Errorf("output:\n%s", f.out)
		}
		if exists(filepath.Join(def, rel)) || exists(filepath.Join(def, "file-history", sid)) ||
			!exists(filepath.Join(work, rel)) || !exists(filepath.Join(work, "file-history", sid, "abc@v1")) {
			t.Error("the session did not move out of default")
		}
		// Now it can be resumed, in work.
		f.run("claude-profile", "resume", sid)
		if len(f.execs) != 1 || envOf(f.execs[0].env)["CLAUDE_CONFIG_DIR"] != work {
			t.Errorf("resume after the move: %+v; stderr %s", f.execs, f.errb)
		}
	})
	t.Run("move, the source found", func(t *testing.T) {
		f, def := reservedFixture(t)
		work := f.profile("work", "w@example.com")
		if got := f.run("claude-profile", "migrate", "--move", "--to", "work", "desk-session"); got != exitOK {
			t.Fatalf("exit %d: %s", got, f.errb)
		}
		if exists(filepath.Join(def, rel)) || !exists(filepath.Join(work, rel)) {
			t.Error("the session did not move out of default")
		}
	})
	t.Run("copy", func(t *testing.T) {
		f, _ := reservedFixture(t)
		work := f.profile("work", "w@example.com")
		before := f.desktop()
		if got := f.run("claude-profile", "migrate", "--copy", "--json", "--from", "default", "--to", "work", sid); got != exitOK {
			t.Fatalf("exit %d: %s", got, f.errb)
		}
		var res migrateResult
		if err := json.Unmarshal(f.out.Bytes(), &res); err != nil {
			t.Fatalf("%v in %s", err, f.out)
		}
		if res.Action != "copy" || res.From != "default" || res.To != "work" || res.SourceSessionID != sid || res.SessionID == sid ||
			res.Transcript != filepath.Join(work, "projects", "-src", res.SessionID+".jsonl") || !exists(res.Transcript) {
			t.Errorf("result = %+v", res)
		}
		// A copy leaves the default profile exactly as it was.
		if after := f.desktop(); !maps.Equal(before, after) {
			t.Errorf("the default profile changed:\nbefore %q\n after %q", before, after)
		}
	})
}

// The interactive migrate offers the default profile as where to take a
// session from, and never as where to put it.
func TestMigratePickOffersTheReservedProfileOnlyAsTheSource(t *testing.T) {
	setup := func(t *testing.T) (f *fixture, def, work, third string) {
		f, def = reservedFixture(t)
		work = f.profile("work", "c@example.com")
		third = f.profile("third", "t@example.com")
		f.write(filepath.Join(work, "projects", "-src", sid2+".jsonl"),
			`{"type":"custom-title","customTitle":"work-session","sessionId":"`+sid2+`"}`+"\n", 0o600)
		return
	}
	// Accounts sort c@ (work), me@ (default), t@ (third).
	t.Run("from default", func(t *testing.T) {
		f, def, work, third := setup(t)
		f.tty = "2\n1\n1\nm\ny\n" // from default, its session, to work, move, yes
		if got := f.run("claude-profile", "migrate"); got != exitOK {
			t.Fatalf("exit %d: %s", got, f.errb)
		}
		from, to, _ := strings.Cut(f.errb.String(), "Migrate it to which profile?")
		to, _, _ = strings.Cut(to, "Move it there")
		for _, want := range []string{"Migrate a session from which profile?\n", "    1) work ", "    2) default ", "(reserved for Claude Desktop)  (1 session)",
			"    3) third ", "Choose 1-3, q to quit: ", "Sessions in default, newest first (1)", "desk-session"} {
			if !strings.Contains(from, want) {
				t.Errorf("the source prompts lack %q:\n%s", want, from)
			}
		}
		if strings.Contains(to, "default ") || strings.Contains(to, def+" ") || !strings.Contains(to, "    1) work ") ||
			!strings.Contains(to, "    2) third ") || !strings.Contains(to, "Choose 1-2, q to quit: ") {
			t.Errorf("the destination menu:\n%s", to)
		}
		rel := filepath.Join("projects", "-src", sid+".jsonl")
		if exists(filepath.Join(def, rel)) || !exists(filepath.Join(work, rel)) || exists(filepath.Join(third, "projects")) {
			t.Error("the session did not move from default to work")
		}
	})
	t.Run("from work", func(t *testing.T) {
		f, def, work, third := setup(t)
		before := f.desktop()
		// From work, its session; of the destinations (third only), each
		// number there could be: 1 is third, 2 is not a choice.
		f.tty = "1\n1\n2\n1\nc\ny\n"
		if got := f.run("claude-profile", "migrate"); got != exitOK {
			t.Fatalf("exit %d: %s", got, f.errb)
		}
		_, to, _ := strings.Cut(f.errb.String(), "Migrate it to which profile?")
		to, _, _ = strings.Cut(to, "Move it there")
		if strings.Contains(to, "default ") || strings.Contains(to, def+" ") || !strings.Contains(to, "    1) third ") ||
			!strings.Contains(to, "Choose 1-1, q to quit: ") || !strings.Contains(to, `"2" is not a choice.`) {
			t.Errorf("the destination menu:\n%s", to)
		}
		if !strings.Contains(f.out.String(), "copied session "+sid2+" from work to third as ") || !exists(filepath.Join(third, "projects", "-src")) ||
			!exists(filepath.Join(work, "projects", "-src", sid2+".jsonl")) {
			t.Errorf("not copied to third:\n%s", f.out)
		}
		if after := f.desktop(); !maps.Equal(before, after) {
			t.Errorf("the default profile changed: %q", after)
		}
	})
	t.Run("only default to go to", func(t *testing.T) {
		f := newFixture(t)
		f.profile("default", "me@example.com")
		work := f.profile("work", "c@example.com")
		f.write(filepath.Join(work, "projects", "-src", sid2+".jsonl"), "{}\n", 0o600)
		before := f.desktop()
		f.tty = "1\n1\n1\nm\ny\n"
		if got := f.run("claude-profile", "migrate"); got != exitFail || !strings.Contains(f.errb.String(), "there is no other profile to migrate to (make one with claude-profile new)") {
			t.Errorf("exit %d:\n%s", got, f.errb)
		}
		if after := f.desktop(); !maps.Equal(before, after) || !exists(filepath.Join(work, "projects", "-src", sid2+".jsonl")) {
			t.Errorf("something was migrated: %q", after)
		}
	})
}

func TestChromeCommandOnTheReservedProfile(t *testing.T) {
	f, _ := reservedFixture(t)
	f.profile("work", "b@example.com")
	const cfg = `{"chromes": {"one": {"account": "me@example.com"}, "two": {"account": "me@example.com"}},
		"profiles": {"default": {"chromes": ["two"]}}, "link_dir": "/x"}`
	f.config(cfg)
	path := filepath.Join(f.home, ".config", "claude-profile", "config.json")
	before := f.desktop()
	// A Chrome that is the default's already, one that is not, and one that
	// does not exist: nothing is set.
	for _, name := range []string{"one", "two", "nope"} {
		code := f.run("claude-profile", "chrome", "default", name)
		f.refused("chrome default "+name, code, before)
		if want := "claude-profile: profile default (~/.claude) is reserved for Claude Desktop: claude-profile sets no Chrome there (use another profile: work)\n"; f.errb.String() != want {
			t.Errorf("chrome default %s: stderr\n got %q\nwant %q", name, f.errb.String(), want)
		}
		if data, _ := os.ReadFile(path); string(data) != cfg {
			t.Errorf("chrome default %s: config.json was rewritten:\n%s", name, data)
		}
	}
	// Showing still works.
	if code := f.run("claude-profile", "chrome", "default"); code != exitOK || f.out.String() != "two\tdefault\tstopped\tme@example.com\n" {
		t.Errorf("chrome default: %d %q %s", code, f.out, f.errb)
	}
	// And setting another profile's.
	if code := f.run("claude-profile", "chrome", "work", "one"); code != exitOK {
		t.Errorf("chrome work one: %d %s", code, f.errb)
	}
	if data, _ := os.ReadFile(path); string(data) == cfg {
		t.Error("chrome work one did not write config.json: the check above proves nothing")
	}
}

func TestSettingsCommandOnTheReservedProfile(t *testing.T) {
	f, def := reservedFixture(t)
	before := f.desktop()
	for _, env := range []map[string]string{{}, {"EDITOR": "myedit -w"}, {"VISUAL": "vis"}} {
		for k, v := range env {
			f.d.Env[k] = v
		}
		code := f.run("claude-profile", "settings", "default")
		f.refused(fmt.Sprintf("settings default with %v", env), code, before)
		if want := "claude-profile: profile default (~/.claude) is reserved for Claude Desktop: claude-profile edits no settings there (make a profile with claude-profile new NAME)\n"; f.errb.String() != want {
			t.Errorf("stderr:\n got %q\nwant %q", f.errb.String(), want)
		}
	}
	// Where the file is can still be asked.
	code := f.run("claude-profile", "settings", "--path", "default")
	if want := filepath.Join(def, "settings.json") + "\n"; code != exitOK || f.out.String() != want {
		t.Errorf("--path: %d %q, want %q; stderr %s", code, f.out, want, f.errb)
	}
	if len(f.execs) != 0 {
		t.Errorf("--path started something: %+v", f.execs)
	}
	// Another profile's settings open.
	work := f.profile("work", "b@example.com")
	f.run("claude-profile", "settings", "work")
	if len(f.execs) != 1 || !slices.Equal(f.execs[0].argv, []string{"vis", filepath.Join(work, "settings.json")}) {
		t.Errorf("settings work: %+v; stderr %s", f.execs, f.errb)
	}
}

func TestDoctorReservedProfile(t *testing.T) {
	cases := map[string]struct {
		account, config string
		code            int
		want, dontWant  []string
	}{
		"logged in": {"me@example.com", `{}`, exitOK,
			[]string{"note  profile default (me@example.com) is reserved for Claude Desktop: nothing is started or changed in it\n", "ok    profile work (w@example.com)\n"},
			[]string{"FAIL", "ok    profile default"}},
		"not logged in": {"", `{}`, exitOK,
			[]string{"note  profile default (not logged in) is reserved for Claude Desktop: nothing is started or changed in it\n"},
			[]string{"FAIL", "profile default is not logged in"}},
		"a config names it": {"me@example.com", `{"configs": {"claude-d": {"profile": "default"}, "claude-w": {"profile": "work"}}}`, exitFail,
			[]string{"FAIL  config claude-d: names profile default, which is reserved for Claude Desktop: it cannot be launched\n", "ok    config claude-w\n",
				"note  profile default (me@example.com) is reserved for Claude Desktop"},
			[]string{"FAIL  config claude-w", "ok    config claude-d"}},
		"a config names another": {"me@example.com", `{"configs": {"claude-w": {"profile": "work"}}}`, exitOK,
			[]string{"ok    config claude-w\n"}, []string{"FAIL"}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.profile("default", tc.account)
			f.profile("work", "w@example.com")
			f.controllers()
			f.config(tc.config)
			f.claudeIsProfile()
			f.run("claude-profile", "setup", "install")
			if code := f.run("claude-profile", "doctor"); code != tc.code {
				t.Errorf("doctor: exit %d, want %d:\n%s%s", code, tc.code, f.out, f.errb)
			}
			f.wantOut(tc.want, tc.dontWant)
		})
	}
}

// reserved is an always-present key of list --json's profiles, which
// --json's rows and show --json: true for the default profile only.
func TestReservedInJSON(t *testing.T) {
	f, def := reservedFixture(t)
	work := f.profile("work", "c@example.com")
	f.profile("fresh", "")
	f.write(filepath.Join(work, "projects", "-src", sid2+".jsonl"), "{}\n", 0o644)
	f.write(filepath.Join(f.root, "proc", "4242", "environ"), "CLAUDE_CONFIG_DIR="+work+"\x00", 0o644)
	f.write(filepath.Join(f.root, "proc", "77", "environ"), "HOME=/h\x00", 0o644)
	f.write(filepath.Join(f.root, "proc", "78", "environ"), "CLAUDE_CONFIG_DIR="+def+"\x00", 0o644)
	f.write(filepath.Join(f.root, "proc", "999", "environ"), "CLAUDE_CONFIG_DIR=/elsewhere\x00", 0o644)
	before := f.desktop()

	// reserved reads the key from a decoded object: present, and a boolean.
	reserved := func(what string, obj map[string]any) bool {
		t.Helper()
		v, ok := obj["reserved"].(bool)
		if !ok {
			t.Fatalf("%s: no boolean reserved key in %v", what, obj)
		}
		return v
	}

	if code := f.run("claude-profile", "list", "--json"); code != exitOK {
		t.Fatalf("list: exit %d: %s", code, f.errb)
	}
	var list struct {
		Profiles []map[string]any `json:"profiles"`
	}
	if err := json.Unmarshal(f.out.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, p := range list.Profiles {
		got[p["name"].(string)] = reserved("list", p)
	}
	if want := map[string]bool{"default": true, "fresh": false, "work": false}; !maps.Equal(got, want) {
		t.Errorf("list --json reserved: %v, want %v", got, want)
	}

	for arg, want := range map[string]bool{sid: true, "77": true, "78": true, sid2: false, "4242": false, "999": false} {
		if code := f.run("claude-profile", "which", "--json", arg); code != exitOK {
			t.Fatalf("which %s: exit %d: %s", arg, code, f.errb)
		}
		var rows []map[string]any
		if err := json.Unmarshal(f.out.Bytes(), &rows); err != nil || len(rows) != 1 {
			t.Fatalf("which %s: %v in %s", arg, err, f.out)
		}
		if got := reserved("which "+arg, rows[0]); got != want {
			t.Errorf("which --json %s: reserved %v, want %v (%v)", arg, got, want, rows[0])
		}
	}

	for name, want := range map[string]bool{"default": true, "work": false, "fresh": false} {
		if code := f.run("claude-profile", "show", "--json", name); code != exitOK {
			t.Fatalf("show %s: exit %d: %s", name, code, f.errb)
		}
		var out map[string]any
		if err := json.Unmarshal(f.out.Bytes(), &out); err != nil {
			t.Fatalf("show %s: %v in %s", name, err, f.out)
		}
		if got := reserved("show "+name, out); got != want || out["profile"] != name {
			t.Errorf("show --json %s: reserved %v, want %v", name, got, want)
		}
	}
	// Reporting changed nothing.
	if after := f.desktop(); !maps.Equal(before, after) {
		t.Errorf("the default profile changed: %q", after)
	}
}

// The text of list and show says which profile is reserved.
func TestListAndShowTextSayReserved(t *testing.T) {
	f, def := reservedFixture(t)
	work := f.profile("work", "c@example.com")
	f.config(`{"configs": {"claude-d": {"profile": "default"}}}`)
	if code := f.run("claude-profile", "list"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	want := fmt.Sprintf("c@example.com\n  work             %s\nme@example.com\n  default          %s  (reserved for Claude Desktop)\n    claude-d  (config)\nnot logged in\n", work, def)
	if f.out.String() != want {
		t.Errorf("list:\n got %q\nwant %q", f.out.String(), want)
	}

	if code := f.run("claude-profile", "show", "default"); code != exitOK {
		t.Fatalf("show default: exit %d: %s", code, f.errb)
	}
	if want := "profile          default (reserved for Claude Desktop: nothing is started or changed in it)\nconfig directory " + def + "\naccount          me@example.com\n"; !strings.HasPrefix(f.out.String(), want) {
		t.Errorf("show default:\n got %q\nwant it to start %q", f.out.String(), want)
	}
	if code := f.run("claude-profile", "show", "work"); code != exitOK || !strings.HasPrefix(f.out.String(), "profile          work\n") ||
		strings.Contains(f.out.String(), reservedText) {
		t.Errorf("show work: %d\n%s", code, f.out)
	}
}

// The picker's rows carry which profile is reserved, a config of it too.
func TestPickerRowsMarkTheReservedProfile(t *testing.T) {
	f, _ := reservedFixture(t)
	f.profile("work", "b@example.com")
	f.config(`{"configs": {"claude-d": {"profile": "default"}, "claude-w": {"profile": "work"}}}`)
	w, err := load(f.d)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, r := range pickerRows(w) {
		got[r.Key()] = r.Reserved
	}
	want := map[string]bool{"": false, "profile:default": true, "config:claude-d": true, "new:me@example.com": false,
		"profile:work": false, "config:claude-w": false, "new:b@example.com": false, "new:": false}
	if !maps.Equal(got, want) {
		t.Errorf("reserved rows: %v, want %v", got, want)
	}
}

// Another name for ~/.claude is as reserved as "default": what is protected
// is the directory.
func TestAnotherNameForTheReservedDirectoryIsReserved(t *testing.T) {
	for _, how := range []string{"extra_profiles", "symlink"} {
		t.Run(how, func(t *testing.T) {
			f, def := reservedFixture(t)
			f.profile("work", "a@example.com")
			switch how {
			case "extra_profiles":
				f.config(`{"extra_profiles": {"desk": "~/.claude"}}`)
			case "symlink":
				// Discovered as ~/.claude-desk: the link's target holds a
				// .claude.json.
				f.write(filepath.Join(def, ".claude.json"), `{}`, 0o644)
				if err := os.Symlink(def, filepath.Join(f.home, ".claude-desk")); err != nil {
					t.Fatal(err)
				}
			}
			before := f.desktop()
			f.refused("run --profile desk", f.run("claude-profile", "run", "--profile", "desk"), before)
			if !strings.Contains(f.errb.String(), "profile desk (") {
				t.Errorf("the refusal does not name the profile asked for: %s", f.errb)
			}
			f.refused("settings desk", f.run("claude-profile", "settings", "desk"), before)
			f.refused("migrate --to desk", f.run("claude-profile", "migrate", "--copy", "--to", "desk", "--from", "default", sid), before)
			if code := f.run("claude-profile", "list"); code != exitOK || !strings.Contains(f.out.String(), "desk") ||
				strings.Count(f.out.String(), "(reserved for Claude Desktop)") != 2 {
				t.Errorf("list: exit %d, want default and desk both marked reserved:\n%s", code, f.out)
			}
			// The control: the other profile still launches.
			if code := f.run("claude-profile", "run", "--profile", "work"); len(f.execs) != 1 {
				t.Errorf("run --profile work: exit %d, execs %+v; stderr %s", code, f.execs, f.errb)
			}
		})
	}
}

// A profile whose directory is inside ~/.claude, or is the home directory
// (whose .claude.json is Claude Desktop's), would have Claude write Claude
// Desktop's files: it is reserved too.
func TestAProfileInsideTheReservedDirectoryIsReserved(t *testing.T) {
	for name, dir := range map[string]string{"nested": "~/.claude/sub", "homeprof": "~"} {
		t.Run(name, func(t *testing.T) {
			f, def := reservedFixture(t)
			f.profile("work", "a@example.com")
			if err := os.MkdirAll(filepath.Join(def, "sub"), 0o755); err != nil {
				t.Fatal(err)
			}
			f.config(`{"extra_profiles": {"` + name + `": "` + dir + `"}}`)
			before := f.desktop()
			f.refused("run --profile "+name, f.run("claude-profile", "run", "--profile", name), before)
			if code := f.run("claude-profile", "list", "--json"); code != exitOK ||
				strings.Count(f.out.String(), `"reserved": true`) != 2 {
				t.Errorf("list --json: exit %d, want default and %s reserved:\n%s", code, name, f.out)
			}
		})
	}
}

// With no profile but the reserved one and no terminal, the message says
// how to make one.
func TestOnlyTheReservedProfileAndNoTerminal(t *testing.T) {
	f, _ := reservedFixture(t)
	before := f.desktop()
	code := f.run("claude-profile")
	if code != exitUsage || len(f.execs) != 0 {
		t.Errorf("exit %d, execs %+v", code, f.execs)
	}
	if want := "(profiles: none yet: make one with claude-profile new NAME)"; !strings.Contains(f.errb.String(), want) {
		t.Errorf("stderr lacks %q: %s", want, f.errb)
	}
	if after := f.desktop(); !maps.Equal(before, after) {
		t.Errorf("the default profile changed: %q", after)
	}
}

// A destination profile may hold links into Claude Desktop's directory
// (shared project directories, a shared history): migrate writes through
// neither.
func TestMigrateDoesNotWriteIntoTheReservedProfileThroughLinks(t *testing.T) {
	for _, shared := range []string{"projects", "history.jsonl"} {
		t.Run(shared, func(t *testing.T) {
			f, def := reservedFixture(t)
			work := f.profile("work", "w@example.com")
			other := f.profile("other", "o@example.com")
			f.write(filepath.Join(other, "projects", "-p", sid2+".jsonl"),
				`{"type":"custom-title","customTitle":"theirs","sessionId":"`+sid2+`"}`+"\n", 0o600)
			f.write(filepath.Join(other, "history.jsonl"), `{"display":"hi","sessionId":"`+sid2+`"}`+"\n", 0o600)
			f.write(filepath.Join(def, "history.jsonl"), `{"display":"desk","sessionId":"`+sid+`"}`+"\n", 0o600)
			if err := os.Symlink(filepath.Join(def, shared), filepath.Join(work, shared)); err != nil {
				t.Fatal(err)
			}
			before := f.desktop()
			for _, mode := range []string{"--copy", "--move", "--dry-run --move"} {
				code := f.run("claude-profile", append(append([]string{"migrate"}, strings.Fields(mode)...), "--from", "other", "--to", "work", sid2)...)
				if code == exitOK || !strings.Contains(f.errb.String(), "where nothing may be written") {
					t.Errorf("%s: exit %d, stderr %s", mode, code, f.errb)
				}
				if after := f.desktop(); !maps.Equal(before, after) {
					t.Errorf("%s: the default profile changed:\nbefore %q\n after %q", mode, before, after)
				}
				if _, err := os.Stat(filepath.Join(other, "projects", "-p", sid2+".jsonl")); err != nil {
					t.Errorf("%s: the source lost its session: %v", mode, err)
				}
			}
		})
	}
}

// doctor does not judge the reserved profile's login: an account other
// than the one config.json expects is Claude Desktop's business.
func TestDoctorDoesNotFailTheReservedProfileOnItsAccount(t *testing.T) {
	f, _ := reservedFixture(t)
	f.config(`{"profiles": {"default": {"account": "other@example.com"}}}`)
	f.run("claude-profile", "doctor")
	if strings.Contains(f.out.String(), "FAIL  profile default") || !strings.Contains(f.out.String(), "note  profile default (me@example.com) is reserved for Claude Desktop") {
		t.Errorf("doctor:\n%s", f.out)
	}
}

// A destination profile whose directory is not there yet, straight under
// the home directory, is not mistaken for Claude Desktop's.
func TestMigrateToAProfileDirectoryNotYetMade(t *testing.T) {
	f, _ := reservedFixture(t)
	other := f.profile("other", "o@example.com")
	f.write(filepath.Join(other, "projects", "-p", sid2+".jsonl"),
		`{"type":"custom-title","customTitle":"theirs","sessionId":"`+sid2+`"}`+"\n", 0o600)
	f.config(`{"extra_profiles": {"fresh": "~/a/b"}}`)
	if code := f.run("claude-profile", "migrate", "--copy", "--from", "other", "--to", "fresh", sid2); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	if m, _ := filepath.Glob(filepath.Join(f.home, "a", "b", "projects", "-p", "*.jsonl")); len(m) != 1 {
		t.Errorf("the copy is not in the new directory: %q", m)
	}
}
