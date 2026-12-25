package page

import (
	"bytes"
	"html"
	"strings"
	"testing"
	"time"

	"github.com/mithro/go-claude-profile/internal/monitor"
	"github.com/mithro/go-claude-profile/internal/sessions"
	"github.com/mithro/go-claude-profile/internal/tmux"
)

func session(id, status string) monitor.Session {
	return monitor.Session{Session: sessions.Session{Profile: "work", ID: id, Label: "s-" + id, Status: status, State: sessions.Running, PID: 100 + len(id),
		Version: "2.1.339", Tmux: &tmux.Pane{Session: "proj", WindowIndex: "1", WindowName: "sh"}}, Account: "w@example.com", RemoteControl: monitor.RemoteOff}
}

// fixture is a reading with a session of every kind the table marks.
func fixture() monitor.Snapshot {
	limit := int64(1 << 30)
	pct := 96.0
	busy := session("busy", "busy")
	busy.CPUPercent, busy.MemoryBytes, busy.Model = &pct, 300<<20, "claude-fable-5-2"
	busy.Tokens.Output, busy.Tokens.Context = 234000, 145000
	busy.Subagents.Count, busy.Subagents.Active = 3, 1
	busy.RemoteControl = monitor.RemoteOn
	busy.Chrome = &monitor.SessionChrome{Name: "nested", Selected: true, Granted: []string{"nested"}}
	waiting := session("waiting", "waiting")
	waiting.RemoteControl = monitor.RemoteFailed
	waiting.Chrome = &monitor.SessionChrome{Name: "nested", Granted: []string{"nested"}}
	alert := session("alert", "idle")
	alert.MemoryBytes, alert.Limits.MemoryMaxBytes = 990<<20, &limit
	old := session("old", "idle")
	old.Outdated = true
	gone := session("gone", "idle")
	gone.Outdated, gone.BinaryDeleted = true, true
	held := session("held", "")
	held.State, held.PID = sessions.Suspended, 0
	return monitor.Snapshot{TakenAt: time.Date(2026, 12, 25, 16, 49, 5, 0, time.UTC), Installed: "2.1.346",
		Profiles: []monitor.Slice{{Profile: "work", Account: "w@example.com", Present: true, Sessions: 5, Suspended: 1, Own: true},
			{Profile: "default", Account: "d@example.com", Present: true, Reserved: true}},
		Sessions: []monitor.Session{busy, waiting, alert, old, gone, held},
		Chromes: []monitor.Chrome{{Name: "nested", Account: "w@example.com", Running: true, Sessions: 2, Selected: 1},
			{Name: "stopped", Account: "w@example.com", Sessions: 1}}}
}

func pageOf(snap monitor.Snapshot) Page {
	n, _ := snap.OldVersions()
	return Page{Rows: monitor.Rows(snap), Order: monitor.ColumnIDs(), Title: snap.Title(), Totals: snap.Totals(), Installed: snap.Installed,
		Outdated: n, Note: snap.RestartNote(), TakenAt: snap.TakenAt, Colours: map[string]Colour{"w@example.com": {Light: "#d75f00", Dark: "#FFAF5F"}}, Full: true}
}

func render(t *testing.T, p Page) string {
	t.Helper()
	var b bytes.Buffer
	if err := Render(&b, p); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// trs are the table's body rows, each as its HTML.
func trs(t *testing.T, out string) []string {
	t.Helper()
	_, body, ok := strings.Cut(out, "<tbody>")
	if !ok {
		t.Fatalf("no <tbody> in:\n%s", out)
	}
	body, _, _ = strings.Cut(body, "</tbody>")
	return strings.Split(body, "<tr")[1:]
}

// Every row of the terminal's table is a row of the page's, in the same
// order, and a cell says what the terminal's says, with nothing cut.
func TestPageHasEveryRow(t *testing.T) {
	p := pageOf(fixture())
	p.Order = []string{"state", "mem", "version", "rc", "chrome", "model"}
	out := render(t, p)
	rows := trs(t, out)
	var shown []monitor.Row
	for _, r := range p.Rows {
		if r.Kind != "blank" {
			shown = append(shown, r)
		}
	}
	if len(rows) != len(shown) {
		t.Fatalf("%d rows in the page, %d in the table", len(rows), len(shown))
	}
	sessionsSeen := 0
	for i, r := range shown {
		if !strings.Contains(rows[i], `class="`+r.Kind) {
			t.Errorf("row %d is not of class %s: %s", i, r.Kind, rows[i])
		}
		if !strings.Contains(rows[i], html.EscapeString(r.Name)) {
			t.Errorf("row %d has not its name %q: %s", i, r.Name, rows[i])
		}
		for _, id := range p.Order {
			if text, _ := r.Cell(id); strings.TrimSpace(text) != "" && !strings.Contains(rows[i], ">"+html.EscapeString(strings.TrimSpace(text))+"<") {
				t.Errorf("row %d (%s) has not %s %q: %s", i, r.Name, id, text, rows[i])
			}
		}
		if r.Kind == "session" {
			sessionsSeen++
			if mark, _ := r.MarkCell(); !strings.Contains(rows[i], html.EscapeString(mark)) || !strings.Contains(rows[i], html.EscapeString(r.Where)) {
				t.Errorf("row %d has not its mark %q and where %q: %s", i, mark, r.Where, rows[i])
			}
		}
	}
	if sessionsSeen != 6 {
		t.Errorf("%d session rows, want 6", sessionsSeen)
	}
	head, _, _ := strings.Cut(out, "<tbody>")
	for _, id := range monitor.ColumnIDs() {
		c, _ := monitor.ColumnByID(id)
		has := strings.Contains(head, ">"+c.Head+"<")
		want := false
		for _, o := range p.Order {
			want = want || o == id
		}
		if has != want {
			t.Errorf("the heading %s is there: %v, want %v", c.Head, has, want)
		}
		if want && !strings.Contains(head, html.EscapeString(c.About)) {
			t.Errorf("the heading %s does not say what it is", c.Head)
		}
	}
	for _, want := range []string{"WHERE", "NAME", "2.1.346", "5 running", "1 busy", "1 waiting", "1 suspended", "2 outdated", "2026-12-25T16:49:05Z", html.EscapeString(p.Note)} {
		if !strings.Contains(out, want) {
			t.Errorf("the page has not %q", want)
		}
	}
	if strings.Contains(out, "reading transcripts") {
		t.Error("a full reading says it is still reading transcripts")
	}
	p.Full = false
	if !strings.Contains(render(t, p), "reading transcripts") {
		t.Error("a reading without transcripts does not say so")
	}
}

// What was typed as a session's name, its window or the title is text in
// the page, never markup.
func TestPageEscapes(t *testing.T) {
	snap := fixture()
	snap.Sessions[0].Label = `<script>alert(1)</script>`
	snap.Sessions[1].Label = `a "quoted" & <b>bold</b> 'name'`
	snap.Sessions[0].Tmux = &tmux.Pane{Session: "<i>proj</i>", WindowIndex: "1", WindowName: "<img src=x>"}
	p := pageOf(snap)
	p.Title = `x</title><script>alert(2)</script>`
	p.Note = `<u>note</u>`
	out := render(t, p)
	for _, bad := range []string{"<script>alert", "<b>bold", "<i>proj", "<img", "<u>note", `"quoted"`} {
		if strings.Contains(out, bad) {
			t.Errorf("the page has %q unescaped", bad)
		}
	}
	if !strings.Contains(out, "&lt;script&gt;alert(1)") {
		t.Error("the name is not there escaped")
	}
}

// Nothing in the page is fetched from anywhere else.
func TestPageSelfContained(t *testing.T) {
	for _, served := range []bool{false, true} {
		p := pageOf(fixture())
		p.Served, p.Period = served, 5*time.Second
		out := render(t, p)
		for _, bad := range []string{"http://", "https://", `"//`, "url(", "@import", "<link", "<img", "<iframe"} {
			if strings.Contains(out, bad) {
				t.Errorf("served %v: the page has %q", served, bad)
			}
		}
		if got := strings.Contains(out, `fetch("table"`); got != served {
			t.Errorf("served %v: the page fetches its table: %v", served, got)
		}
		if got := strings.Contains(out, "<noscript>"); got != served {
			t.Errorf("served %v: a refresh without script: %v", served, got)
		}
	}
}

// Every code the rows are coloured with has a class: one that had none
// would be drawn plain, and nobody would notice.
func TestEveryCodeHasAClass(t *testing.T) {
	seen := map[string]bool{}
	for _, r := range monitor.Rows(fixture()) {
		_, code := r.MarkCell()
		seen[code] = true
		for _, id := range monitor.ColumnIDs() {
			_, code := r.Cell(id)
			seen[code] = true
		}
	}
	if len(seen) < 5 {
		t.Fatalf("the fixture has only the codes %v", seen)
	}
	for code := range seen {
		if _, ok := Class(code); !ok {
			t.Errorf("the code %q has no class", code)
		}
	}
	if class, ok := Class("31;1"); class != "red bold" || !ok {
		t.Errorf("31;1 is %q, %v", class, ok)
	}
	if class, ok := Class("38;5;99"); class != "" || ok {
		t.Errorf("an unknown code is %q, %v", class, ok)
	}
}

// The part the served page fetches again is, byte for byte, that part of
// the whole page.
func TestTableIsPartOfPage(t *testing.T) {
	p := pageOf(fixture())
	p.Served, p.Period = true, 5*time.Second
	var part bytes.Buffer
	if err := RenderTable(&part, p); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(part.String(), `<div id="reading"`) || !strings.Contains(part.String(), "</table>") {
		t.Fatalf("the part is not the reading:\n%.300s", part.String())
	}
	if !strings.Contains(render(t, p), part.String()) {
		t.Error("the page does not hold the part as it is fetched")
	}
}

// The server's own time is beside the reading's, for the served page to
// work the reading's age out from one clock; a page that is given none
// has none. The part that is fetched has it as the whole page does.
func TestReadingHasTheServersNow(t *testing.T) {
	p := pageOf(fixture())
	if out := render(t, p); strings.Contains(out, "data-now=") {
		t.Errorf("a page given no time of its own has one:\n%.300s", out)
	}
	p.Served, p.Period = true, 5*time.Second
	p.Now = p.TakenAt.Add(7 * time.Second)
	want := `<div id="reading" data-taken="2026-12-25T16:49:05Z" data-now="2026-12-25T16:49:12Z" `
	var part bytes.Buffer
	if err := RenderTable(&part, p); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(part.String(), want) {
		t.Errorf("the part starts %.120q, want %q", part.String(), want)
	}
	if out := render(t, p); !strings.Contains(out, part.String()) {
		t.Error("the page does not hold the part as it is fetched")
	}
	p.Now = time.Time{}
	part.Reset()
	if err := RenderTable(&part, p); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(part.String(), "data-now=") {
		t.Errorf("a part given no time of its own has one: %.200s", part.String())
	}
}

// A reading with no session is a page all the same, and says so.
func TestPageEmpty(t *testing.T) {
	snap := monitor.Snapshot{TakenAt: time.Unix(1, 0)}
	out := render(t, pageOf(snap))
	if !strings.Contains(out, "No session is running or suspended.") || !strings.Contains(out, "0 running") {
		t.Errorf("an empty reading's page:\n%s", out)
	}
	if err := Render(&bytes.Buffer{}, Page{}); err != nil {
		t.Errorf("a page of nothing: %v", err)
	}
}

// An account's heading has the account's colour, and only when it is a
// colour: what is not is left out, not put into a style.
func TestAccountColour(t *testing.T) {
	p := pageOf(fixture())
	if out := render(t, p); !strings.Contains(out, `style="--light:#d75f00;--dark:#ffaf5f"`) {
		t.Error("the account's heading has not its colours")
	}
	for _, bad := range []string{"red;background:url(x)", "#12345", "#d75f00;x", ""} {
		p.Colours = map[string]Colour{"w@example.com": {Light: "#d75f00", Dark: bad}}
		out := render(t, p)
		if strings.Contains(out, "--light:#") {
			t.Errorf("the colour %q is in a style", bad)
		}
		if bad != "" && strings.Contains(out, bad) {
			t.Errorf("the colour %q is in the page", bad)
		}
	}
}

// A machine's heading, in global-monitor's rows, is a row of its own
// class across the whole table, and its rows follow it.
func TestPageMachineRows(t *testing.T) {
	snap := fixture()
	ms := []monitor.Machine{{Name: "here", State: monitor.MachineLocal, Snap: &snap, Full: true}, {Name: "big", State: monitor.MachineConnecting}}
	p := pageOf(snap)
	p.Rows, p.Title = monitor.MachineRows(ms), monitor.MachinesTitle(ms)
	out := render(t, p)
	rows := trs(t, out)
	var machines []string
	for _, r := range rows {
		if strings.Contains(r, `class="machine`) {
			machines = append(machines, r)
			if !strings.Contains(r, `colspan="13"`) {
				t.Errorf("a machine's heading does not span the table: %s", r)
			}
		}
	}
	if len(machines) != 2 || !strings.Contains(machines[0], "here  (5 running") || !strings.Contains(machines[1], "big  (connecting…)") {
		t.Errorf("the machines' headings: %q", machines)
	}
	if !strings.Contains(rows[len(rows)-1], "big") || !strings.Contains(out, "s-busy") {
		t.Error("the machines' rows are not in their order")
	}
	if !strings.Contains(out, "<title>claude global-monitor: 2 machines, 1 answering") {
		t.Error("the title is not the machines'")
	}
}
