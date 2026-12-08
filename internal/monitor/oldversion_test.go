package monitor

import (
	"strings"
	"testing"
)

func TestDeletedVersionIsMarked(t *testing.T) {
	snap := tableSnap()
	for i := range snap.Sessions {
		if snap.Sessions[i].ID == sidB {
			snap.Sessions[i].Version, snap.Sessions[i].BinaryDeleted = "2.1.309", true
		}
	}
	rows := Rows(snap)
	all := View{Width: 400, Order: ColumnIDs(), Where: WhereWidth(rows)}
	found := false
	for _, r := range rows {
		if !strings.Contains(r.Text(all), sidB) {
			continue
		}
		found = true
		codes := map[string]string{}
		for _, seg := range r.Line(all) {
			codes[strings.TrimSpace(seg.Text)] = seg.Code
		}
		// More strongly than an older version: bold red, and its own mark.
		if codes["2.1.309!"] != "31;1" {
			t.Errorf("the version cell: %v", codes)
		}
	}
	if !found {
		t.Fatal("no row for the session")
	}
	if o, d := snap.OldVersions(); o != 1 || d != 1 {
		t.Errorf("OldVersions: %d outdated, %d deleted", o, d)
	}
	if o, d := tableSnap().OldVersions(); o != 1 || d != 0 {
		t.Errorf("OldVersions of the table: %d outdated, %d deleted", o, d)
	}
	snap.Installed = "2.1.339"
	if n := snap.RestartNote(); n != "1 session runs an old Claude Code (1 deleted): type /restart in it to start it again on 2.1.339, keeping the conversation" {
		t.Errorf("RestartNote: %q", n)
	}
	if n := (Snapshot{}).RestartNote(); n != "" {
		t.Errorf("RestartNote with none: %q", n)
	}
}
