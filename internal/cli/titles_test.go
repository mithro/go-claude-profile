package cli

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mithro/go-claude-profile/internal/sessions"
	"github.com/mithro/go-claude-profile/internal/tui"
)

const (
	sidFix   = "11111111-0000-4000-8000-000000000011"
	sidAgain = "22222222-0000-4000-8000-000000000022"
	sidDocs  = "33333333-0000-4000-8000-000000000033"
)

// generated writes a session in dir (a profile's directory) that has no
// name, only the title Claude Code generated for it.
func (f *fixture) generated(dir, id, cwd, aiTitle string, age time.Duration) string {
	f.t.Helper()
	if err := os.MkdirAll(cwd, 0o755); err != nil {
		f.t.Fatal(err)
	}
	path := filepath.Join(dir, "projects", sessions.Munge(cwd), id+".jsonl")
	title, err := json.Marshal(aiTitle)
	if err != nil {
		f.t.Fatal(err)
	}
	f.write(path, fmt.Sprintf(`{"type":"user","cwd":%q}`+"\n"+`{"type":"ai-title","aiTitle":%s}`+"\n", cwd, title), 0o644)
	when := time.Now().Add(-age)
	if err := os.Chtimes(path, when, when); err != nil {
		f.t.Fatal(err)
	}
	return path
}

// titleWorld is sessionWorld with three past sessions in work that have
// only generated titles.
func titleWorld(t *testing.T) (*fixture, string) {
	f, work := sessionWorld(t)
	src := filepath.Join(f.root, "src")
	f.generated(work, sidFix, filepath.Join(src, "fix"), "Fix the login bug", 3*time.Hour)
	f.generated(work, sidAgain, filepath.Join(src, "again"), "Fix the login bug again", 4*time.Hour)
	f.generated(work, sidDocs, filepath.Join(src, "docs"), "Write the docs", 5*time.Hour)
	return f, work
}

func TestSessionsSayWhichNamesAreGenerated(t *testing.T) {
	f, work := titleWorld(t)
	f.write(filepath.Join(work, "projects", "-src-prompt", "44444444-0000-4000-8000-000000000044.jsonl"),
		`{"type":"last-prompt","lastPrompt":"do it"}`+"\n", 0o644)
	if code := f.run("claude-profile", "sessions", "--state", "all", "--json"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	var out struct {
		Sessions []map[string]any
	}
	if err := json.Unmarshal(f.out.Bytes(), &out); err != nil {
		t.Fatalf("%v\n%s", err, f.out)
	}
	got := map[string]string{}
	for _, s := range out.Sessions {
		kind, ok := s["label_kind"].(string)
		if !ok {
			t.Errorf("%v has no label_kind", s["session_id"])
		}
		got[s["session_id"].(string)] = kind + " " + s["label"].(string)
	}
	want := map[string]string{
		sidRun: "set running-one", sidSusp: "set suspended-one", sidPast: "set past-one", sidOld: "set old-one",
		// label is as it was: the title itself, with no mark.
		sidFix: "generated Fix the login bug", sidAgain: "generated Fix the login bug again", sidDocs: "generated Write the docs",
		"44444444-0000-4000-8000-000000000044": `prompt "do it"`,
	}
	for id, w := range want {
		if got[id] != w {
			t.Errorf("%s: %q, want %q", id, got[id], w)
		}
	}
	if len(got) != len(want) {
		t.Errorf("sessions: %v", got)
	}

	// The text marks a generated title with "~ ", in the last column, and
	// leaves a name as it is.
	if code := f.run("claude-profile", "sessions", "--state", "all"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	for _, line := range strings.Split(strings.TrimSpace(f.out.String()), "\n") {
		switch {
		case strings.Contains(line, sidFix):
			if !strings.HasSuffix(line, "  ~ Fix the login bug") {
				t.Errorf("a generated title is not marked: %q", line)
			}
		case strings.Contains(line, sidPast):
			if !strings.HasSuffix(line, "  past-one") {
				t.Errorf("a name: %q", line)
			}
		case strings.Contains(line, "44444444-"):
			if !strings.HasSuffix(line, `  "do it"`) {
				t.Errorf("a last prompt: %q", line)
			}
		}
	}
	if n := strings.Count(f.out.String(), "~ "); n != 3 {
		t.Errorf("%d marks, want 3:\n%s", n, f.out)
	}
}

func TestResumeByGeneratedTitle(t *testing.T) {
	f, work := titleWorld(t)
	resumed := func(want string, args ...string) {
		t.Helper()
		f.execs, f.chdirs = nil, nil
		f.run("claude-profile", append([]string{"resume"}, args...)...)
		if len(f.execs) != 1 {
			t.Fatalf("resume %q: %d launches: %s", args, len(f.execs), f.errb)
		}
		e := f.execs[0]
		if got := strings.Join(e.argv, " "); !strings.HasSuffix(got, " --resume "+want) {
			t.Errorf("resume %q: argv %s, want it to end --resume %s", args, got, want)
		}
		if !slices.Contains(e.env, "CLAUDE_CONFIG_DIR="+work) && !slices.Contains(e.argv, "new-window") {
			t.Errorf("resume %q: not in work: %v", args, e.env)
		}
	}
	// The whole title names its session, though another title starts with it.
	resumed(sidFix, "Fix the login bug")
	if want := filepath.Join(f.root, "src", "fix"); !slices.Equal(f.chdirs, []string{want}) {
		t.Errorf("started in %v, want %s", f.chdirs, want)
	}
	// Case is ignored.
	resumed(sidFix, "fix the LOGIN bug")
	// A prefix that only one title has.
	resumed(sidDocs, "write")
	resumed(sidAgain, "Fix the login bug a")
	resumed(sidDocs, "--window", "new", "Write the")

	// A prefix of several titles is a usage error that lists them.
	f.execs = nil
	if code := f.run("claude-profile", "resume", "fix"); code != exitUsage {
		t.Errorf("ambiguous: exit %d, want %d: %s", code, exitUsage, f.errb)
	}
	want := `claude-profile: "fix" matches the generated titles of 2 sessions: give the session ID` + "\n" +
		"  " + sidFix + "  work  Fix the login bug\n" +
		"  " + sidAgain + "  work  Fix the login bug again\n"
	if f.errb.String() != want {
		t.Errorf("ambiguous:\n got %q\nwant %q", f.errb.String(), want)
	}
	// Nothing matches: as before.
	if code := f.run("claude-profile", "resume", "login"); code != exitFail || !strings.Contains(f.errb.String(), `no session "login" in any profile`) {
		t.Errorf("no match: %d %s", code, f.errb)
	}
	if len(f.execs) != 0 {
		t.Errorf("a refused resume launched something: %+v", f.execs)
	}

	// A name that was set wins over a title: "Write the docs" is now also
	// the name of another session.
	f.transcript(work, "55555555-0000-4000-8000-000000000055", filepath.Join(f.root, "src", "named"), "Write the docs", time.Hour)
	resumed("55555555-0000-4000-8000-000000000055", "Write the docs")
	// A name is matched whole and exactly, as before: a prefix of it finds
	// the title.
	resumed(sidDocs, "write the d")

	// A session with a name is not found by the title hidden behind it.
	f.write(filepath.Join(work, "projects", "-src-both", "66666666-0000-4000-8000-000000000066.jsonl"),
		`{"type":"ai-title","aiTitle":"Hidden title"}`+"\n"+`{"type":"custom-title","customTitle":"shown-name"}`+"\n", 0o644)
	f.execs = nil
	if code := f.run("claude-profile", "resume", "Hidden title"); code != exitFail || len(f.execs) != 0 {
		t.Errorf("a title behind a name: %d %+v %s", code, f.execs, f.errb)
	}
}

func TestResumeByTitleOfARunningSessionIsRefused(t *testing.T) {
	f, work := titleWorld(t)
	f.process(700, 1, "7", "claude")
	f.write(filepath.Join(work, "sessions", "700.json"), `{"pid":700,"sessionId":"`+sidDocs+`","procStart":"7","status":"idle"}`, 0o644)
	if code := f.run("claude-profile", "resume", "write the docs"); code != exitFail ||
		!strings.Contains(f.errb.String(), "session "+sidDocs+" is already running (PID 700)") || len(f.execs) != 0 {
		t.Errorf("exit %d, %+v: %s", code, f.execs, f.errb)
	}
}

// What a transcript calls its session is not printed as it is.
func TestAmbiguousTitlesArePrintedClean(t *testing.T) {
	f, work := sessionWorld(t)
	evil := "\x1b]0;owned\x07\x1b[2J"
	f.generated(work, sidFix, filepath.Join(f.root, "src", "fix"), "Evil"+evil+" one\nsecond line", time.Hour)
	f.generated(work, sidAgain, filepath.Join(f.root, "src", "again"), "Evil"+evil+" two", time.Hour)
	if code := f.run("claude-profile", "resume", "evil"); code != exitUsage {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	if !strings.Contains(f.errb.String(), sidFix) || !strings.Contains(f.errb.String(), sidAgain) {
		t.Errorf("the sessions are not listed: %q", f.errb)
	}
	if strings.ContainsAny(f.errb.String(), "\x1b\x07") || strings.Count(f.errb.String(), "\n") != 3 {
		t.Errorf("a control character or a line from a title: %q", f.errb)
	}
}

func TestResumeByTitleAndTheReservedProfile(t *testing.T) {
	// Only in default: refused as reserved, as by ID.
	f, def := reservedFixture(t)
	f.profile("work", "w@example.com")
	other := "77777777-0000-4000-8000-000000000077"
	f.generated(def, other, filepath.Join(f.root, "src", "desk"), "Desk work", time.Hour)
	before := f.desktop()
	code := f.run("claude-profile", "resume", "desk w")
	f.refused("resume by title", code, before)
	if !strings.Contains(f.errb.String(), "session "+other+" is in profile default") || !strings.Contains(f.errb.String(), "reserved for Claude Desktop") {
		t.Errorf("stderr: %s", f.errb)
	}

	// The same session in default and in work: resumed in work.
	f, def = reservedFixture(t)
	work := f.profile("work", "w@example.com")
	f.generated(def, other, filepath.Join(f.root, "src", "desk"), "Desk work", time.Hour)
	f.generated(work, other, filepath.Join(f.root, "src", "desk"), "Desk work", time.Hour)
	f.run("claude-profile", "resume", "desk work")
	if len(f.execs) != 1 || envOf(f.execs[0].env)["CLAUDE_PROFILE"] != "work" {
		t.Fatalf("not resumed in work: %+v %s", f.execs, f.errb)
	}

	// Two sessions, one of them in default: the title names both, and the
	// one in default is not passed over silently.
	f, def = reservedFixture(t)
	work = f.profile("work", "w@example.com")
	f.generated(def, other, filepath.Join(f.root, "src", "desk"), "Desk work", time.Hour)
	f.generated(work, sidFix, filepath.Join(f.root, "src", "fix"), "Desk tidy", time.Hour)
	before = f.desktop()
	code = f.run("claude-profile", "resume", "desk")
	if code != exitUsage || !strings.Contains(f.errb.String(), other+"  default  Desk work") || !strings.Contains(f.errb.String(), sidFix+"  work  Desk tidy") {
		t.Errorf("exit %d: %s", code, f.errb)
	}
	if after := f.desktop(); len(f.execs) != 0 || !maps.Equal(before, after) {
		t.Errorf("something was started (%+v) or the default profile changed: %q", f.execs, after)
	}
}

func TestGotoByGeneratedTitle(t *testing.T) {
	f, work := titleWorld(t)
	selected := func() []string {
		var out []string
		for _, r := range f.runs {
			if r[0] == "tmux" && slices.Contains(r, "select-window") {
				out = append(out, strings.Join(r[3:], " "))
			}
		}
		return out
	}
	// sidFix runs in the pane the registry names; sidDocs is suspended in
	// a pane of its own.
	f.process(490, 1, "1", "bash") // pane %4
	f.process(700, 490, "7", "claude")
	f.write(filepath.Join(work, "sessions", "700.json"), `{"pid":700,"sessionId":"`+sidFix+`","procStart":"7","status":"idle","tmux":"main:@3.%4"}`, 0o644)
	f.process(800, 1, "1", "bash")
	f.process(801, 800, "2", "claude-resume "+sidDocs)
	f.runOut["tmux -S /sock list-panes"] += "%12:@11:5:800:main:docs\n"

	// "fix" is the start of two titles, but only one of those sessions is
	// running or suspended.
	for arg, want := range map[string]string{"Fix the login bug": "main:@3", "fix": "main:@3", "WRITE THE DOCS": "main:@11", "wri": "main:@11"} {
		f.runs = nil
		if code := f.run("claude-profile", "goto", arg); code != exitOK {
			t.Fatalf("goto %q: exit %d: %s", arg, code, f.errb)
		}
		if got := selected(); !slices.Equal(got, []string{"select-window -t " + want}) {
			t.Errorf("goto %q ran %v", arg, got)
		}
	}
	// A past session's title is no session to go to.
	f.runs = nil
	if code := f.run("claude-profile", "goto", "Fix the login bug again"); code != exitFail || !strings.Contains(f.errb.String(), "no running or suspended session") {
		t.Errorf("a past session's title: %d %s", code, f.errb)
	}
	// Several running or suspended sessions: a usage error that lists them.
	f.process(900, 1, "9", "claude")
	f.write(filepath.Join(work, "sessions", "900.json"), `{"pid":900,"sessionId":"`+sidAgain+`","procStart":"9","status":"idle"}`, 0o644)
	f.runs = nil
	code := f.run("claude-profile", "goto", "fix")
	want := `claude-profile: "fix" matches the generated titles of 2 sessions: give the session ID` + "\n" +
		"  " + sidFix + "  work  Fix the login bug\n" +
		"  " + sidAgain + "  work  Fix the login bug again\n"
	if code != exitUsage || f.errb.String() != want || len(selected()) != 0 {
		t.Errorf("ambiguous: exit %d, ran %v:\n got %q\nwant %q", code, selected(), f.errb.String(), want)
	}
	// The whole title still names one.
	f.runs = nil
	if code := f.run("claude-profile", "goto", "fix the login bug"); code != exitOK || !slices.Equal(selected(), []string{"select-window -t main:@3"}) {
		t.Errorf("exact: %d %v %s", code, selected(), f.errb)
	}
}

// The picker is sent each label's kind, and marks a generated title as
// sessions does.
func TestPickerMarksAGeneratedTitle(t *testing.T) {
	f, _ := titleWorld(t)
	screen := f.pickerScreen()
	for _, want := range []string{"~ Fix the login bug", "~ Write the docs", " past-one"} {
		if !strings.Contains(screen, want) {
			t.Errorf("no %q:\n%s", want, screen)
		}
	}
	if strings.Contains(screen, "~ past-one") || strings.Contains(screen, "~ running-one") {
		t.Errorf("a name is marked:\n%s", screen)
	}
}

// pickerScreen is what the picker draws, 160 columns wide, with profile
// work open and everything loaded.
func (f *fixture) pickerScreen() string {
	t := f.t
	t.Helper()
	w, err := load(f.d)
	if err != nil {
		t.Fatal(err)
	}
	m := tui.New(pickerRows(w), pickerProfiles(w), "profile:work")
	m.Update(tui.MsgResize{W: 160, H: 40})
	msgs := make(chan any, 4)
	done := make(chan struct{})
	defer close(done)
	fin := loadPicker(f.d, w, f.d.Env, "work", 0, msgs, done, make(chan struct{}))
	for fin != nil {
		select {
		case msg := <-msgs:
			m.Update(msg)
		case <-fin:
			fin = nil
		case <-time.After(20 * time.Second):
			t.Fatal("the load did not finish")
		}
	}
	for len(msgs) > 0 {
		m.Update(<-msgs)
	}
	return strings.Join(m.View(), "\n")
}

// pickerLabel is the generated title the picker draws that starts with
// start, as it is in the cell: without the mark and the cell's padding.
func (f *fixture) pickerLabel(start string) string {
	f.t.Helper()
	screen := f.pickerScreen()
	m := regexp.MustCompile(`~ (` + regexp.QuoteMeta(start) + `[^\x1b\n]*?) *(?:\x1b|\n|$)`).FindStringSubmatch(screen)
	if m == nil {
		f.t.Fatalf("the picker shows no title starting %q:\n%s", start, screen)
	}
	return m[1]
}

// What a list shows of a title is not always what the transcript holds:
// the text of sessions and the picker's cell each make it one line of
// plain text in their own way. What either shows names the session.
func TestATitleIsFoundAsEachListShowsIt(t *testing.T) {
	f, work := sessionWorld(t)
	src := filepath.Join(f.root, "src")
	// An escape and a zero-width space: sessions shows a space for each,
	// the picker a space for the escape and nothing to see for the other.
	f.generated(work, sidFix, filepath.Join(src, "fix"), "Fix\x1bthe\u200bbug", time.Hour)
	// An emoji with its variation selector, which the picker drops.
	f.generated(work, sidDocs, filepath.Join(src, "docs"), "Heart \u2764\ufe0f beat\nsecond line", 2*time.Hour)
	if got := f.listed(sidFix); got != "~ Fix the bug" {
		t.Fatalf("listed as %q", got)
	}
	if got := f.listed(sidDocs); got != "~ Heart \u2764\ufe0f beat second line" {
		t.Fatalf("listed as %q", got)
	}
	inPicker := f.pickerLabel("Fix")
	if inPicker != "Fix the\u200bbug" {
		t.Fatalf("the picker shows %q", inPicker)
	}
	heart := f.pickerLabel("Heart")
	if heart != "Heart \u2764 beat second line" {
		t.Fatalf("the picker shows %q", heart)
	}
	for arg, want := range map[string]string{
		"Fix the bug":                         sidFix, // as sessions prints it
		inPicker:                              sidFix, // copied from the picker's cell
		"fix thebug":                          sidFix, // read off the picker and typed
		"fix th":                              sidFix,
		"Heart \u2764\ufe0f beat second line": sidDocs,
		heart:                                 sidDocs,
		"heart \u2764 b":                      sidDocs,
	} {
		if got := f.resumes(arg); got != want {
			t.Errorf("resume %q started %q, want %s: %s", arg, got, want, f.errb)
		}
	}
	// sessions --json has the title as the transcript holds it: a tool
	// that passes that label on names the session too.
	if code := f.run("claude-profile", "sessions", "--state", "all", "--json"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	var out struct {
		Sessions []struct {
			ID    string `json:"session_id"`
			Label string
		}
	}
	if err := json.Unmarshal(f.out.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	raw := map[string]string{}
	for _, s := range out.Sessions {
		raw[s.ID] = s.Label
	}
	if raw[sidFix] != "Fix\x1bthe\u200bbug" {
		t.Fatalf("label in the JSON: %q", raw[sidFix])
	}
	for _, id := range []string{sidFix, sidDocs} {
		if got := f.resumes(raw[id]); got != id {
			t.Errorf("resume %q (the JSON's label) started %q, want %s: %s", raw[id], got, id, f.errb)
		}
	}
	// goto compares the same way.
	f.process(800, 1, "1", "bash")
	f.process(801, 800, "2", "claude-resume "+sidFix)
	f.runOut["tmux -S /sock list-panes"] += "%12:@11:5:800:main:fix\n"
	for _, arg := range []string{"Fix the bug", inPicker, "fix thebug", raw[sidFix]} {
		if got := f.selects(arg); !slices.Equal(got, []string{"main:@11"}) {
			t.Errorf("goto %q selected %v: %s", arg, got, f.errb)
		}
	}
}

// listed is the label sessions prints for the session: what a person sees
// and types.
func (f *fixture) listed(id string) string {
	f.t.Helper()
	if code := f.run("claude-profile", "sessions", "--state", "all", "--limit", "0"); code != exitOK {
		f.t.Fatalf("sessions: exit %d: %s", code, f.errb)
	}
	for _, line := range strings.Split(f.out.String(), "\n") {
		if i := strings.LastIndex(line, "  "); strings.Contains(line, id) && i >= 0 {
			return line[i+2:]
		}
	}
	f.t.Fatalf("session %s is not listed:\n%s", id, f.out)
	return ""
}

// resumes runs resume and says which session Claude was started with; ""
// when it was not started.
func (f *fixture) resumes(args ...string) string {
	f.t.Helper()
	f.execs, f.chdirs = nil, nil
	f.run("claude-profile", append([]string{"resume"}, args...)...)
	if len(f.execs) != 1 {
		return ""
	}
	argv := f.execs[0].argv
	if n := len(argv); n >= 2 && argv[n-2] == "--resume" {
		return argv[n-1]
	}
	return strings.Join(argv, " ")
}

// selects runs goto and says which tmux windows were selected.
func (f *fixture) selects(arg string) []string {
	f.t.Helper()
	f.runs = nil
	f.run("claude-profile", "goto", arg)
	var out []string
	for _, r := range f.runs {
		if r[0] == "tmux" && slices.Contains(r, "select-window") {
			out = append(out, r[len(r)-1])
		}
	}
	return out
}

// The list looks 8 MiB back for a title when the last 256 KiB name
// nothing: so do resume and goto.
func TestATitleFarBackIsFoundAsItIsListed(t *testing.T) {
	f, work := titleWorld(t)
	deep := "88888888-0000-4000-8000-000000000088"
	cwd := filepath.Join(f.root, "src", "deep")
	if err := os.MkdirAll(cwd, 0o755); err != nil {
		t.Fatal(err)
	}
	f.write(filepath.Join(work, "projects", sessions.Munge(cwd), deep+".jsonl"), fmt.Sprintf(`{"type":"user","cwd":%q}`, cwd)+"\n"+
		`{"type":"ai-title","aiTitle":"Deep title"}`+"\n"+`{"type":"user","message":"`+strings.Repeat("x", 300<<10)+`"}`+"\n", 0o644)
	if got := f.listed(deep); got != "~ Deep title" {
		t.Fatalf("listed as %q", got)
	}
	if got := f.resumes("Deep title"); got != deep {
		t.Errorf("resume started %q, want %s: %s", got, deep, f.errb)
	}
	// And goto, once it is suspended in a pane.
	f.process(800, 1, "1", "bash")
	f.process(801, 800, "2", "claude-resume "+deep)
	f.runOut["tmux -S /sock list-panes"] += "%12:@11:5:800:main:deep\n"
	if got := f.selects("deep ti"); !slices.Equal(got, []string{"main:@11"}) {
		t.Errorf("goto selected %v: %s", got, f.errb)
	}
}

// A name that was set wins over a title also when its session is running
// and has written no transcript yet: it is said to be running, and the
// session whose title starts with the name is not resumed in its place.
func TestANameOfARunningSessionWithoutATranscriptWinsOverATitle(t *testing.T) {
	f, work := sessionWorld(t)
	fresh := "99999999-0000-4000-8000-000000000099"
	f.generated(work, sidFix, filepath.Join(f.root, "src", "fix"), "Deploy fixes", time.Hour)
	f.process(700, 1, "7", "claude")
	f.write(filepath.Join(work, "sessions", "700.json"), `{"pid":700,"sessionId":"`+fresh+`","procStart":"7","status":"idle","name":"deploy"}`, 0o644)
	if got := f.listed(fresh); got != "deploy" {
		t.Fatalf("listed as %q", got)
	}
	got := f.resumes("deploy")
	if got != "" || !strings.Contains(f.errb.String(), "session "+fresh+" is already running (PID 700)") {
		t.Errorf("resume deploy started %q: %s", got, f.errb)
	}
	// The title is still found by what only it starts with.
	if got := f.resumes("deploy f"); got != sidFix {
		t.Errorf("resume %q started %q: %s", "deploy f", got, f.errb)
	}
}

// The registry file of a process that is gone names nothing in the list,
// and hides no title from resume and goto.
func TestAStaleRegistryNameHidesNoTitle(t *testing.T) {
	f, work := titleWorld(t)
	// No process 701.
	f.write(filepath.Join(work, "sessions", "701.json"), `{"pid":701,"sessionId":"`+sidDocs+`","procStart":"7","status":"idle","name":"old-name"}`, 0o644)
	if got := f.listed(sidDocs); got != "~ Write the docs" {
		t.Fatalf("listed as %q", got)
	}
	if got := f.resumes("write the docs"); got != sidDocs {
		t.Errorf("resume by the title started %q: %s", got, f.errb)
	}
	// The stale name is no name: what was typed is still tried as a title.
	f.write(filepath.Join(work, "sessions", "702.json"), `{"pid":702,"sessionId":"`+sidDocs+`","procStart":"7","status":"idle","name":"write"}`, 0o644)
	if got := f.resumes("write"); got != sidDocs {
		t.Errorf("resume by a title's start that is a stale name started %q: %s", got, f.errb)
	}
	// Suspended in a pane: goto finds it by the title too.
	f.process(800, 1, "1", "bash")
	f.process(801, 800, "2", "claude-resume "+sidDocs)
	f.runOut["tmux -S /sock list-panes"] += "%12:@11:5:800:main:docs\n"
	if got := f.selects("write the docs"); !slices.Equal(got, []string{"main:@11"}) {
		t.Errorf("goto selected %v: %s", got, f.errb)
	}
	// A running session's name in its registry does hide the title, as
	f.process(900, 1, "9", "claude")
	f.write(filepath.Join(work, "sessions", "900.json"), `{"pid":900,"sessionId":"`+sidFix+`","procStart":"9","status":"idle","name":"live-name"}`, 0o644)
	if got := f.listed(sidFix); got != "live-name" {
		t.Fatalf("listed as %q", got)
	}
	// in the list: its whole title is now only the start of another's.
	if got := f.resumes("Fix the login bug"); got != sidAgain {
		t.Errorf("a title behind a running session's name: started %q: %s", got, f.errb)
	}
}

// A transcript the list does not show (its name is no session ID) is not
// found by a title, and is not in the way of one that is shown.
func TestATitleOfATranscriptTheListDoesNotShowIsNotMatched(t *testing.T) {
	f, work := titleWorld(t)
	f.write(filepath.Join(work, "projects", "-src-docs", "agent-abc123.jsonl"), `{"type":"ai-title","aiTitle":"Write the docs helper"}`+"\n", 0o644)
	if code := f.run("claude-profile", "sessions", "--state", "all", "--limit", "0"); code != exitOK || strings.Contains(f.out.String(), "agent-abc123") || strings.Contains(f.out.String(), "docs helper") {
		t.Fatalf("exit %d, listed:\n%s%s", code, f.out, f.errb)
	}
	if got := f.resumes("write"); got != sidDocs {
		t.Errorf("resume write started %q, want %s: %s", got, sidDocs, f.errb)
	}
	if got := f.resumes("write the docs h"); got != "" || !strings.Contains(f.errb.String(), `no session "write the docs h" in any profile`) {
		t.Errorf("a transcript that is not listed was resumed: %q: %s", got, f.errb)
	}
}

// The mark is not part of a title, but a title copied from a list comes
// with it: it names the session too.
func TestATitleTypedWithItsMarkIsFound(t *testing.T) {
	f, work := titleWorld(t)
	tilde := "aaaaaaaa-0000-4000-8000-0000000000aa"
	f.generated(work, tilde, filepath.Join(f.root, "src", "tilde"), "~ Write the tests", time.Hour)
	if got := f.listed(tilde); got != "~ ~ Write the tests" {
		t.Fatalf("listed as %q", got)
	}
	for arg, want := range map[string]string{
		"~ Write the docs":    sidDocs,
		"~  write the d":      sidDocs,
		"~ Fix the login bug": sidFix, // exact, as without the mark
		// A title that starts with the mark, as it is shown without its
		// own mark and with it. What is typed is first taken as it is.
		"~ Write the tests":   tilde,
		"~ write":             tilde,
		"~ ~ Write the tests": tilde,
		"~ ~ write":           tilde,
	} {
		if got := f.resumes(arg); got != want {
			t.Errorf("resume %q started %q, want %s: %s", arg, got, want, f.errb)
		}
	}
	// Several, with the mark: refused as without it.
	if code := f.run("claude-profile", "resume", "~ fix"); code != exitUsage || !strings.Contains(f.errb.String(), `"~ fix" matches the generated titles of 2 sessions`) {
		t.Errorf("ambiguous with the mark: exit %d: %s", code, f.errb)
	}
	// The mark is before titles only: it is not taken off a name.
	if got := f.resumes("~ past-one"); got != "" {
		t.Errorf("a name with the mark started %q", got)
	}
	f.process(800, 1, "1", "bash")
	f.process(801, 800, "2", "claude-resume "+sidDocs)
	f.runOut["tmux -S /sock list-panes"] += "%12:@11:5:800:main:docs\n"
	if got := f.selects("~ Write the docs"); !slices.Equal(got, []string{"main:@11"}) {
		t.Errorf("goto selected %v: %s", got, f.errb)
	}
}

// goto asks for the titles of the running and suspended sessions only: a
// past session's transcript is not read for a title it cannot go to, nor
// that of a running session its registry names.
func TestGotoReadsTitlesOfActiveSessionsOnly(t *testing.T) {
	f, work := titleWorld(t)
	// sidFix runs without a name; sidDocs is suspended; sidAgain is past.
	f.process(700, 1, "7", "claude")
	f.write(filepath.Join(work, "sessions", "700.json"), `{"pid":700,"sessionId":"`+sidFix+`","procStart":"7","status":"idle"}`, 0o644)
	f.process(800, 1, "1", "bash")
	f.process(801, 800, "2", "claude-resume "+sidDocs)
	f.runOut["tmux -S /sock list-panes"] += "%12:@11:5:800:main:docs\n"
	w, err := load(f.d)
	if err != nil {
		t.Fatal(err)
	}
	active := activeUnnamed(sessions.Scan(w.profiles, f.d.ProcRoot, f.d.panes()))
	var got []string
	for key := range active {
		got = append(got, key[0]+" "+key[1])
	}
	slices.Sort(got)
	// sidRun runs under the name its registry gives it, and sidSusp is
	// suspended: its name is in its transcript, which is read to know.
	want := []string{"work " + sidFix, "work " + sidDocs, "work " + sidSusp}
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("sessions read for a title:\n got %v\nwant %v", got, want)
	}
}

// The usage of resume and goto says a generated title is taken.
func TestUsageOfResumeAndGotoNamesTheGeneratedTitle(t *testing.T) {
	f, _ := sessionWorld(t)
	if code := f.run("claude-profile", "resume"); code != exitUsage ||
		f.errb.String() != "claude-profile: usage: claude-profile resume [--window here|new] SESSION-UUID|SESSION-NAME|GENERATED-TITLE\n" {
		t.Errorf("resume: exit %d: %q", code, f.errb)
	}
	if code := f.run("claude-profile", "goto"); code != exitUsage ||
		f.errb.String() != "claude-profile: usage: claude-profile goto SESSION-UUID|SESSION-NAME|GENERATED-TITLE|PID\n" {
		t.Errorf("goto: exit %d: %q", code, f.errb)
	}
	if code := f.run("claude-profile", "goto", "--help"); code != exitOK ||
		f.out.String() != "usage: claude-profile goto SESSION-UUID|SESSION-NAME|GENERATED-TITLE|PID\n" {
		t.Errorf("goto --help: exit %d: %q", code, f.out)
	}
	if code := f.run("claude-profile", "help"); code != exitOK {
		t.Fatalf("help: exit %d: %s", code, f.errb)
	}
	for _, line := range strings.Split(f.out.String(), "\n") {
		if cmd := strings.Fields(line); len(cmd) > 0 && (cmd[0] == "resume" || cmd[0] == "goto") && !strings.Contains(line, "generated title") {
			t.Errorf("help: %q does not say a generated title is taken", line)
		}
	}
}

// The picker cuts a title that is wider than its cell, and ends it with
// "…": what it shows of the title still names the session.
func TestATitleCutByThePickerIsFound(t *testing.T) {
	f, work := titleWorld(t)
	long := "bbbbbbbb-0000-4000-8000-0000000000bb"
	title := "Rework " + strings.Repeat("every part of the importer and ", 8) + "then stop"
	f.generated(work, long, filepath.Join(f.root, "src", "long"), title, time.Hour)
	cut := f.pickerLabel("Rework")
	if !strings.HasSuffix(cut, "…") || len(cut) < len("Rework every part…") {
		t.Fatalf("the picker shows %q", cut)
	}
	for _, arg := range []string{cut, "~ " + cut, strings.TrimSuffix(cut, "…")} {
		if got := f.resumes(arg); got != long {
			t.Errorf("resume %q started %q, want %s: %s", arg, got, long, f.errb)
		}
	}
	// A title that itself ends so is found as it is, before the cut one.
	dots := "cccccccc-0000-4000-8000-0000000000cc"
	f.generated(work, dots, filepath.Join(f.root, "src", "dots"), "Rework…", 2*time.Hour)
	if got := f.resumes("rework…"); got != dots {
		t.Errorf("resume rework… started %q, want %s: %s", got, dots, f.errb)
	}
	// Without the "…" it is the start of both.
	if code := f.run("claude-profile", "resume", "rework"); code != exitUsage {
		t.Errorf("resume rework: exit %d: %s", code, f.errb)
	}
	f.process(800, 1, "1", "bash")
	f.process(801, 800, "2", "claude-resume "+long)
	f.runOut["tmux -S /sock list-panes"] += "%12:@11:5:800:main:long\n"
	if got := f.selects(cut); !slices.Equal(got, []string{"main:@11"}) {
		t.Errorf("goto selected %v: %s", got, f.errb)
	}
}
