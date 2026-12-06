package chromecli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTilde(t *testing.T) {
	root := t.TempDir()
	if r, err := filepath.EvalSymlinks(root); err == nil {
		root = r
	}
	real := filepath.Join(root, "real")
	if err := os.MkdirAll(real, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	tests := []struct{ path, home, want string }{
		{real + "/.config/x", real, "~/.config/x"},
		{real, real, "~"},
		{real + "/.config/x", real + "/", "~/.config/x"},
		{real + "/.config/x", link, "~/.config/x"},
		{real + "/.config/x", link + "/", "~/.config/x"},
		{real + "x/.config", real, real + "x/.config"},
		{"/elsewhere", real, "/elsewhere"},
	}
	for _, tc := range tests {
		if got := newTilde(tc.home)(tc.path); got != tc.want {
			t.Errorf("tilde(%q, home %q) = %q, want %q", tc.path, tc.home, got, tc.want)
		}
	}
}

func TestWidthAndClean(t *testing.T) {
	widths := []struct {
		s    string
		want int
	}{
		{"abc", 3},
		{"仕事", 4},
		{"한국", 4},
		{"ｗｉｄｅ", 8},
		{"é", 1},   // combining accent
		{"a‍b️", 2}, // joiner, variation selector
		{"😀", 2},
		{"Generic · me@example.com", 24}, // a Chrome profile name: the dot is one column
	}
	for _, tc := range widths {
		if got := width(tc.s); got != tc.want {
			t.Errorf("width(%q) = %d, want %d", tc.s, got, tc.want)
		}
	}
	cleans := []struct{ in, want string }{
		{"a\x1b[2Jb", "a [2Jb"},
		{"line\nbreak\ttab", "line break tab"},
		{"right‮to left‏", "rightto left"},
		{"bad\xffbyte", "bad?byte"},
		{"\u0085next", " next"},
	}
	for _, tc := range cleans {
		if got := clean(tc.in); got != tc.want {
			t.Errorf("clean(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// column is the display column at which sub starts in line, or -1.
func column(line, sub string) int {
	i := strings.Index(line, sub)
	if i < 0 {
		return -1
	}
	return width(line[:i])
}

func TestTableAlignsWideText(t *testing.T) {
	f := newFixture(t)
	udd := filepath.Join(f.home, ".config", "google-chrome")
	f.write(filepath.Join(udd, "Local State"), `{"profile": {"info_cache": {
		"Default": {"name": "仕事の人", "user_name": "a@example.com"},
		"Profile 1": {"name": "Plain", "user_name": "b@example.com"}}}}`)
	f.mkdir(filepath.Join(udd, "Default"))
	f.mkdir(filepath.Join(udd, "Profile 1"))
	if got := f.run("list"); got != exitOK {
		t.Fatalf("exit %d", got)
	}
	lines := strings.Split(strings.TrimRight(f.out.String(), "\n"), "\n")
	if len(lines) != 3 {
		t.Fatalf("table:\n%s", f.out)
	}
	// The account column starts at the same display column on every row.
	a, b, h := column(lines[1], "a@example.com"), column(lines[2], "b@example.com"), column(lines[0], "CHROME ACCOUNT")
	if a < 0 || a != b || a != h {
		t.Errorf("account columns %d, %d, %d in\n%s", h, a, b, f.out)
	}
}

// lockFixture is a user-data-dir with one profile and a SingletonLock to
// target; exists false leaves its profile directory out.
func (f *fixture) lockDir(name, target string, exists bool) string {
	udd := filepath.Join(f.home, ".config", name)
	f.write(filepath.Join(udd, "Local State"), `{"profile": {"info_cache": {"Default": {"name": "P"}}}}`)
	if exists {
		f.mkdir(filepath.Join(udd, "Default"))
	}
	if target != "" {
		f.symlink(target, filepath.Join(udd, "SingletonLock"))
	}
	return udd
}

func TestStaleLockNotes(t *testing.T) {
	f := newFixture(t)
	f.lockDir("one", "testhost-901", true)
	if got := f.run("list"); got != exitOK {
		t.Fatalf("exit %d", got)
	}
	if want := "~/.config/one: SingletonLock is stale: it names testhost-901, and pid 901 is not running."; !strings.Contains(f.out.String(), want) {
		t.Errorf("a lone stale lock keeps its own note:\n%s", f.out)
	}

	f.lockDir("two", "testhost-902", true)
	f.lockDir("norow", "testhost-903", false)
	f.lockDir("other", "elsewhere-904", true)
	if got := f.run("list"); got != exitOK {
		t.Fatalf("exit %d", got)
	}
	out := f.out.String()
	notes := strings.Split(strings.SplitN(out, "\n\n", 2)[1], "\n")
	want := []string{
		"1 profile(s) listed in a Local State but missing on disk were left out (see --json).",
		"~/.config/norow: SingletonLock is stale: it names testhost-903, and pid 903 is not running.",
		"~/.config/other: SingletonLock is from another host: it names elsewhere-904, a process on another host, so whether it is still running cannot be told from here.",
		"2 user-data-dirs have a stale SingletonLock (STALE LOCK above): each names a process on this host that is gone or is not using that directory (see --json).",
		"",
	}
	if strings.Join(notes, "\n") != strings.Join(want, "\n") {
		t.Errorf("notes:\n%s\nwant:\n%s", strings.Join(notes, "\n"), strings.Join(want, "\n"))
	}
	if strings.Count(out, "STALE LOCK") != 3 { // two rows and the summary
		t.Errorf("STALE LOCK count in\n%s", out)
	}
}

// Every lock is still there, unchanged, after both outputs.
func TestListLeavesLocksAlone(t *testing.T) {
	f := newFixture(t)
	f.host()
	f.lockDir("two", "testhost-902", true)
	f.lockDir("regular", "", true)
	regular := filepath.Join(f.home, ".config", "regular", "SingletonLock")
	f.write(regular, "testhost-100")
	snapshot := func() map[string]string {
		m := map[string]string{}
		paths, err := filepath.Glob(filepath.Join(f.home, ".config", "*", "SingletonLock"))
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range paths {
			st, err := os.Lstat(p)
			if err != nil {
				t.Fatal(err)
			}
			target, _ := os.Readlink(p)
			m[p] = target + "|" + st.Mode().String() + "|" + st.ModTime().String()
		}
		return m
	}
	before := snapshot()
	for _, args := range [][]string{{"list"}, {"list", "--json"}} {
		if got := f.run(args...); got != exitOK {
			t.Fatalf("%v: exit %d", args, got)
		}
	}
	after := snapshot()
	if len(before) != 4 || len(after) != len(before) {
		t.Fatalf("before %v after %v", before, after)
	}
	for p, v := range before {
		if after[p] != v {
			t.Errorf("%s: %s, then %s", p, v, after[p])
		}
	}
}

// Text from a file cannot add a line to the notes or reach the terminal raw.
func TestNotesAreCleaned(t *testing.T) {
	f := newFixture(t)
	udd := filepath.Join(f.home, ".config", "evil")
	f.write(filepath.Join(udd, "Local State"), `{"profile": {"info_cache": {
		"Evil\u001b[31m\nFAKE LINE‮": 1, "Default": {"name": "ok"}}}}`)
	f.mkdir(filepath.Join(udd, "Default"))
	if got := f.run("list"); got != exitOK {
		t.Fatalf("exit %d", got)
	}
	out := f.out.String()
	if strings.ContainsAny(out, "\x1b‮") {
		t.Errorf("raw escape in\n%q", out)
	}
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "FAKE") {
			t.Errorf("a file added a line: %q", line)
		}
	}
	if !strings.Contains(out, "Could not read ~/.config/evil: Evil [31m FAKE LINE: its info_cache entry is not an object") {
		t.Errorf("no cleaned note in\n%s", out)
	}
}

// The running column flags a lock only when it is abnormal, link text
// cannot add a line, and nothing offers to clean a lock up.
func TestLockFlags(t *testing.T) {
	f := newFixture(t)
	f.host() // a live lock on google-chrome, a stale one on chrome-nested-alpha
	f.lockDir("hostile", "x\nFORGED NOTE\x1b[2J\x07 | -9", true)
	if got := f.run("list"); got != exitOK {
		t.Fatalf("exit %d", got)
	}
	out := f.out.String()
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "google-chrome") && strings.Contains(line, "pid 100") && strings.Contains(line, "lock") {
			t.Errorf("a live lock is flagged: %q", line)
		}
		if strings.HasPrefix(line, "FORGED") {
			t.Errorf("link text added a line: %q", line)
		}
	}
	if strings.ContainsAny(out, "\x1b\x07") {
		t.Errorf("raw escape in %q", out)
	}
	if !strings.Contains(out, "no, lock: other host") || !strings.Contains(out, "x FORGED NOTE [2J  | -9") {
		t.Errorf("hostile lock not shown cleaned:\n%s", out)
	}
	for _, word := range []string{"rm ", "remove", "delete", "clean up"} {
		if strings.Contains(strings.ToLower(out), word) {
			t.Errorf("offers to %q:\n%s", word, out)
		}
	}
}

func TestOSDepsHostname(t *testing.T) {
	want, err := os.Hostname()
	if err != nil {
		t.Skip(err)
	}
	if got := OSDeps().Hostname; got != want {
		t.Errorf("hostname %q, want %q", got, want)
	}
}
