package tui

import (
	"regexp"
	"strings"
	"testing"

	"github.com/mithro/go-claude-profile/internal/sessions"
)

// The title says how many sessions run an old Claude Code and that
// /restart in one brings it up to date; the count arriving moves nothing.
func TestMonitorTitleCountsOldVersions(t *testing.T) {
	m := NewMonitor()
	m.Update(MsgResize{160, 10})
	m.Update(MsgMonitor{Snap: monitorSnap(3), Full: true})
	before := stripSGR(m.View()[0])
	if strings.Contains(before, "outdated") {
		t.Errorf("no session is outdated: %q", before)
	}
	snap := monitorSnap(3)
	snap.Sessions[0].Outdated = true
	snap.Sessions[1].Outdated, snap.Sessions[1].BinaryDeleted = true, true
	m.Update(MsgMonitor{Snap: snap, Full: true})
	after := stripSGR(m.View()[0])
	if !strings.Contains(after, "2 outdated: /restart") {
		t.Errorf("the title: %q", after)
	}
	// Everything else stays where it was.
	i := strings.Index(after, "2 outdated")
	if len([]rune(before)) != len([]rune(after)) || strings.TrimSpace(before[i:]) != strings.TrimSpace(after[i+len("  2 outdated: /restart   "):]) {
		t.Errorf("the title moved:\n%q\n%q", before, after)
	}
	// Where it does not fit, it goes first, and the rest stays as it was.
	m.Update(MsgResize{110, 10})
	m.Update(MsgMonitor{Snap: monitorSnap(3), Full: true})
	before = stripSGR(m.View()[0])
	m.Update(MsgMonitor{Snap: snap, Full: true})
	if after := stripSGR(m.View()[0]); after != before {
		t.Errorf("narrow, the title changed:\n%q\n%q", before, after)
	}
}

// The picker marks a session whose Claude Code's file was deleted in the
// outdated mark's place, and counts it as outdated beside its profile.
func TestPickerMarksADeletedVersion(t *testing.T) {
	m := testModel("")
	list := defaultList()
	list[0].Version, list[0].BinaryDeleted = "2.1.309", true
	snap := sessions.Snapshot{Live: []sessions.Session{list[0], list[1]}, Suspended: []sessions.Session{list[2]}}
	m.Update(MsgSnapshot{snap})
	m.Update(MsgInstalled{""}) // even when the installed version is unknown
	m.Update(MsgSessions{"default", list})
	s := screen(m)
	if !regexp.MustCompile(symBusy + ` busy\s+1m 7\s+2\.1\.309\s+` + symDeleted + ` `).MatchString(s) {
		t.Errorf("the deleted version's mark:\n%s", s)
	}
	if !regexp.MustCompile(`1 default\s+` + symBusy + `2\s+` + symSuspended + `1\s+` + symOutdated + `1`).MatchString(s) {
		t.Errorf("left pane counts:\n%s", s)
	}
	m.Update(MsgResize{120, 60})
	press(m, '?')
	if !strings.Contains(screen(m), symDeleted) || !strings.Contains(screen(m), "/restart") {
		t.Errorf("help:\n%s", screen(m))
	}
}

// Before the installed version is known, a profile's count already has its
// sessions on a deleted file, as their rows do.
func TestPickerCountsDeletedBeforeTheInstalledVersion(t *testing.T) {
	m := testModel("")
	list := defaultList()
	list[0].Version, list[0].BinaryDeleted = "2.1.309", true
	m.Update(MsgSnapshot{sessions.Snapshot{Live: []sessions.Session{list[0], list[1]}, Suspended: []sessions.Session{list[2]}}})
	m.Update(MsgSessions{"default", list})
	if s := screen(m); !regexp.MustCompile(`1 default\s+` + symBusy + `2\s+` + symSuspended + `1\s+` + symOutdated + `1`).MatchString(s) {
		t.Errorf("left pane counts:\n%s", s)
	}
}
