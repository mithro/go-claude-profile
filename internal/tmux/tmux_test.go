package tmux

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestCurrent(t *testing.T) {
	s, p, ok := Current(map[string]string{"TMUX": "/tmp/tmux-1000/main,2542,0", "TMUX_PANE": "%65"})
	if !ok || s != "/tmp/tmux-1000/main" || p != "%65" {
		t.Errorf("got %q %q %v", s, p, ok)
	}
	if _, _, ok := Current(map[string]string{}); ok {
		t.Error("outside tmux")
	}
}

func TestSocketsListsOnlySockets(t *testing.T) {
	// A socket's path is limited to about 100 bytes, so not t.TempDir().
	base, err := os.MkdirTemp(".", "s")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(base) })
	dir := filepath.Join(base, "tmux-1000")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"main", "other"} {
		l, err := net.Listen("unix", filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { l.Close() })
	}
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	current := filepath.Join(dir, "other")
	got := Sockets(map[string]string{"TMUX_TMPDIR": base, "TMUX": current + ",1,0"}, 1000)
	want := []string{current, filepath.Join(dir, "main")}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Sockets = %v, want %v", got, want)
	}
}

func TestListPanesAndFind(t *testing.T) {
	out := "default\t@68\t9\tclaude: tui\t%69\t1234\n" +
		"chrome\t@68\t9\tclaude: tui\t%69\t1234\n" +
		"default\t@3\t2\tname\twith tab\t%4\t99\n" + // a tab in a name: the line is skipped, not misread
		"default\t@5\t4\tbash\t%6\t77\n\n"
	var asked []string
	run := func(argv []string) ([]byte, error) {
		asked = argv
		return []byte(out), nil
	}
	panes, err := ListPanes(run, "/sock")
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(asked[:5], " "); got != "tmux -S /sock list-panes -a" {
		t.Errorf("asked %q", got)
	}
	if len(panes) != 3 {
		t.Fatalf("got %d panes: %+v", len(panes), panes)
	}
	p, ok := Find(panes, "chrome:@68.%69")
	if !ok || p.Session != "chrome" || p.WindowIndex != "9" || p.PID != 1234 || p.Socket != "/sock" {
		t.Errorf("Find: %+v %v", p, ok)
	}
	// A renamed session is still found by its window and pane.
	if p, ok := Find(panes, "gone:@5.%6"); !ok || p.Session != "default" {
		t.Errorf("Find by ids: %+v %v", p, ok)
	}
	for _, ref := range []string{"", "default", "default:@68", "default:@1.%1"} {
		if _, ok := Find(panes, ref); ok {
			t.Errorf("Find(%q) found something", ref)
		}
	}
	p, _ = Find(panes, "chrome:@68.%69")
	if got := p.Label("chrome"); got != "9" {
		t.Errorf("Label in the same session = %q", got)
	}
	if got := p.Label("elsewhere"); got != "chrome:9" {
		t.Errorf("Label from another session = %q", got)
	}
}

func TestAllPanesSkipsADeadServer(t *testing.T) {
	run := func(argv []string) ([]byte, error) {
		if argv[2] == "/dead" {
			return nil, errors.New("no server running")
		}
		return []byte("s\t@1\t1\tw\t%1\t5\n"), nil
	}
	if got := AllPanes(run, []string{"/dead", "/live"}); len(got) != 1 || got[0].Socket != "/live" {
		t.Errorf("AllPanes = %+v", got)
	}
}

func TestNewWindow(t *testing.T) {
	got := NewWindow("/sock", "default", "/src/x", []string{"/usr/bin/claude-profile", "run", "--profile", "default"})
	want := []string{"tmux", "-S", "/sock", "new-window", "-n", "default", "-c", "/src/x", "--", "/usr/bin/claude-profile", "run", "--profile", "default"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("NewWindow = %v", got)
	}
	if got := NewWindow("/sock", "n", "", []string{"x"}); slicesContains(got, "-c") {
		t.Errorf("no directory, but -c given: %v", got)
	}
}

func slicesContains(s []string, v string) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}

func TestGoto(t *testing.T) {
	p := Pane{Socket: "/sock", Session: "chrome", WindowID: "@68", PaneID: "%69"}
	inside := map[string]string{"TMUX": "/sock,1,0", "TMUX_PANE": "%1"}

	cmds, exec := Goto(p, inside, "default", true)
	if exec || len(cmds) != 2 || strings.Join(cmds[0], " ") != "tmux -S /sock select-window -t default:@68" ||
		strings.Join(cmds[1], " ") != "tmux -S /sock select-pane -t %69" {
		t.Errorf("same session: %v %v", cmds, exec)
	}
	cmds, exec = Goto(p, inside, "default", false)
	if exec || strings.Join(cmds[0], " ") != "tmux -S /sock switch-client -t chrome:@68" {
		t.Errorf("another session: %v %v", cmds, exec)
	}
	for _, env := range []map[string]string{{}, {"TMUX": "/other,1,0"}} {
		cmds, exec = Goto(p, env, "", false)
		if !exec || strings.Join(cmds[len(cmds)-1], " ") != "tmux -S /sock attach-session -t chrome" {
			t.Errorf("outside (%v): %v %v", env, cmds, exec)
		}
	}
}
