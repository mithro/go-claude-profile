package sessions

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

// exe makes /proc/<pid>/exe a link to target, as the kernel shows it: a
// deleted file's name ends in " (deleted)", and the link dangles.
func (w *world) exe(pid int, target string) {
	w.t.Helper()
	link := filepath.Join(w.proc, strconv.Itoa(pid), "exe")
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		w.t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		w.t.Fatal(err)
	}
}

func TestVersionOf(t *testing.T) {
	for path, want := range map[string]string{
		"/home/u/.local/share/claude/versions/2.1.339":           "2.1.339",
		"/home/u/.local/share/claude/versions/2.1.309 (deleted)": "2.1.309",
		"/usr/bin/node":                    "",
		"/opt/versions/notes":              "",
		"/home/u/.local/bin/claude":        "",
		"":                                 "",
		"/x/versions/2.1.339-beta.1":       "2.1.339-beta.1",
		"/x/versions/.2.1.339.partial.tmp": "",
	} {
		if got := VersionOf(path); got != want {
			t.Errorf("VersionOf(%q) = %q, want %q", path, got, want)
		}
	}
}

func TestLiveReadsTheBinaryItRuns(t *testing.T) {
	w := newWorld(t, "one")
	versions := filepath.Join(w.root, "home", ".local", "share", "claude", "versions")
	// Running the version installed: the registry's word is replaced by
	// the file's, which is what runs.
	w.process(300, 1, "9", "claude")
	w.exe(300, filepath.Join(versions, "2.1.339"))
	w.registry("one", 300, `{"pid":300,"sessionId":"`+idA+`","procStart":"9","version":"2.1.338"}`)
	// Running a version whose directory an update removed.
	w.process(301, 1, "9", "claude")
	w.exe(301, filepath.Join(versions, "2.1.309")+" (deleted)")
	w.registry("one", 301, `{"pid":301,"sessionId":"`+idB+`","procStart":"9","version":"2.1.309"}`)
	// Run through node (an npm install) that an upgrade of node has
	// since replaced: the registry's version stays, and a deleted file
	// that is not Claude Code's is no deleted Claude Code.
	w.process(302, 1, "9", "node")
	w.exe(302, "/usr/bin/node (deleted)")
	w.registry("one", 302, `{"pid":302,"sessionId":"`+idC+`","procStart":"9","version":"2.1.330"}`)
	// No exe to read (another user's process, or a kernel that hides it).
	w.process(303, 1, "9", "claude")
	w.registry("one", 303, `{"pid":303,"sessionId":"`+idD+`","procStart":"9","version":"2.1.339"}`)

	by := map[string]Session{}
	for _, s := range Live(w.profiles, w.proc, nil) {
		by[s.ID] = s
	}
	for id, want := range map[string]struct {
		version            string
		deleted, oldVsLive bool
	}{
		idA: {"2.1.339", false, false},
		idB: {"2.1.309", true, true},
		idC: {"2.1.330", false, true},
		idD: {"2.1.339", false, false},
	} {
		s := by[id]
		if s.Version != want.version || s.BinaryDeleted != want.deleted || s.OnOldVersion("2.1.339") != want.oldVsLive {
			t.Errorf("%s: version %q deleted %v old %v, want %+v", id, s.Version, s.BinaryDeleted, s.OnOldVersion("2.1.339"), want)
		}
	}
	// The installed version unknown: only a deleted binary is known to be old.
	if !by[idB].OnOldVersion("") || by[idC].OnOldVersion("") {
		t.Errorf("with no installed version: deleted %v, other %v", by[idB].OnOldVersion(""), by[idC].OnOldVersion(""))
	}
	if c := (Snapshot{Live: Live(w.profiles, w.proc, nil)}).Count("one", "2.1.339"); c.Outdated != 2 || c.Deleted != 1 {
		t.Errorf("counts: %+v", c)
	}
	// A past or suspended session is on no version.
	if (Session{State: Suspended, BinaryDeleted: true, Version: "1"}).OnOldVersion("2") {
		t.Error("a suspended session counted as on an old version")
	}
}
