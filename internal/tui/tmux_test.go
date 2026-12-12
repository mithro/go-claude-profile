package tui

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mithro/go-claude-profile/internal/inventory"
	"github.com/mithro/go-claude-profile/internal/term"
)

// tmuxScreen is what a terminal shows after it was sent written: a pane
// of w by h cells in a tmux server of the test's own (its socket and its
// configuration are in the test's directory; the user's server is neither
// asked nor told anything), which is killed when the test ends. The pane
// is read until done says its rows are what was waited for, or for ten
// seconds, and the rows as last read are returned.
func tmuxScreen(t *testing.T, w, h int, written string, done func(rows []string) bool) []string {
	t.Helper()
	return tmuxCapture(t, w, h, written, done)
}

// tmuxJoined is tmuxScreen with the rows that the terminal wrapped itself
// joined, as a copy of them is.
func tmuxJoined(t *testing.T, w, h int, written string, done func(rows []string) bool) []string {
	t.Helper()
	return tmuxCapture(t, w, h, written, done, "-J")
}

func tmuxCapture(t *testing.T, w, h int, written string, done func(rows []string) bool, flags ...string) []string {
	t.Helper()
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skipf("no tmux here: %v", err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "frames"), []byte(written), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "tmux.conf"), []byte("set -g status off\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var env []string
	for _, e := range os.Environ() {
		if !strings.HasPrefix(e, "TMUX=") && !strings.HasPrefix(e, "TMUX_PANE=") {
			env = append(env, e)
		}
	}
	// The socket is named from inside the directory: its whole path may be
	// longer than a socket's address can be.
	tmux := func(args ...string) (string, error) {
		cmd := exec.Command("tmux", append([]string{"-u", "-S", "s", "-f", "tmux.conf"}, args...)...)
		cmd.Dir, cmd.Env = dir, env
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	if out, err := tmux("new-session", "-d", "-x", itoa(w), "-y", itoa(h), "cat frames; exec sleep 600"); err != nil {
		t.Fatalf("tmux new-session: %v: %s", err, out)
	}
	t.Cleanup(func() {
		if out, err := tmux("kill-server"); err != nil {
			t.Errorf("tmux kill-server: %v: %s", err, out)
		}
	})
	if out, err := tmux("display-message", "-p", "#{pane_width}x#{pane_height}"); err != nil || strings.TrimSpace(out) != itoa(w)+"x"+itoa(h) {
		t.Fatalf("the pane is %q (%v), not %dx%d", out, err, w, h)
	}
	var rows []string
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		out, err := tmux(append([]string{"capture-pane", "-p"}, flags...)...)
		if err != nil {
			t.Fatalf("tmux capture-pane: %v: %s", err, out)
		}
		rows = strings.Split(strings.TrimSuffix(out, "\n"), "\n")
		if done(rows) || time.Now().After(end) {
			return rows
		}
	}
}

func itoa(n int) string { return strconv.Itoa(n) }

// narrowName is four columns longer than "dev-" by this program's measure
// (a woman, a joiner, a computer: 2, 0 and 2) and two in tmux, which
// draws the three as one character.
const narrowName = "dev-\U0001F469\u200d\U0001F4BB"

// A row that the terminal draws in fewer columns than this program counts
// (a woman, a joiner and a computer are four columns here and two in tmux)
// must not keep, at its end, what the frame before had there.
func TestARowTheTerminalDrawsNarrowerKeepsNothingOfTheFrameBefore(t *testing.T) {
	const w, h = 80, 20
	m := testModel("default")
	m.Update(MsgResize{w, h})
	load(m)
	inv := inventory.Inventory{Settings: "/home/u/.claude/settings.json", SettingsExists: true, RemoteControl: "on"}
	for _, n := range []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j"} {
		inv.Skills = append(inv.Skills, n+"-"+strings.Repeat("long-name-", 8))
	}
	inv.Skills = slices.Insert(inv.Skills, 5, narrowName)
	m.Update(MsgInventory{"default", inv})
	press(m, 'p')
	first := frame(m.View())
	press(m, term.KeyDown)
	lines := m.View()
	want := strip(lines)
	narrow := -1
	for i, l := range want {
		want[i] = strings.TrimRight(l, " ")
		if strings.Contains(l, narrowName) {
			narrow = i
		}
	}
	if narrow < 0 || !strings.Contains(strip(strings.Split(first, "\r\n"))[narrow], "long-name-long") {
		t.Fatalf("the narrow row does not take the place of a full one: the test checks nothing:\n%s", strings.Join(want, "\n"))
	}
	same := func(rows []string) bool {
		if len(rows) != len(want) {
			return false
		}
		for i := range rows {
			if strings.TrimRight(rows[i], " ") != want[i] {
				return false
			}
		}
		return true
	}
	rows := tmuxScreen(t, w, h, enterScreen+first+frame(lines), same)
	if !same(rows) {
		for i := range want {
			if i >= len(rows) || strings.TrimRight(rows[i], " ") != want[i] {
				got := ""
				if i < len(rows) {
					got = rows[i]
				}
				t.Errorf("row %d of the terminal:\n got %q\nwant %q", i, got, want[i])
			}
		}
	}
}
