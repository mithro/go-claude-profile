package cli

import (
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// In migrateFixture's lists, accounts sort c@example.com (work) before
// me@example.com (home): work is the first source, and its one session
// the first row.

const (
	keyDown = "\x1b[B"
	keyLeft = "\x1b[D"
)

var sgrRE = regexp.MustCompile(`\x1b\[[0-9;]*m`)

// text is what the terminal was sent, without the colours: what one cell
// of the picker says is then one piece.
func (p *terminal) text() string { return sgrRE.ReplaceAllString(p.screen(), "") }

// migrated reports where the session of migrateFixture is.
func migrated(dst, work string) (inSource, inDest bool) {
	rel := filepath.Join("projects", "-src", sid+".jsonl")
	return exists(filepath.Join(work, rel)), exists(filepath.Join(dst, rel))
}

// mustNameSession is the whole error of a migrate that has something to
// ask where its picker cannot open, for the reason why. with is what is
// missing besides the session, and use the command line that gives it all.
func mustNameSession(with, why, use string) string {
	if with != "" {
		with = ", with " + with
	}
	return "claude-profile: a session must be named" + with + ": the session picker cannot open (" + why + "). Use claude-profile migrate " + use +
		" SESSION-UUID|SESSION-NAME (profiles: home, work; sessions: claude-profile sessions --state all)\n"
}

// Nothing is asked where the picker cannot open: whatever the command line
// leaves open is a usage error that says what to give, before anything is
// read from or written to a terminal, and before anything is changed.
func TestMigrateThatWouldAskWithoutThePickerIsAUsageError(t *testing.T) {
	commands := map[string]struct {
		args      []string
		with, use string
	}{
		"nothing given":         {nil, "--move or --copy and --to PROFILE", "--move|--copy --to PROFILE"},
		"only the mode":         {[]string{"--move"}, "--to PROFILE", "--move --to PROFILE"},
		"only the destination":  {[]string{"--to", "home"}, "--move or --copy", "--move|--copy --to home"},
		"only the source":       {[]string{"--from", "work"}, "--move or --copy and --to PROFILE", "--move|--copy --to PROFILE --from work"},
		"all but the session":   {[]string{"--copy", "--from", "work", "--to", "home"}, "", "--copy --to home --from work"},
		"a move, to be agreed":  {[]string{"--move", "--to", "home"}, "", "--move --to home"},
		"a dry run":             {[]string{"--move", "--dry-run", "--to", "home"}, "", "--move --to home --dry-run"},
		"a dry run of anything": {[]string{"--dry-run", "--json"}, "--move or --copy and --to PROFILE", "--move|--copy --to PROFILE --dry-run"},
	}
	// Each reason is the only thing in the way, as in
	// TestAProfileThatMustBeChosenWithoutThePickerIsAUsageError; where the
	// machine has no pseudo-terminal the cases run all the same.
	reasons := map[string]struct {
		why   string
		setup func(f *fixture)
	}{
		"stdin is not a terminal": {"stdin is not a terminal", func(f *fixture) { f.d.StdinTTY = func() bool { return false } }},
		"no terminal": {"there is no terminal", func(f *fixture) {
			f.d.OpenTTY = func() (io.ReadCloser, error) { return nil, errors.New("no such device or address") }
		}},
		"the terminal is a file": {"there is no terminal", func(f *fixture) {
			f.d.OpenTTY = func() (io.ReadCloser, error) { return os.Open(os.DevNull) }
		}},
		// What used to answer the numbered questions.
		"the terminal is not a file": {"there is no terminal", func(f *fixture) {
			f.d.OpenTTY = func() (io.ReadCloser, error) { return io.NopCloser(strings.NewReader("1\n1\n1\nm\ny\n")), nil }
		}},
		"TERM not set": {"TERM is not set", func(f *fixture) { delete(f.d.Env, "TERM") }},
		"TERM dumb":    {"TERM is dumb", func(f *fixture) { f.d.Env["TERM"] = "dumb" }},
	}
	for cname, c := range commands {
		for rname, r := range reasons {
			t.Run(cname+", "+rname, func(t *testing.T) {
				f, dst, work := migrateFixture(t)
				f.d.Env["TERM"] = "xterm-256color"
				f.d.StdinTTY = func() bool { return true }
				p, err := tryTerminal(t)
				if err != nil {
					t.Logf("without a pseudo-terminal: %v", err)
					f.d.OpenTTY = func() (io.ReadCloser, error) { return nil, err }
				} else {
					f.d.OpenTTY = p.open
				}
				f.d.Stdin = strings.NewReader("1\n1\n1\nm\ny\n")
				r.setup(f)
				before := f.tree(dst, work)
				code := f.run("claude-profile", append([]string{"migrate"}, c.args...)...)
				if code != exitUsage {
					t.Errorf("exit %d, want %d", code, exitUsage)
				}
				if want := mustNameSession(c.with, r.why, c.use); f.errb.String() != want {
					t.Errorf("stderr:\n got %q\nwant %q", f.errb.String(), want)
				}
				if f.out.Len() != 0 {
					t.Errorf("stdout: %q", f.out)
				}
				if p != nil {
					if got := p.screen(); got != "" {
						t.Errorf("the terminal was written to: %q", got)
					}
				}
				if after := f.tree(dst, work); !maps.Equal(before, after) {
					t.Errorf("something changed on disk:\nbefore %q\n after %q", before, after)
				}
				if len(f.runs) != 0 || len(f.execs) != 0 {
					t.Errorf("something was run: %q %+v", f.runs, f.execs)
				}
			})
		}
	}
}

// The profiles named in the error are those a session can be put in.
func TestMigrateWithoutThePickerNamesNoReservedProfile(t *testing.T) {
	f, _ := reservedFixture(t)
	if got := f.run("claude-profile", "migrate"); got != exitUsage || !strings.HasSuffix(f.errb.String(),
		"(profiles: none yet: make one with claude-profile new NAME; sessions: claude-profile sessions --state all)\n") {
		t.Errorf("exit %d:\n%s", got, f.errb)
	}
}

// A migrate that says everything on the command line asks nothing, and so
// needs no terminal of any kind: none is even opened.
func TestMigrateFullySpecifiedNeedsNoTerminal(t *testing.T) {
	for name, c := range map[string]struct {
		args                []string
		out                 string
		wantSource, wantDst bool
	}{
		"move":         {[]string{"--move", "--to", "home", sid}, "moved session " + sid + " from work to home\n", false, true},
		"move by name": {[]string{"--move", "--from", "work", "--to", "home", "my-session"}, "moved session " + sid + " from work to home\n", false, true},
		"copy":         {[]string{"--copy", "--to", "home", sid}, "copied session " + sid + " from work to home as ", true, false},
		"dry run":      {[]string{"--move", "--dry-run", "--to", "home", sid}, "would move session " + sid + " from work to home\n", true, false},
		"json":         {[]string{"--move", "--json", "--to", "home", sid}, `"action": "move"`, false, true},
	} {
		for tname, setup := range map[string]func(f *fixture){
			"no terminal": func(f *fixture) {},
			"TERM dumb":   func(f *fixture) { f.d.Env["TERM"] = "dumb" },
		} {
			t.Run(name+", "+tname, func(t *testing.T) {
				f, dst, work := migrateFixture(t)
				opened := 0
				f.d.StdinTTY = func() bool { return false }
				f.d.OpenTTY = func() (io.ReadCloser, error) { opened++; return nil, errors.New("no terminal") }
				f.d.Stdin = strings.NewReader("")
				setup(f)
				code := f.run("claude-profile", append([]string{"migrate"}, c.args...)...)
				if code != exitOK || !strings.Contains(f.out.String(), c.out) {
					t.Errorf("exit %d\nstdout: %s\nstderr: %s", code, f.out, f.errb)
				}
				if src, _ := migrated(dst, work); src != c.wantSource || exists(filepath.Join(dst, "projects")) != (c.wantDst || name == "copy") {
					t.Errorf("the source has it: %v; the destination has projects: %v", src, exists(filepath.Join(dst, "projects")))
				}
				if opened != 0 {
					t.Errorf("the terminal was opened %d times", opened)
				}
			})
		}
	}
}

func TestMigratePickEverything(t *testing.T) {
	f, dst, work := migrateFixture(t)
	// From work, its session, to home, move, yes: each once it is asked.
	p := openTerminal(t)
	code := f.pickerSteps(p, [][2]string{
		{"Migrate a session from which profile?", "\r"},
		{"Which session of work?", "\r"},
		{"Migrate it to which profile?", "\r"},
		{"Move it there, or copy it?", "\r"},
		{"Move this session?", keyDown + "\r"},
	}, "claude-profile", "migrate")
	if code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	for _, want := range []string{
		"Migrate a session from which profile?", "c@example.com", "me@example.com",
		"Which session of work? (newest first)", "session  (1)",
		"Migrate it to which profile?", "Move it there, or copy it?", "work no longer has it afterwards: home has it, under the same ID",
		"Move this session?", sid, "No: change nothing", "Yes: move it",
	} {
		if !strings.Contains(p.text(), want) {
			t.Errorf("the picker lacks %q:\n%q", want, p.text())
		}
	}
	// Nothing of the picker is on stderr, and no numbered question anywhere.
	if f.errb.Len() != 0 || strings.Contains(p.text(), " 1) ") || strings.Contains(p.text(), "Choose 1-") {
		t.Errorf("stderr: %q\nterminal: %q", f.errb, p.text())
	}
	if !strings.Contains(f.out.String(), "moved session "+sid+" from work to home") || !strings.Contains(f.out.String(), "verified: 2 files") {
		t.Errorf("output:\n%s", f.out)
	}
	if src, in := migrated(dst, work); src || !in {
		t.Error("the session did not move")
	}
}

// The session's row is filled in from its transcript after the list is up.
func TestMigratePickShowsWhatTheTranscriptSays(t *testing.T) {
	f, _, _ := migrateFixture(t)
	p := openTerminal(t)
	code := f.pickerRunThen(p, func() {
		if !p.shown("my-session", nil) {
			t.Error("the session's name never arrived")
		}
		p.master.WriteString("q")
	}, "claude-profile", "migrate", "--from", "work")
	if code != exitFail {
		t.Errorf("exit %d: %s", code, f.errb)
	}
}

func TestMigratePickOnlyTheSession(t *testing.T) {
	f, dst, work := migrateFixture(t)
	p := openTerminal(t)
	code := f.pickerSteps(p, [][2]string{{"Which session of work?", "\r"}, {"Copy this session?", "y"}},
		"claude-profile", "migrate", "--copy", "--from", "work", "--to", "home")
	if code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	for _, unwanted := range []string{"which profile?", "Move it there"} {
		if strings.Contains(p.text(), unwanted) {
			t.Errorf("asked %q although the flag answered it:\n%q", unwanted, p.text())
		}
	}
	if !strings.Contains(p.text(), "Copy this session?") || !strings.Contains(p.text(), "from work · to home · copy") ||
		!strings.Contains(f.out.String(), "copied session "+sid+" from work to home as ") {
		t.Errorf("terminal:\n%q\nstdout:\n%s", p.text(), f.out)
	}
	if src, _ := migrated(dst, work); !src || !exists(filepath.Join(dst, "projects", "-src")) {
		t.Error("the copy is missing or the source is gone")
	}
}

// Each question alone is asked at a terminal when its flag is missing,
// and not when it is given.
func TestMigratePickAsksOnlyForWhatIsMissing(t *testing.T) {
	questions := map[string]string{
		"source":      "Migrate a session from which profile?",
		"session":     "Which session of work?",
		"destination": "Migrate it to which profile?",
		"mode":        "Move it there, or copy it?",
		"go-ahead":    "Copy this session?",
	}
	answers := map[string]string{"source": "\r", "session": "\r", "destination": "\r", "mode": keyDown + "\r", "go-ahead": "y"}
	for name, c := range map[string]struct {
		args  []string
		asked []string
	}{
		"the source":      {[]string{"--copy", "--to", "home"}, []string{"source", "session", "go-ahead"}},
		"the destination": {[]string{"--copy", "--from", "work"}, []string{"session", "destination", "go-ahead"}},
		"the mode":        {[]string{"--from", "work", "--to", "home"}, []string{"session", "mode", "go-ahead"}},
		"a dry run":       {[]string{"--dry-run", "--copy", "--from", "work", "--to", "home"}, []string{"session"}},
	} {
		t.Run(name, func(t *testing.T) {
			f, dst, work := migrateFixture(t)
			var steps [][2]string
			for _, q := range c.asked {
				steps = append(steps, [2]string{questions[q], answers[q]})
			}
			p := openTerminal(t)
			code := f.pickerSteps(p, steps, "claude-profile", append([]string{"migrate"}, c.args...)...)
			if code != exitOK || !strings.Contains(f.out.String(), "session "+sid+" from work to home as ") {
				t.Fatalf("exit %d\nstdout: %s\nstderr: %s", code, f.out, f.errb)
			}
			for q, text := range questions {
				want := false
				for _, a := range c.asked {
					want = want || a == q
				}
				if got := strings.Contains(p.text(), text); got != want {
					t.Errorf("the %s question asked: %v, want %v", q, got, want)
				}
			}
			if src, _ := migrated(dst, work); !src || exists(filepath.Join(dst, "projects")) == (name == "a dry run") {
				t.Errorf("the source has it: %v; the destination has projects: %v", src, exists(filepath.Join(dst, "projects")))
			}
		})
	}
}

// Leaving any of the questions, or anything but a yes to the last, changes
// nothing, prints nothing and exits 1, as leaving the profile picker does.
func TestMigratePickChangesNothingUnlessConfirmed(t *testing.T) {
	for name, keys := range map[string]string{
		"Enter on No":               "\r\r\r\r\r",
		"n":                         "\r\r\r\rn",
		"q at the go-ahead":         "\r\r\r\rq",
		"Ctrl-C at the go-ahead":    "\r\r\r\r\x03",
		"yes, back, then q":         "\r\r\r\r" + keyDown + keyLeft + "q",
		"q at the mode":             "\r\r\rq",
		"q at the destinations":     "\r\rq",
		"q at the sessions":         "\rq",
		"q at the sources":          "q",
		"Ctrl-C at the sources":     "\x03",
		"what answered the numbers": "1\n1\n1\nm\nq",
	} {
		t.Run(name, func(t *testing.T) {
			f, dst, work := migrateFixture(t)
			before := f.tree(dst, work)
			code, p := f.pickerRun(keys, "claude-profile", "migrate")
			if code != exitFail || f.errb.Len() != 0 || f.out.Len() != 0 {
				t.Errorf("exit %d\nstdout: %q\nstderr: %q", code, f.out, f.errb)
			}
			if _, after, _ := strings.Cut(p.screen(), pickerGone); after != "" {
				t.Errorf("written to the terminal after the picker: %q", after)
			}
			if after := f.tree(dst, work); !maps.Equal(before, after) {
				t.Errorf("something changed on disk:\nbefore %q\n after %q", before, after)
			}
		})
	}
	t.Run("the terminal hangs up", func(t *testing.T) {
		f, dst, work := migrateFixture(t)
		before := f.tree(dst, work)
		p := openTerminal(t)
		code := f.pickerRunThen(p, func() {
			p.master.WriteString("\r\r\r\r")
			if !p.shown("Move this session?", nil) {
				t.Error("the go-ahead was never asked for")
			}
			p.master.Close()
		}, "claude-profile", "migrate")
		if code != exitFail || f.errb.Len() != 0 || f.out.Len() != 0 {
			t.Errorf("exit %d\nstdout: %q\nstderr: %q", code, f.out, f.errb)
		}
		if after := f.tree(dst, work); !maps.Equal(before, after) {
			t.Errorf("something changed on disk:\nbefore %q\n after %q", before, after)
		}
	})
}

func TestMigratePickDryRunDoesNotAsk(t *testing.T) {
	f, dst, work := migrateFixture(t)
	before := f.tree(dst, work)
	code, p := f.pickerRun("\r", "claude-profile", "migrate", "--move", "--dry-run", "--from", "work", "--to", "home")
	if code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	if strings.Contains(p.text(), "Move this session?") || !strings.Contains(p.text(), "dry run: nothing will be changed") ||
		!strings.Contains(f.out.String(), "would move session "+sid) {
		t.Errorf("terminal:\n%q\nstdout:\n%s", p.text(), f.out)
	}
	if after := f.tree(dst, work); !maps.Equal(before, after) {
		t.Error("a dry run changed something")
	}
}

func TestMigratePickRefusals(t *testing.T) {
	t.Run("a running session cannot be picked", func(t *testing.T) {
		f, dst, work := migrateFixture(t)
		f.write(filepath.Join(work, "sessions", "4242.json"), `{"pid":4242,"sessionId":"`+sid+`"}`, 0o644)
		f.write(filepath.Join(f.root, "proc", "4242", "stat"), "4242 (claude) S 1\n", 0o644)
		p := openTerminal(t)
		code := f.pickerRunThen(p, func() {
			p.master.WriteString("\r\r")
			if !p.shown("That session is running (PID 4242); exit it first.", nil) {
				t.Error("the picker never said why")
			}
			// The question stays: these go nowhere, and q leaves.
			p.master.WriteString("\r\rq")
		}, "claude-profile", "migrate")
		if code != exitFail || !strings.Contains(p.text(), "running") || strings.Contains(p.text(), "Migrate it to which profile?") {
			t.Errorf("exit %d:\n%q", code, p.text())
		}
		if src, in := migrated(dst, work); !src || in {
			t.Error("a running session was migrated")
		}
	})
	t.Run("a profile without sessions cannot be picked", func(t *testing.T) {
		f, _, _ := migrateFixture(t)
		p := openTerminal(t)
		code := f.pickerRunThen(p, func() {
			p.master.WriteString(keyDown + "\r")
			if !p.shown("home has no sessions.", nil) {
				t.Error("the picker never said why")
			}
			p.master.WriteString("q")
		}, "claude-profile", "migrate")
		if code != exitFail || strings.Contains(p.text(), "Which session of") {
			t.Errorf("exit %d:\n%q", code, p.text())
		}
	})
	// What the command line gave is checked before the picker is shown.
	t.Run("a profile without sessions, given", func(t *testing.T) {
		f, _, _ := migrateFixture(t)
		code, p := f.pickerRun("q", "claude-profile", "migrate", "--from", "home")
		if code != exitFail || f.errb.String() != "claude-profile: profile home has no sessions\n" || p.pickerShown() {
			t.Errorf("exit %d:\n%s", code, f.errb)
		}
	})
	t.Run("no other profile", func(t *testing.T) {
		f := newFixture(t)
		// The reserved profile can be the source.
		def := f.profile("default", "me@example.com")
		f.write(filepath.Join(def, "projects", "-src", sid+".jsonl"), "{}\n", 0o600)
		code, p := f.pickerRun("q", "claude-profile", "migrate")
		if code != exitFail || !strings.Contains(f.errb.String(), "there is no other profile to migrate to (make one with claude-profile new)") || p.pickerShown() {
			t.Errorf("exit %d:\n%s", code, f.errb)
		}
	})
	t.Run("the source is the destination", func(t *testing.T) {
		f, _, _ := migrateFixture(t)
		code, p := f.pickerRun("q", "claude-profile", "migrate", "--copy", "--from", "work", "--to", "work")
		if code != exitUsage || !strings.Contains(f.errb.String(), "--from and --to are both work") || p.pickerShown() {
			t.Errorf("exit %d:\n%s", code, f.errb)
		}
	})
	t.Run("both modes", func(t *testing.T) {
		f, _, _ := migrateFixture(t)
		if got := f.run("claude-profile", "migrate", "--move", "--copy"); got != exitUsage || !strings.Contains(f.errb.String(), "give --move or --copy") {
			t.Errorf("exit %d:\n%s", got, f.errb)
		}
	})
}

func TestHumanBytes(t *testing.T) {
	for n, want := range map[int64]string{0: "0 B", 1023: "1023 B", 1024: "1.0 KiB", 5 << 30: "5.0 GiB"} {
		if got := humanBytes(n); got != want {
			t.Errorf("humanBytes(%d) = %q, want %q", n, got, want)
		}
	}
}
