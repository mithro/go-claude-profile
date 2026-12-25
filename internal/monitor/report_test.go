package monitor

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/mithro/go-claude-profile/internal/sessions"
	"github.com/mithro/go-claude-profile/internal/tmux"
)

// extraKeys are what a report's JSON has that monitor --json has not.
var extraSessionKeys = []string{"own_scope", "counted", "sharers", "inside", "inside_comm"}
var extraProfileKeys = []string{"reserved", "own"}

func reportFixture() Snapshot {
	pct := 12.5
	limit := int64(8 << 30)
	at := time.Date(2026, 12, 25, 6, 0, 0, 0, time.UTC)
	return Snapshot{TakenAt: at, Installed: "2.1.358",
		Profiles: []Slice{{Profile: "work", Account: "w@example.com", Unit: "claude-work.slice", Present: true, Sessions: 2, Suspended: 1, Reserved: false, Own: true,
			Usage: Usage{CPUPercent: &pct, MemoryBytes: 3 << 30}, Limits: Limits{MemoryMaxBytes: &limit}},
			{Profile: "default", Account: "d@example.com", Unit: "claude-default.slice", Reserved: true}},
		Sessions: []Session{
			{Session: sessions.Session{Profile: "work", ID: "a", State: sessions.Running, Label: "one", LabelKind: "set", Cwd: "/src", PID: 500, Status: "busy", Version: "2.1.358",
				StartedAt: at.Add(-time.Hour), StatusAt: at.Add(-time.Minute), Entrypoint: "cli", Tmux: &tmux.Pane{Socket: "/s", Session: "proj", WindowID: "@1", WindowIndex: "3", WindowName: "mon", PaneID: "%2"}},
				Account: "w@example.com", Scope: "run-1.scope", Limited: true, SharedWith: 1, Sharers: 0, OwnScope: true, UsageFrom: FromScope,
				Usage: Usage{CPUUsec: 5, CPUPercent: &pct, MemoryBytes: 1 << 30, MemoryPeakBytes: 2 << 30, Tasks: 12, Procs: 3}, Limits: Limits{MemoryMaxBytes: &limit},
				Model: "claude-fable-5-2", Tokens: Tokens{Output: 1500, Context: 90000}, Subagents: Subagents{Count: 2, Active: 1, Output: 10},
				RemoteControl: RemoteOn, Chrome: &SessionChrome{Name: "nested", Selected: true, Granted: []string{"nested"}}},
			{Session: sessions.Session{Profile: "work", ID: "b", State: sessions.Running, Status: "idle", PID: 501, Entrypoint: "sdk-cli"},
				Account: "w@example.com", Scope: "run-1.scope", Limited: true, SharedWith: 1, Sharers: 1, Counted: true, Inside: 77, InsideComm: "tmux: server",
				UsageFrom: FromProcesses, RemoteControl: RemoteOff},
		},
		Chromes: []Chrome{{Name: "nested", Account: "w@example.com", Dir: "/c", Running: true, PID: 9, UsageFrom: FromProcesses, Sessions: 1, Selected: 1}}}
}

// What a report carries comes back as it was: the rows are made from it
// on another machine.
func TestReportRoundTrip(t *testing.T) {
	snap := reportFixture()
	data, err := json.Marshal(Report{snap})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "\n") {
		t.Error("a report is not one line")
	}
	var back Report
	if err := json.Unmarshal(data, &back); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(back.Snapshot, snap) {
		t.Errorf("the report came back as\n%+v\nwant\n%+v", back.Snapshot, snap)
	}
	// And so the rows are the same rows.
	if got, want := Rows(back.Snapshot), Rows(snap); len(got) != len(want) {
		t.Errorf("%d rows from the report, %d from the reading", len(got), len(want))
	} else {
		v := View{Width: 200, Order: ColumnIDs()}
		for i := range got {
			if got[i].Text(v) != want[i].Text(v) {
				t.Errorf("row %d: %q, want %q", i, got[i].Text(v), want[i].Text(v))
			}
		}
	}
}

func decoded(t *testing.T, v any) map[string]any {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// A report is monitor --json's reading and seven keys more; monitor
// --json itself has none of them.
func TestReportHasWhatMonitorJSONHas(t *testing.T) {
	snap := reportFixture()
	plain, report := decoded(t, snap), decoded(t, Report{snap})
	for key, want := range plain {
		if key == "sessions" || key == "profiles" {
			continue
		}
		if !reflect.DeepEqual(report[key], want) {
			t.Errorf("%s is %v in the report, %v in monitor --json", key, report[key], want)
		}
	}
	for list, extra := range map[string][]string{"sessions": extraSessionKeys, "profiles": extraProfileKeys} {
		for i, p := range plain[list].([]any) {
			r := report[list].([]any)[i].(map[string]any)
			for key, want := range p.(map[string]any) {
				if !reflect.DeepEqual(r[key], want) {
					t.Errorf("%s[%d].%s is %v in the report, %v in monitor --json", list, i, key, r[key], want)
				}
			}
			for _, key := range extra {
				if _, ok := r[key]; !ok {
					t.Errorf("%s[%d] of the report has no %s", list, i, key)
				}
				if _, ok := p.(map[string]any)[key]; ok {
					t.Errorf("%s[%d] of monitor --json has %s", list, i, key)
				}
			}
		}
	}
	first := report["sessions"].([]any)[0].(map[string]any)
	second := report["sessions"].([]any)[1].(map[string]any)
	if first["own_scope"] != true || second["counted"] != true || second["sharers"] != float64(1) || second["inside"] != float64(77) || second["inside_comm"] != "tmux: server" {
		t.Errorf("the sessions' extra keys: %v, %v", first, second)
	}
	if p := report["profiles"].([]any); p[0].(map[string]any)["own"] != true || p[1].(map[string]any)["reserved"] != true {
		t.Errorf("the profiles' extra keys: %v", p)
	}
}

// A report from another version: what is not known is passed over, and
// what is not there is nothing.
func TestReportReadsOtherVersions(t *testing.T) {
	var r Report
	in := `{"taken_at":"2026-12-25T06:00:00Z","a_new_key":{"x":1},"profiles":null,"sessions":[{"session_id":"a","profile":"work","a_new_key":[1,2],"own_scope":true},{"session_id":"b"}]}`
	if err := json.Unmarshal([]byte(in), &r); err != nil {
		t.Fatal(err)
	}
	if len(r.Sessions) != 2 || r.Sessions[0].ID != "a" || !r.Sessions[0].OwnScope || r.Sessions[1].OwnScope || r.Sessions[1].Chrome != nil {
		t.Errorf("sessions: %+v", r.Sessions)
	}
	if r.Profiles == nil || r.Chromes == nil || len(r.Profiles) != 0 {
		t.Errorf("profiles %v and chromes %v are to be empty, not nil", r.Profiles, r.Chromes)
	}
	// The rows of it are made without a crash.
	if rows := Rows(r.Snapshot); len(rows) == 0 {
		t.Error("no rows at all")
	}
	for _, bad := range []string{`[]`, `{"sessions":{}}`, `{"sessions":[1]}`, `nonsense`} {
		if err := json.Unmarshal([]byte(bad), &Report{}); err == nil {
			t.Errorf("%s is read as a report", bad)
		}
	}
}
