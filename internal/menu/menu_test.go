package menu

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/mithro/go-claude-profile/internal/config"
	"github.com/mithro/go-claude-profile/internal/profile"
)

func fixture() ([]profile.Profile, *config.File) {
	ps := []profile.Profile{
		{Name: "default", Dir: "/h/.claude", Default: true, Account: "me@example.com"},
		{Name: "fresh", Dir: "/h/.claude-fresh"},
		{Name: "west-corp", Dir: "/h/.claude-west-corp", Account: "c@example.com", Expected: "w@example.com"},
	}
	cfg := &config.File{
		Accounts: []config.Account{{Email: "w@example.com"}, {Email: "ME@example.com"}},
	}
	return ps, cfg
}

func TestBuild(t *testing.T) {
	groups := Build(fixture())
	var headings []string
	var keys []string
	for _, g := range groups {
		headings = append(headings, g.Heading)
		for _, e := range g.Entries {
			keys = append(keys, e.Item.Key())
		}
	}
	wantHeadings := []string{"c@example.com", "me@example.com", "w@example.com  (no profile yet)", "not logged in"}
	if !reflect.DeepEqual(headings, wantHeadings) {
		t.Errorf("headings = %q, want %q", headings, wantHeadings)
	}
	wantKeys := []string{
		"profile:west-corp", "new:c@example.com",
		"profile:default", "new:me@example.com",
		"new:w@example.com",
		"profile:fresh", "new:",
	}
	if !reflect.DeepEqual(keys, wantKeys) {
		t.Errorf("keys:\n got %q\nwant %q", keys, wantKeys)
	}
	if label := groups[0].Entries[0].Label; !strings.Contains(label, "!! expected w@example.com") {
		t.Errorf("mismatch label = %q", label)
	}
}

func TestState(t *testing.T) {
	home := t.TempDir()
	path := StatePath(map[string]string{}, home)
	if path != filepath.Join(home, ".local", "state", "claude-profile", "last.json") {
		t.Errorf("StatePath = %q", path)
	}
	if got := LoadState(path); got.Last != "" || got.Did == nil {
		t.Errorf("LoadState before save = %+v", got)
	}
	if err := SaveState(path, State{Last: "profile:work"}); err != nil {
		t.Fatal(err)
	}
	if got := LoadState(path).Last; got != "profile:work" {
		t.Errorf("Last = %q", got)
	}
	if got := StatePath(map[string]string{"XDG_STATE_HOME": "/s"}, home); got != "/s/claude-profile/last.json" {
		t.Errorf("StatePath(XDG) = %q", got)
	}
}

// A last.json written when there were launch presets may name one
// ("config:<name>"): what it says of presets is not read, and the rest is.
func TestStateIgnoresPresetKeys(t *testing.T) {
	path := filepath.Join(t.TempDir(), "last.json")
	old := `{"last":"config:claude-ac","did":{"config:claude-ac":"resume","profile:work":"resume"},"window":"new"}`
	if err := os.WriteFile(path, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	got := LoadState(path)
	if want := (State{Last: "", Did: map[string]string{"profile:work": "resume"}, Window: "new"}); !reflect.DeepEqual(got, want) {
		t.Errorf("LoadState = %+v, want %+v", got, want)
	}
	// The next update writes the file without them.
	if err := UpdateState(path, func(st *State) { st.Last = "profile:work" }); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "config:") {
		t.Errorf("last.json still names a preset: %s", data)
	}
}

// SaveState puts a whole new file in place: the file before is never cut
// short, so a reader sees the state before or the state after, and never
// half of one. The mode of the file is kept.
func TestSaveStateReplacesTheFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state", "last.json")
	if err := SaveState(path, State{Last: "profile:a"}); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("a new file: %v, %v", fi, err)
	}
	// Another name for the file as it is now: what a reader that has it
	// open goes on seeing.
	before := filepath.Join(dir, "before")
	if err := os.Link(path, before); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o640); err != nil {
		t.Fatal(err)
	}
	if err := SaveState(path, State{Last: "profile:b", Window: "new"}); err != nil {
		t.Fatal(err)
	}
	if got := LoadState(before); got.Last != "profile:a" {
		t.Errorf("the file before was written over: it now holds %+v", got)
	}
	if got := LoadState(path); got.Last != "profile:b" || got.Window != "new" {
		t.Errorf("after = %+v", got)
	}
	if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o640 {
		t.Errorf("the mode was not kept: %v, %v", fi, err)
	}
	names, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range names {
		if n.Name() != "last.json" {
			t.Errorf("left behind: %s", n.Name())
		}
	}
}

// watchLock makes lockBusy report the first time the lock is found held,
// and the wait for it long enough that no test fails for a slow machine.
func watchLock(t *testing.T) (busy <-chan struct{}) {
	t.Helper()
	ch, once := make(chan struct{}), sync.Once{}
	oldBusy, oldWait := lockBusy, lockWait
	lockBusy, lockWait = func() { once.Do(func() { close(ch) }) }, time.Minute
	t.Cleanup(func() { lockBusy, lockWait = oldBusy, oldWait })
	return ch
}

// Two updates at once: the second reads only after the first has written,
// so neither loses what the other recorded. The order is forced: the
// second is started while the first is between its read and its write,
// and the first goes on only when the second is seen waiting (or, without
// a lock, seen to have read the same state).
func TestUpdateStateOneAtATime(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state", "last.json")
	if err := SaveState(path, State{Last: "profile:old", Window: "new", Did: map[string]string{"profile:old": "resume"}}); err != nil {
		t.Fatal(err)
	}
	waiting := watchLock(t)
	firstIn, secondIn, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	errs := make(chan error, 2)
	go func() {
		errs <- UpdateState(path, func(st *State) {
			close(firstIn)
			<-release
			st.Did["profile:first"] = "new"
		})
	}()
	<-firstIn
	go func() {
		errs <- UpdateState(path, func(st *State) {
			close(secondIn)
			st.Did["profile:second"] = "new"
		})
	}()
	select {
	case <-waiting:
	case <-secondIn:
		t.Error("the second update read the state while the first was changing it")
	}
	close(release)
	for range 2 {
		if err := <-errs; err != nil {
			t.Error(err)
		}
	}
	want := map[string]string{"profile:old": "resume", "profile:first": "new", "profile:second": "new"}
	if got := LoadState(path); !maps.Equal(got.Did, want) || got.Window != "new" || got.Last != "profile:old" {
		t.Errorf("last.json = %+v, want did %v and the window and last kept", got, want)
	}
}

// Several launchers started together (a script opening tmux windows):
// every one's entry is there afterwards, with what the file held before.
func TestUpdateStateTogether(t *testing.T) {
	watchLock(t)
	path := filepath.Join(t.TempDir(), "last.json")
	for round := range 20 {
		if err := SaveState(path, State{Last: "profile:old", Window: "new", Did: map[string]string{"profile:old": "resume", "profile:other": "new"}}); err != nil {
			t.Fatal(err)
		}
		const n = 8
		var wg sync.WaitGroup
		start := make(chan struct{})
		for i := range n {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				key := fmt.Sprintf("profile:p%d", i)
				if err := UpdateState(path, func(st *State) { st.Last, st.Did[key] = key, "new" }); err != nil {
					t.Error(err)
				}
			}()
		}
		close(start)
		wg.Wait()
		got := LoadState(path)
		if len(got.Did) != n+2 || got.Did["profile:old"] != "resume" || got.Did["profile:other"] != "new" || got.Window != "new" {
			t.Fatalf("round %d: last.json = %+v, want %d entries in did and the window kept", round, got, n+2)
		}
	}
}

// The lock is never waited for long: when another program holds it, the
// update gives up with an error and changes nothing.
func TestUpdateStateGivesUpWhenTheLockIsHeld(t *testing.T) {
	path := filepath.Join(t.TempDir(), "last.json")
	if err := SaveState(path, State{Last: "profile:old"}); err != nil {
		t.Fatal(err)
	}
	held, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	if err := syscall.Flock(int(held.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	old := lockWait
	lockWait = 30 * time.Millisecond
	defer func() { lockWait = old }()
	called := false
	err = UpdateState(path, func(st *State) { called, st.Last = true, "profile:new" })
	if err == nil || !strings.Contains(err.Error(), "last.json.lock") {
		t.Errorf("err = %v, want one naming the lock", err)
	}
	if got := LoadState(path); called || got.Last != "profile:old" {
		t.Errorf("changed while locked: called %v, %+v", called, got)
	}
	// Let go of, it is taken again.
	held.Close()
	if err := UpdateState(path, func(st *State) { st.Last = "profile:new" }); err != nil {
		t.Error(err)
	}
	if got := LoadState(path); got.Last != "profile:new" {
		t.Errorf("after the lock was released: %+v", got)
	}
}

// A file that does not parse holds nothing to keep: an update starts from
// nothing and replaces it.
func TestUpdateStateReplacesAFileThatDoesNotParse(t *testing.T) {
	path := filepath.Join(t.TempDir(), "last.json")
	if err := os.WriteFile(path, []byte("{\"last\":\"profile:a"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := UpdateState(path, func(st *State) { st.Last = "profile:b" }); err != nil {
		t.Fatal(err)
	}
	if got := LoadState(path); got.Last != "profile:b" {
		t.Errorf("last.json = %+v", got)
	}
}

// A relative XDG_STATE_HOME is invalid and ignored, as the XDG Base
// Directory specification says: the path must not depend on the directory
// the program is in, which a launch changes before it writes the file.
func TestStatePathIgnoresARelativeXDGStateHome(t *testing.T) {
	home := "/h"
	def := "/h/.local/state/claude-profile/last.json"
	for value, want := range map[string]string{
		"":           def,
		"relstate":   def,
		"./relstate": def,
		"../state":   def,
		"/abs/state": "/abs/state/claude-profile/last.json",
	} {
		if got := StatePath(map[string]string{"XDG_STATE_HOME": value}, home); got != want {
			t.Errorf("XDG_STATE_HOME=%q: StatePath = %q, want %q", value, got, want)
		}
	}
}

// Each terminal has its own record beside the machine's: At reads the
// terminal's where it has one, value by value, else the machine's.
func TestStateAtATerminal(t *testing.T) {
	a := Place{Key: "tmux:/sock:%1", Guard: "40:100"}
	b := Place{Key: "tmux:/sock:%2", Guard: "40:100"}
	var st State
	now := time.Unix(1000, 0)
	st.Remember(a, now, "profile:home", "resume", "")
	st.Remember(b, now, "profile:work", "new", "new")
	if got := st.At(a); got.Last != "profile:home" || got.Window != "new" || got.Did["profile:home"] != "resume" || got.Did["profile:work"] != "new" {
		t.Errorf("At(a) = %+v", got)
	}
	if got := st.At(b); got.Last != "profile:work" || got.Window != "new" {
		t.Errorf("At(b) = %+v", got)
	}
	// The machine's is the last written, whichever terminal wrote it.
	if got := st.At(Place{}); got.Last != "profile:work" {
		t.Errorf("At(no terminal) = %+v", got)
	}
	// A terminal with no record of its own reads the machine's.
	if got := st.At(Place{Key: "tty:/dev/pts/3", Guard: "7:8"}); got.Last != "profile:work" {
		t.Errorf("At(another terminal) = %+v", got)
	}
	// So does one that has the name of a terminal that is gone.
	if got := st.At(Place{Key: a.Key, Guard: "41:200"}); got.Last != "profile:work" {
		t.Errorf("At(a's pane, another server) = %+v", got)
	}
	// And remembering there replaces what the other terminal left.
	st.Remember(Place{Key: a.Key, Guard: "41:200"}, now, "", "", "here")
	if got := st.Terminals[a.Key]; got.Guard != "41:200" || got.Last != "" || len(got.Did) != 0 || got.Window != "here" {
		t.Errorf("a's record after another terminal took the name: %+v", got)
	}
	// What At returns is a copy: changing it changes nothing remembered.
	st.At(b).Did["profile:x"] = "new"
	if _, ok := st.Did["profile:x"]; ok {
		t.Errorf("At returned the machine's Did itself")
	}
}

// The records are written and read with the rest of the file.
func TestStateTerminalsRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "last.json")
	p := Place{Key: "tty:/dev/pts/4", Guard: "300:12345"}
	if err := UpdateState(path, func(st *State) { st.Remember(p, time.Unix(1700000000, 0), "profile:work", "new", "") }); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"last":"profile:work","did":{"profile:work":"new"},"terminals":{"tty:/dev/pts/4":{"guard":"300:12345","time":1700000000,"last":"profile:work","did":{"profile:work":"new"}}}}` + "\n"
	if string(data) != want {
		t.Errorf("last.json =\n%s\nwant\n%s", data, want)
	}
	if got := LoadState(path).At(p); got.Last != "profile:work" {
		t.Errorf("At after a load = %+v", got)
	}
}

// What an older version wrote, with no terminals, is read as the
// machine's record for every terminal.
func TestStateOlderFileAtATerminal(t *testing.T) {
	path := filepath.Join(t.TempDir(), "last.json")
	if err := os.WriteFile(path, []byte(`{"last":"profile:home","did":{"profile:home":"resume"},"window":"new"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	got := LoadState(path).At(Place{Key: "tmux:/s:%1", Guard: "1:2"})
	if got.Last != "profile:home" || got.Did["profile:home"] != "resume" || got.Window != "new" {
		t.Errorf("At = %+v", got)
	}
}

// Preset keys are dropped from the terminals' records too.
func TestStateIgnoresPresetKeysOfATerminal(t *testing.T) {
	path := filepath.Join(t.TempDir(), "last.json")
	old := `{"last":"profile:work","terminals":{"tty:/dev/pts/1":{"guard":"1:2","time":5,"last":"config:x","did":{"config:x":"new","profile:a":"resume"}}}}`
	if err := os.WriteFile(path, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	got := LoadState(path).Terminals["tty:/dev/pts/1"]
	if got.Last != "" || !maps.Equal(got.Did, map[string]string{"profile:a": "resume"}) {
		t.Errorf("terminal = %+v", got)
	}
}

// Prune drops the records of terminals that are gone, then the oldest
// past the limit.
func TestStatePrune(t *testing.T) {
	var st State
	for i := range 6 {
		st.Remember(Place{Key: fmt.Sprintf("tty:/dev/pts/%d", i), Guard: fmt.Sprintf("%d:1", i)}, time.Unix(int64(100+i), 0), "profile:p", "new", "")
	}
	st.Prune(func(p Place) bool { return p.Guard == "5:1" || p.Key == "tty:/dev/pts/4" }, 3)
	var keys []string
	for k := range maps.Keys(st.Terminals) {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	if want := []string{"tty:/dev/pts/1", "tty:/dev/pts/2", "tty:/dev/pts/3"}; !slices.Equal(keys, want) {
		t.Errorf("kept %q, want %q", keys, want)
	}
	if st.Last != "profile:p" {
		t.Errorf("the machine's record went too: %+v", st)
	}
}
