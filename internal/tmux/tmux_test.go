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

// TMUX is SOCKET,PID,SESSION: it is read from the right, so a socket
// whose path has a comma in it is whole.
func TestServer(t *testing.T) {
	for v, want := range map[string]struct {
		socket string
		pid    int
	}{
		"/tmp/tmux-1000/main,2542,0":   {"/tmp/tmux-1000/main", 2542},
		"/home/u/a,b/tmux.sock,2542,3": {"/home/u/a,b/tmux.sock", 2542},
		"/sock,x,0":                    {"/sock", 0},
		"/sock":                        {"/sock", 0},
	} {
		s, pid, ok := Server(map[string]string{"TMUX": v})
		if !ok || s != want.socket || pid != want.pid {
			t.Errorf("Server(%q) = %q %d %v, want %q %d", v, s, pid, ok, want.socket, want.pid)
		}
		if s, _, _ := Current(map[string]string{"TMUX": v}); s != want.socket {
			t.Errorf("Current(%q) socket = %q, want %q", v, s, want.socket)
		}
	}
	if _, _, ok := Server(map[string]string{}); ok {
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
	out := "%69:@68:9:1234:default:claude: tui\n" + // a colon in a window's name
		"%69:@68:9:1234:chrome:claude: tui\n" +
		"default_@3_2_name_%4_99\n" + // not this format: the line is skipped, not misread
		"%6:@5:4:77:default:bash\n\n"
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
	p, ok := Find(panes, "chrome:@68.%69", nil)
	if !ok || p.Session != "chrome" || p.WindowIndex != "9" || p.PID != 1234 || p.Socket != "/sock" {
		t.Errorf("Find: %+v %v", p, ok)
	}
	// A renamed session is still found by its window and pane.
	if p, ok := Find(panes, "gone:@5.%6", nil); !ok || p.Session != "default" {
		t.Errorf("Find by ids: %+v %v", p, ok)
	}
	for _, ref := range []string{"", "default", "default:@68", "default:@1.%1"} {
		if _, ok := Find(panes, ref, nil); ok {
			t.Errorf("Find(%q) found something", ref)
		}
	}
	p, _ = Find(panes, "chrome:@68.%69", nil)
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
		return []byte("%1:@1:1:5:s:w\n"), nil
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

// Window and pane IDs are counted by each server for itself: the same
// "@3.%5" on two servers is two unrelated panes.
func TestFindTakesThePaneTheSessionRunsIn(t *testing.T) {
	onB := Pane{Socket: "/B", Session: "other", WindowID: "@3", PaneID: "%5", PID: 20}
	onA := Pane{Socket: "/A", Session: "renamed", WindowID: "@3", PaneID: "%5", PID: 10}
	panes := []Pane{onB, onA}
	holdsA := func(p Pane) bool { return p.PID == 10 }
	none := func(Pane) bool { return false }
	if p, ok := Find(panes, "main:@3.%5", holdsA); !ok || p.Socket != "/A" {
		t.Errorf("a renamed session: %+v %v, want the pane on /A", p, ok)
	}
	if p, ok := Find(panes, "main:@3.%5", none); ok {
		t.Errorf("a pane the session does not run in, in a tmux session of another name, was taken: %+v", p)
	}
	// Two servers with a tmux session of the same name.
	sameB := Pane{Socket: "/B", Session: "main", WindowID: "@3", PaneID: "%5", PID: 20}
	sameA := Pane{Socket: "/A", Session: "main", WindowID: "@3", PaneID: "%5", PID: 10}
	if p, ok := Find([]Pane{sameB, sameA}, "main:@3.%5", holdsA); !ok || p.Socket != "/A" {
		t.Errorf("the same name on two servers: %+v %v, want the pane on /A", p, ok)
	}
}

// The server a session runs on may not be among those listed (its socket
// is somewhere else, or it did not answer). Another server's tmux session
// of the same name, with a window and a pane of the same small numbers,
// is then not the session's pane: the name says nothing about the server.
func TestFindTakesNoPaneOnTheNamesWordAlone(t *testing.T) {
	wrong := Pane{Socket: "/B", Session: "main", WindowID: "@3", PaneID: "%5", PID: 20}
	none := func(Pane) bool { return false }
	if p, ok := Find([]Pane{wrong}, "main:@3.%5", none); ok {
		t.Errorf("a pane the session's process is not in was taken for its name: %+v", p)
	}
	// The name still says which to ask about first, and which to take
	// when nothing can be asked.
	right := Pane{Socket: "/A", Session: "main", WindowID: "@3", PaneID: "%5", PID: 10}
	renamed := Pane{Socket: "/C", Session: "was-main", WindowID: "@3", PaneID: "%5", PID: 30}
	var asked []string
	both := func(p Pane) bool {
		asked = append(asked, p.Socket)
		return p.PID != 20
	}
	if p, ok := Find([]Pane{renamed, wrong, right}, "main:@3.%5", both); !ok || p.Socket != "/A" || strings.Join(asked, " ") != "/B /A" {
		t.Errorf("got %+v %v after asking about %v, want the pane on /A after /B", p, ok, asked)
	}
	if p, ok := Find([]Pane{renamed, wrong, right}, "main:@3.%5", nil); !ok || p.Socket != "/B" {
		t.Errorf("with nothing to ask: %+v %v, want the first pane of that name", p, ok)
	}
}
