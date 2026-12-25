package configs

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

// profileWith makes a profile directory of home holding .claude.json with
// text in it, readable by its owner only as Claude Code leaves it.
func profileWith(t *testing.T, home, text string) Dir {
	t.Helper()
	dir := filepath.Join(home, ".claude-work")
	d := Dir{Path: dir, GlobalJSON: filepath.Join(dir, ".claude.json")}
	write(t, d.GlobalJSON, text)
	if err := os.Chmod(d.GlobalJSON, 0o600); err != nil {
		t.Fatal(err)
	}
	return d
}

// aboutGlobal is what Diff says of the first run and of trust.
func aboutGlobal(t *testing.T, e *Expected, dir Dir) []string {
	t.Helper()
	diffs, err := Diff(e, dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, d := range diffs {
		if d.Kind == KindFirstRun || d.Kind == KindTrust {
			mark := ""
			if d.Mismatch() {
				mark = "✗ "
			}
			out = append(out, mark+d.Name()+": "+d.What)
		}
	}
	return out
}

func resolveIn(t *testing.T, home, config, name string) *Expected {
	t.Helper()
	return resolve(t, loadConfig(t, home, config), home, "work", name)
}

// The mark follows ~/.claude, whatever the config is: the person
// has seen the screens or has not.
func TestFirstRunFollowsTheDefaultProfile(t *testing.T) {
	for text, want := range map[string]bool{
		`{"hasCompletedOnboarding": true}`:   true,
		`{"hasCompletedOnboarding": false}`:  false,
		`{"hasCompletedOnboarding": "true"}`: false,
		`{}`:                                 false,
		"":                                   false, // no file
	} {
		home := newHome(t)
		mkdir(t, filepath.Join(home, ".claude"))
		if text != "" {
			write(t, filepath.Join(home, ".claude.json"), text)
		}
		dir := profileWith(t, home, `{"oauthAccount": {}}`)
		for _, name := range []string{"clean", "own"} {
			e := resolveIn(t, home, `{"configs": {"own": {}}}`, name)
			got := aboutGlobal(t, e, dir)
			if e.FirstRunDone != want || (len(got) == 1) != want {
				t.Errorf("%s from %q: %v, %q", name, text, e.FirstRunDone, got)
			}
			if want && !strings.HasPrefix(got[0], "✗ .claude.json hasCompletedOnboarding: missing") {
				t.Errorf("%q", got)
			}
		}
	}
}

// A ~/.claude.json that cannot be read says nothing of the first run, and
// does not stop anything: nothing else is taken from it.
func TestFirstRunWithABrokenDefaultFile(t *testing.T) {
	home := newHome(t)
	write(t, filepath.Join(home, ".claude.json"), `[1]`)
	if e := resolveIn(t, home, `{}`, "clean"); e.FirstRunDone || !hasNote(e, "first run") {
		t.Errorf("%v %q", e.FirstRunDone, e.Notes)
	}
}

// Each folder is looked up under the path Claude Code looks it up by: the
// one with its links followed. Whether it is there makes no difference:
// what is there of the path is followed, and the rest is kept.
func TestTrustedFoldersAreResolved(t *testing.T) {
	home := newHome(t)
	mkdir(t, filepath.Join(home, "real", "code"))
	symlink(t, "real", filepath.Join(home, "link"))
	symlink(t, filepath.Join(home, "link", "later"), filepath.Join(home, "dangling"))
	symlink(t, "../link/code", filepath.Join(home, "real", "up"))
	write(t, filepath.Join(home, "file"), "x")
	for folder, want := range map[string]string{
		"~/real/code":       "real/code",
		"~/link/code":       "real/code",
		"~/real/up":         "real/code",
		"~/link/gone/deep":  "real/gone/deep",
		"~/gone/deep":       "gone/deep",
		"~/dangling":        "real/later",
		"~/dangling/deeper": "real/later/deeper",
		"~/file":            "file",
		"~/file/in":         "file/in",
	} {
		want = filepath.Join(home, want)
		e := resolveIn(t, home, `{"configs": {"w": {"trusted_folders": ["`+folder+`", "`+want+`"]}}}`, "w")
		if !slices.Equal(e.Trusted, []string{want}) || len(e.Notes) > 0 {
			t.Errorf("%s: %q %q, want %s", folder, e.Trusted, e.Notes, want)
		}
		dir := profileWith(t, home, `{"projects": {"`+want+`": {"hasTrustDialogAccepted": false}}}`)
		if got := aboutGlobal(t, e, dir); !slices.Equal(got, []string{"✗ trusted folder " + want + ": missing (Claude Code asks there before it uses the folder)"}) {
			t.Errorf("%s: %q", folder, got)
		}
		if _, err := ApplyGlobal(e, dir, false); err != nil {
			t.Errorf("%s: %v", folder, err)
		}
		if got := aboutGlobal(t, e, dir); len(got) > 0 {
			t.Errorf("%s after apply: %q", folder, got)
		}
	}
}

// A path that cannot be followed may lead anywhere: it is refused.
func TestTrustedFolderThatCannotBeFollowed(t *testing.T) {
	home := newHome(t)
	symlink(t, "b", filepath.Join(home, "a"))
	symlink(t, "a", filepath.Join(home, "b"))
	cfg := loadConfig(t, home, `{"configs": {"w": {"trusted_folders": ["~/a/x"]}}}`)
	if _, err := Resolve(cfg, home, "work", "w"); err == nil || !strings.Contains(err.Error(), "trusted_folders: "+home+"/a/x") {
		t.Errorf("%v", err)
	}
}

// The folder a program is run in is trusted by an entry for it or for any
// above it, in the profile's file or still to be put there by the config.
func TestTrustedAbove(t *testing.T) {
	home := newHome(t)
	mkdir(t, filepath.Join(home, "big", "tmp"))
	symlink(t, "big/tmp", filepath.Join(home, "tmp"))
	big, tmp := filepath.Join(home, "big"), filepath.Join(home, "big", "tmp")
	entry := func(folder, value string) string {
		return `{"projects": {"` + folder + `": {"hasTrustDialogAccepted": ` + value + `}}}`
	}
	for _, tc := range []struct {
		file   string
		config []string
		want   string
	}{
		{`{}`, nil, ""}, {"", nil, ""},
		{entry(tmp, "true"), nil, tmp},
		{entry(big, "true"), nil, big},
		{entry("/", "true"), nil, "/"},
		{entry(big, "false"), nil, ""},
		{entry(home+"/bi", "true"), nil, ""},
		{entry(tmp+"/below", "true"), nil, ""},
		{`{}`, []string{big}, big},
	} {
		dir := profileWith(t, home, tc.file)
		if tc.file == "" {
			remove(t, dir.GlobalJSON)
		}
		got, err := TrustedAbove(&Expected{Trusted: tc.config}, dir, filepath.Join(home, "tmp"))
		if err != nil || got != tc.want {
			t.Errorf("%s %q: %q %v, want %q", tc.file, tc.config, got, err, tc.want)
		}
	}
	if _, err := TrustedAbove(&Expected{}, profileWith(t, home, `[`), tmp); err == nil {
		t.Error("a file that cannot be read is taken for one with no trust")
	}
}

// A link to the home folder, or to one that holds it, is as bad as naming
// it, and so is the home folder under its other name.
func TestTrustedFolderThatLeadsToTheHomeFolder(t *testing.T) {
	real := newHome(t)
	home := filepath.Join(real, "people", "me")
	mkdir(t, home)
	alias := filepath.Join(real, "alias")
	symlink(t, home, alias)
	symlink(t, home, filepath.Join(home, "self"))
	symlink(t, "/", filepath.Join(home, "top"))
	symlink(t, filepath.Dir(home), filepath.Join(home, "up"))
	symlink(t, "gone/../..", filepath.Join(home, "roundabout"))
	for _, tc := range []struct{ home, folder string }{
		{home, "~/self"}, {home, "~/top"}, {home, "~/up"}, {home, "~/roundabout"}, {home, alias}, {alias, home}, {alias, filepath.Dir(home)},
	} {
		cfg := loadConfig(t, tc.home, `{"configs": {"w": {"trusted_folders": ["`+tc.folder+`"]}}}`)
		if _, err := Resolve(cfg, tc.home, "work", "w"); err == nil || !strings.Contains(err.Error(), "home folder") {
			t.Errorf("home %s, %s: %v", tc.home, tc.folder, err)
		}
	}
}

// A config with no list gives no trust, and trust the profile has beyond
// the list is never reported, for an exact config either.
func TestOtherTrustIsNotReported(t *testing.T) {
	home := newHome(t)
	mkdir(t, filepath.Join(home, "a"))
	dir := profileWith(t, home, `{"projects": {"/other": {"hasTrustDialogAccepted": true}, "`+home+`/a": {"hasTrustDialogAccepted": true}}}`)
	for _, list := range []string{"", `, "trusted_folders": []`, `, "trusted_folders": ["~/a"]`} {
		e := resolveIn(t, home, `{"configs": {"w": {"exact": true`+list+`}}}`, "w")
		if got := aboutGlobal(t, e, dir); len(got) > 0 {
			t.Errorf("%s: %q", list, got)
		}
		if changes, err := ApplyGlobal(e, dir, false); err != nil || len(changes) > 0 {
			t.Errorf("%s: %v %v", list, changes, err)
		}
	}
}

const realistic = `{
  "numStartups": 12345678901234567890123,
  "cost": 1.0,
  "tiny": 1e-400,
  "text": "a<b>&é😀é",
  "oauthAccount": {
    "emailAddress": "w@example.com"
  },
  "projects": {
    "/srv/one": {
      "allowedTools": [],
      "hasTrustDialogAccepted": false,
      "lastCost": 0.10
    },
    "/srv/other": {
      "hasTrustDialogAccepted": true
    }
  },
  "unknownKey": [1, {"x": null}]
}
`

// Only what is asked for changes: every other byte of the file stays, and
// so does its mode.
func TestApplyGlobalKeepsTheRestOfTheFile(t *testing.T) {
	home := newHome(t)
	dir := profileWith(t, home, realistic)
	e := &Expected{FirstRunDone: true, Trusted: []string{"/srv/one", `/srv/q"<é`}}
	planned, err := ApplyGlobal(e, dir, true)
	if err != nil || len(planned) != 3 || read(t, dir.GlobalJSON) != realistic {
		t.Fatalf("dry run: %v %v", planned, err)
	}
	changes, err := ApplyGlobal(e, dir, false)
	if err != nil || len(changes) != 3 {
		t.Fatalf("%v %v", changes, err)
	}
	want := strings.Replace(realistic, `"hasTrustDialogAccepted": false`, `"hasTrustDialogAccepted": true`, 1)
	want = strings.Replace(want, "\"hasTrustDialogAccepted\": true\n    }\n  },", "\"hasTrustDialogAccepted\": true\n    },\n    \"/srv/q\\\"<é\": {\"hasTrustDialogAccepted\": true}\n  },", 1)
	want = strings.Replace(want, "[1, {\"x\": null}]", "[1, {\"x\": null}],\n  \"hasCompletedOnboarding\": true", 1)
	if got := read(t, dir.GlobalJSON); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
	if fi, err := os.Stat(dir.GlobalJSON); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("mode: %v %v", fi.Mode(), err)
	}
	for _, c := range append(planned, changes...) {
		if c.Path != ".claude.json" || len(c.Have)+len(c.Want) > 0 {
			t.Errorf("a change shows the file: %+v", c)
		}
	}
	if again, err := ApplyGlobal(e, dir, false); err != nil || len(again) > 0 {
		t.Errorf("again: %v %v", again, err)
	}
	entries, err := os.ReadDir(dir.Path)
	if err != nil || len(entries) != 1 {
		t.Errorf("left behind: %v %v", entries, err)
	}
}

// Shapes of file the edit must get right, or refuse.
func TestApplyGlobalShapes(t *testing.T) {
	e := &Expected{FirstRunDone: true, Trusted: []string{"/a"}}
	for in, want := range map[string]string{
		`{}`:                       `{"hasCompletedOnboarding": true,"projects": {"/a": {"hasTrustDialogAccepted": true}}}`,
		` { "x" : 1 } `:            ` { "x" : 1, "hasCompletedOnboarding": true, "projects": {"/a": {"hasTrustDialogAccepted": true}} } `,
		`{"projects":{}}`:          `{"projects":{"/a": {"hasTrustDialogAccepted": true}},"hasCompletedOnboarding": true}`,
		`{"projects":{"/a":{}}}`:   `{"projects":{"/a":{"hasTrustDialogAccepted": true}},"hasCompletedOnboarding": true}`,
		`{"projects":{"/a":null}}`: `{"projects":{"/a":{"hasTrustDialogAccepted": true}},"hasCompletedOnboarding": true}`,
		// Of a key that is there twice, the last counts.
		`{"hasCompletedOnboarding":true,"hasCompletedOnboarding":0}`: `{"hasCompletedOnboarding":true,"hasCompletedOnboarding":true,"projects": {"/a": {"hasTrustDialogAccepted": true}}}`,
		`{"projects":[]}`:         "", // refused
		`{"projects":{"/a":"x"}}`: "",
		`{"a":1} {"b":2}`:         "",
		`[]`:                      "",
		`{"a":`:                   "",
	} {
		dir := profileWith(t, newHome(t), in)
		_, err := ApplyGlobal(e, dir, false)
		got := read(t, dir.GlobalJSON)
		switch {
		case want == "" && (err == nil || got != in):
			t.Errorf("%s: not refused (%v), now %s", in, err, got)
		case want != "" && (err != nil || got != want):
			t.Errorf("%s: %v\ngot  %s\nwant %s", in, err, got, want)
		}
	}
}

// Another profile's file is not changed through a link, and no file is
// made where Claude Code has none.
func TestApplyGlobalWritesOnlyTheProfilesOwnFile(t *testing.T) {
	home := newHome(t)
	e := &Expected{FirstRunDone: true}
	write(t, filepath.Join(home, ".claude.json"), `{}`)
	dir := profileWith(t, home, `{}`)
	remove(t, dir.GlobalJSON)
	if _, err := ApplyGlobal(e, dir, false); !errors.Is(err, fs.ErrNotExist) || exists(dir.GlobalJSON) {
		t.Errorf("no file: %v", err)
	}
	symlink(t, filepath.Join(home, ".claude.json"), dir.GlobalJSON)
	for _, dryRun := range []bool{true, false} {
		if _, err := ApplyGlobal(e, dir, dryRun); !errors.Is(err, ErrSharedFile) {
			t.Errorf("a link: %v", err)
		}
	}
	if got := read(t, filepath.Join(home, ".claude.json")); got != `{}` {
		t.Errorf("written through the link: %s", got)
	}
}

// Claude Code holds .claude.json.lock (a directory) while it rewrites the
// file: what it writes meanwhile is kept.
func TestApplyGlobalWaitsForClaudeCodesLock(t *testing.T) {
	dir := profileWith(t, newHome(t), `{}`)
	lock := dir.GlobalJSON + ".lock"
	mkdir(t, lock)
	done := make(chan error)
	go func() {
		_, err := ApplyGlobal(&Expected{FirstRunDone: true}, dir, false)
		done <- err
	}()
	select {
	case err := <-done:
		t.Fatalf("it did not wait: %v", err)
	case <-time.After(150 * time.Millisecond):
	}
	write(t, dir.GlobalJSON, `{"theirs": 1}`)
	if err := os.Remove(lock); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if got := read(t, dir.GlobalJSON); got != `{"theirs": 1,"hasCompletedOnboarding": true}` {
		t.Errorf("%s", got)
	}
	if exists(lock) {
		t.Error("the lock is left")
	}
}

// A lock nobody has touched for longer than Claude Code's own limit is one
// a crash left; one that stays fresh is given up on, and not taken.
func TestApplyGlobalStaleAndHeldLocks(t *testing.T) {
	defer func(d time.Duration) { globalLockWait = d }(globalLockWait)
	globalLockWait = 100 * time.Millisecond
	dir := profileWith(t, newHome(t), `{}`)
	lock := dir.GlobalJSON + ".lock"
	mkdir(t, lock)
	if _, err := ApplyGlobal(&Expected{FirstRunDone: true}, dir, false); err == nil || !strings.Contains(err.Error(), lock) {
		t.Errorf("held: %v", err)
	}
	if !exists(lock) || read(t, dir.GlobalJSON) != `{}` {
		t.Error("the file or somebody's lock was changed")
	}
	old := time.Now().Add(-time.Minute)
	if err := os.Chtimes(lock, old, old); err != nil {
		t.Fatal(err)
	}
	if _, err := ApplyGlobal(&Expected{FirstRunDone: true}, dir, false); err != nil || exists(lock) {
		t.Errorf("stale: %v", err)
	}
}

// A lock that another program removes as soon as it is made (it took it for
// the one a crash left) is tried for again.
func TestApplyGlobalTriesAgainForALockGoneAtOnce(t *testing.T) {
	dir := profileWith(t, newHome(t), `{}`)
	n := 0
	afterGlobalLock = func() {
		if n++; n == 1 {
			if err := os.Remove(dir.GlobalJSON + ".lock"); err != nil {
				t.Error(err)
			}
		}
	}
	defer func() { afterGlobalLock = func() {} }()
	if _, err := ApplyGlobal(&Expected{FirstRunDone: true}, dir, false); err != nil {
		t.Fatal(err)
	}
	if got := read(t, dir.GlobalJSON); n != 2 || got != `{"hasCompletedOnboarding": true}` {
		t.Errorf("after %d locks: %s", n, got)
	}
	if _, err := os.Lstat(dir.GlobalJSON + ".lock"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the lock is left: %v", err)
	}
}

// A write that does not take the lock (Claude Code does that when it
// cannot get it) between the reading and the last look before the rename is
// not lost: the change is made again on what is there then.
func TestApplyGlobalSeesAWriteWithoutTheLock(t *testing.T) {
	dir := profileWith(t, newHome(t), `{}`)
	n := 0
	beforeGlobalRename = func() {
		if n++; n == 1 {
			write(t, dir.GlobalJSON, `{"theirs": 1}`)
		}
	}
	defer func() { beforeGlobalRename = func() {} }()
	if _, err := ApplyGlobal(&Expected{FirstRunDone: true}, dir, false); err != nil {
		t.Fatal(err)
	}
	if got := read(t, dir.GlobalJSON); n != 2 || got != `{"theirs": 1,"hasCompletedOnboarding": true}` {
		t.Errorf("%d: %s", n, got)
	}
}

// Only a directory is Claude Code's lock. A file or a link of that name is
// somebody's, however old, and stays.
func TestApplyGlobalRemovesOnlyADirectory(t *testing.T) {
	for _, kind := range []string{"file", "link"} {
		home := newHome(t)
		dir := profileWith(t, home, `{}`)
		lock := dir.GlobalJSON + ".lock"
		old := time.Now().Add(-time.Minute)
		if kind == "file" {
			write(t, lock, "x")
			if err := os.Chtimes(lock, old, old); err != nil {
				t.Fatal(err)
			}
		} else {
			mkdir(t, filepath.Join(home, "elsewhere"))
			symlink(t, filepath.Join(home, "elsewhere"), lock)
		}
		_, err := ApplyGlobal(&Expected{FirstRunDone: true}, dir, false)
		if err == nil || !strings.Contains(err.Error(), "not a directory") {
			t.Errorf("%s: %v", kind, err)
		}
		if !exists(lock) || read(t, dir.GlobalJSON) != `{}` {
			t.Errorf("%s: it was removed, or the file was written", kind)
		}
	}
}

// Two writers can both take over a stale lock: the one whose lock was
// taken away tries again, and does not remove the other's.
func TestApplyGlobalTriesAgainWhenItsLockIsTakenOver(t *testing.T) {
	dir := profileWith(t, newHome(t), `{}`)
	lock := dir.GlobalJSON + ".lock"
	n := 0
	beforeGlobalRename = func() {
		if n++; n > 1 {
			return
		}
		if err := os.Remove(lock); err != nil {
			t.Error(err)
		}
		mkdir(t, lock)
		at := time.Now().Add(-time.Second)
		if err := os.Chtimes(lock, at, at); err != nil {
			t.Error(err)
		}
		go func() {
			time.Sleep(100 * time.Millisecond)
			if !exists(lock) {
				t.Error("the other's lock was removed")
			}
			os.WriteFile(dir.GlobalJSON, []byte(`{"theirs": 1}`), 0o600)
			os.Remove(lock)
		}()
	}
	defer func() { beforeGlobalRename = func() {} }()
	if _, err := ApplyGlobal(&Expected{FirstRunDone: true}, dir, false); err != nil {
		t.Fatal(err)
	}
	if got := read(t, dir.GlobalJSON); n != 2 || got != `{"theirs": 1,"hasCompletedOnboarding": true}` || exists(lock) {
		t.Errorf("%d: %s", n, got)
	}
}

// Trying again ends with the wait.
func TestApplyGlobalGivesUpOnAFileThatKeepsChanging(t *testing.T) {
	defer func(d time.Duration) { globalLockWait = d }(globalLockWait)
	globalLockWait = 200 * time.Millisecond
	dir := profileWith(t, newHome(t), `{}`)
	text := `{}`
	beforeGlobalRename = func() { text += " "; write(t, dir.GlobalJSON, text) }
	defer func() { beforeGlobalRename = func() {} }()
	if _, err := ApplyGlobal(&Expected{FirstRunDone: true}, dir, false); !errors.Is(err, errChanged) {
		t.Errorf("%v", err)
	}
	if read(t, dir.GlobalJSON) != text || exists(dir.GlobalJSON+".lock") {
		t.Error("written, or the lock is left")
	}
}

// One top-level member changes, and no other byte: numbers stay as they
// are written, and so do the layout and the final newline.
func TestSetValueTouchesNothingElse(t *testing.T) {
	const obj = "{\n  \"userID\": \"u\",\n  \"theme\": \"light\",\n  \"n\": 1.0\n}\n"
	for _, tc := range []struct{ obj, key, value, want string }{
		{obj, "theme", `"dark"`, "{\n  \"userID\": \"u\",\n  \"theme\": \"dark\",\n  \"n\": 1.0\n}\n"},
		{obj, "autoUpdates", `false`, "{\n  \"userID\": \"u\",\n  \"theme\": \"light\",\n  \"n\": 1.0,\n  \"autoUpdates\": false\n}\n"},
		{"{\n\t\"n\": 1.0\n}", "x", `1e2`, "{\n\t\"n\": 1.0,\n\t\"x\": 1e2\n}"},
		{`{}`, "x", `1`, `{"x": 1}`},
		{`{"x":null , "y":2}`, "x", `true`, `{"x":true , "y":2}`},
		{`{"x":{"y":[1.0]},"y":2}`, "x", `"s"`, `{"x":"s","y":2}`},
		// Only the top level counts, and a name may be written with escapes.
		{`{"in":{"x":1},"\u0078":2}`, "x", `3`, `{"in":{"x":1},"\u0078":3}`},
		// Of a key that is there twice, the last counts.
		{`{"x":1,"x":2}`, "x", `3`, `{"x":1,"x":3}`},
	} {
		if got, err := setValue([]byte(tc.obj), tc.key, []byte(tc.value)); err != nil || string(got) != tc.want {
			t.Errorf("%s: %s = %s: %v\ngot  %s\nwant %s", tc.obj, tc.key, tc.value, err, got, tc.want)
		}
	}
	for _, tc := range []struct{ obj, key, want string }{
		{obj, "theme", "{\n  \"userID\": \"u\",\n  \"n\": 1.0\n}\n"},
		{obj, "userID", "{\n  \"theme\": \"light\",\n  \"n\": 1.0\n}\n"},
		{obj, "n", "{\n  \"userID\": \"u\",\n  \"theme\": \"light\"\n}\n"},
		{obj, "absent", obj},
		{`{}`, "x", `{}`},
		{`{"x":1}`, "x", `{}`},
		{` { "x" : null } `, "x", ` { } `},
		{`{"a":1.0 , "x":"}, \"x\"" , "b":1e-400}`, "x", `{"a":1.0 , "b":1e-400}`},
		{`{"in":{"x":1},"\u0078":[1, {"x": 2}]}`, "x", `{"in":{"x":1}}`},
		// Every one of a key that is there more than once goes: an earlier
		// one would count again.
		{`{"x":1,"a":1.0,"x":2,"x":3,"b":2}`, "x", `{"a":1.0,"b":2}`},
		{`{"x":1,"x":2}`, "x", `{}`},
	} {
		if got, err := removeKey([]byte(tc.obj), tc.key); err != nil || string(got) != tc.want {
			t.Errorf("%s without %s: %v\ngot  %s\nwant %s", tc.obj, tc.key, err, got, tc.want)
		}
	}
	for _, bad := range []string{``, `[]`, `{"a":1`, `{"a":`, `{"x":1,`, `{"a" 1}`} {
		if got, err := setValue([]byte(bad), "x", []byte("1")); err == nil {
			t.Errorf("setValue of %q: %s", bad, got)
		}
		if got, err := removeKey([]byte(bad), "x"); err == nil {
			t.Errorf("removeKey of %q: %s", bad, got)
		}
	}
}

// scalarFiles gives work's config a value for one key of .claude.json, and
// says of another that it must be absent.
func scalarFiles() map[string]string {
	return map[string]string{
		"config.local.json":             noPlugins["config.local.json"],
		"configs/base/claude.base.json": `{"theme": "dark<é", "autoUpdates": null, "dotted.name": 2.50}`,
	}
}

// A managed key of .claude.json is set, one that must be absent is removed,
// and every other byte stays, the login's among them.
func TestApplyGlobalScalars(t *testing.T) {
	const (
		login = "  \"oauthAccount\": {\"emailAddress\": \"w@example.com\",   \"n\": 1.0},\n"
		was   = "{\n  \"theme\": \"light\",\n  \"autoUpdates\": true,\n" + login + "  \"last\": 0.10\n}\n"
		want  = "{\n  \"theme\": \"dark<é\",\n" + login + "  \"last\": 0.10,\n  \"dotted.name\": 2.50\n}\n"
		file  = "configs/base/claude.base.json"
	)
	e, dir := workProfile(t, scalarFiles(), "", was)
	diffs := about(t, e, dir, KindGlobal, KindMCP)
	expect(t, diffs,
		Difference{Kind: KindGlobal, Key: "autoUpdates", What: "present, and must be absent", Source: file},
		Difference{Kind: KindGlobal, Key: `dotted\.name`, What: "missing", Source: file},
		Difference{Kind: KindGlobal, Key: "theme", What: "differs", Source: file})
	for _, d := range diffs {
		if !d.Mismatch() || d.Name() != ".claude.json "+d.Key {
			t.Errorf("%q, a mismatch: %v", d.Name(), d.Mismatch())
		}
	}
	planned, err := ApplyGlobal(e, dir, true)
	if err != nil || len(planned) != 3 || read(t, dir.GlobalJSON) != was {
		t.Fatalf("dry run: %v %v", planned, err)
	}
	changes, err := ApplyGlobal(e, dir, false)
	if err != nil || len(changes) != 3 {
		t.Fatalf("%v %v", changes, err)
	}
	if got := read(t, dir.GlobalJSON); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
	expect(t, about(t, e, dir, KindGlobal))
	if again, err := ApplyGlobal(e, dir, false); err != nil || len(again) > 0 {
		t.Errorf("again: %v %v", again, err)
	}
}

// The MCP servers are not the scalar writer's, whatever is there for them.
func TestApplyGlobalLeavesServersAlone(t *testing.T) {
	for _, global := range []string{`{}`, `{"mcpServers": {"gone": {"command": "s3cret"}}}`, `{"mcpServers": 1}`} {
		e, dir := workProfile(t, noPlugins, "", global)
		expect(t, about(t, e, dir, KindGlobal))
		if changes, err := ApplyGlobal(e, dir, false); err != nil || len(changes) > 0 || read(t, dir.GlobalJSON) != global {
			t.Errorf("%s: %v %v", global, changes, err)
		}
	}
}

// What Claude Code writes between the reading and the rename is kept, and
// the managed keys are set in it.
func TestApplyGlobalScalarsSeeAnotherWrite(t *testing.T) {
	e, dir := workProfile(t, scalarFiles(), "", `{"theme":"light","autoUpdates":true}`)
	n := 0
	beforeGlobalRename = func() {
		if n++; n == 1 {
			write(t, dir.GlobalJSON, `{"theirs":1.0,"autoUpdates":false}`)
		}
	}
	defer func() { beforeGlobalRename = func() {} }()
	if _, err := ApplyGlobal(e, dir, false); err != nil {
		t.Fatal(err)
	}
	if got := read(t, dir.GlobalJSON); n != 2 || got != `{"theirs":1.0,"dotted.name": 2.50,"theme": "dark<é"}` {
		t.Errorf("%d: %s", n, got)
	}
}

// A .claude.json that is a link is another profile's too: nothing is set or
// removed in it.
func TestApplyGlobalSharedFile(t *testing.T) {
	const text = `{"theme": "light", "autoUpdates": true}`
	e, dir := workProfile(t, scalarFiles(), "", "")
	other := filepath.Join(filepath.Dir(dir.Path), "other.json")
	write(t, other, text)
	symlink(t, other, dir.GlobalJSON)
	for _, dryRun := range []bool{true, false} {
		if changes, err := ApplyGlobal(e, dir, dryRun); !errors.Is(err, ErrSharedFile) || len(changes) != 3 {
			t.Errorf("dry run %v: %v %v", dryRun, changes, err)
		}
	}
	if got := read(t, other); got != text {
		t.Errorf("written through the link: %s", got)
	}
	if fi, err := os.Lstat(dir.GlobalJSON); err != nil || fi.Mode()&fs.ModeSymlink == 0 {
		t.Errorf("the link was replaced: %v %v", fi, err)
	}
}

// RealPath goes through a path as the kernel does: a .. is up from where a
// link leads, and what is not there does not end it.
func TestRealPath(t *testing.T) {
	home := newHome(t) // with no link in it
	mkdir(t, filepath.Join(home, "d", "sub"))
	mkdir(t, filepath.Join(home, "e"))
	write(t, filepath.Join(home, "d", "file"), "")
	for link, target := range map[string]string{
		"tofile":   "d/file",
		"ls":       "d/sub",
		"abs":      filepath.Join(home, "d", "sub"),
		"gone":     "no/such",
		"dl":       "missing",
		"through":  "dl/a/../b",
		"up":       "ls/../unreal",
		"e/chain":  "../e/chain2",
		"e/chain2": "../ls/../file",
		"loop":     "loop2",
		"loop2":    "./loop",
	} {
		if err := os.Symlink(target, filepath.Join(home, link)); err != nil {
			t.Fatal(err)
		}
	}
	for path, want := range map[string]string{
		"d/file":           "d/file",
		"d/./sub//":        "d/sub",
		"d/sub/..":         "d",
		"":                 "",
		"tofile":           "d/file",
		"ls/x":             "d/sub/x",
		"ls/../file":       "d/file",
		"abs/../x":         "d/x",
		"gone":             "no/such",
		"dl/x/y":           "missing/x/y",
		"dl/../x":          "x",
		"through/c":        "missing/b/c",
		"up":               "d/unreal",
		"e/chain":          "d/file",
		"none/a/./b":       "none/a/b",
		"none/a/../../d/x": "d/x",
	} {
		// Not filepath.Join, which would take the .. out.
		got, err := RealPath(home + "/" + path)
		if err != nil || got != filepath.Join(home, want) {
			t.Errorf("RealPath of %s is %s (%v), want %s", path, got, err, want)
		}
	}
	for _, path := range []string{"loop", "loop/x"} {
		if got, err := RealPath(home + "/" + path); !errors.Is(err, syscall.ELOOP) {
			t.Errorf("RealPath of %s is %s (%v), want a loop", path, got, err)
		}
	}
}
