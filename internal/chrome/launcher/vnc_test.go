package launcher

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/mithro/go-claude-profile/internal/chrome/display"
	"github.com/mithro/go-claude-profile/internal/chrome/state"
	"github.com/mithro/go-claude-profile/internal/config"
)

// A Chrome on claude-chrome's own VNC display gets what one in a Xephyr
// gets (scope, filtered bus, logout guard), without a clipboard bridge,
// and its NEEDS USER names the way in: an ssh tunnel and a viewer, with the
// password left in its file.
func TestVNCMode(t *testing.T) {
	w := newWorld(t)
	w.l.Cfg.Display.Mode = config.DisplayVNC
	err := w.start("chat", CreateOptions{})
	if ExitCode(err) != 2 {
		t.Fatalf("%v", err)
	}
	pwf := w.l.Disp.PasswordFile()
	for _, want := range []string{"NEEDS USER: chat on DISPLAY=:50", "ssh -L 5950:" + w.l.Disp.VNCSocket() + " testhost",
		"vncviewer localhost::5950", "ssh testhost cat " + pwf} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("%q not in %s", want, err)
		}
	}
	data, rerr := os.ReadFile(pwf)
	if rerr != nil {
		t.Fatal(rerr)
	}
	if pw := string(display.DeobfuscatePassword(data)); strings.Contains(err.Error()+w.out.String()+w.err.String(), pw) {
		t.Error("the password was shown")
	}
	var progs []string
	for _, s := range w.exec.Spawned {
		for _, p := range []string{"Xtigervnc", "openbox", "clipbridge", "Xephyr", "scope-exec"} {
			if slices.Contains(s.Cmd.Argv, p) {
				progs = append(progs, p)
			}
		}
	}
	if !slices.Equal(progs, []string{"Xtigervnc", "openbox", "scope-exec"}) {
		t.Errorf("spawned %v", progs)
	}
	ch := w.chromeSpawns()[0].Cmd
	if !slices.Contains(ch.Env, "DISPLAY=:50") || !slices.Contains(ch.Argv, "--bus") {
		t.Errorf("Chrome %v %v", ch.Argv, ch.Env)
	}
	g := w.guardRuns()
	if len(g) == 0 || !slices.ContainsFunc(g[0], func(a string) bool {
		return strings.HasPrefix(a, "After=") && strings.Contains(a, "vnc-test.scope")
	}) {
		t.Errorf("guard %v", g)
	}

	w.out.Reset()
	w.l.Status("")
	if out := w.out.String(); !strings.Contains(out, "display :50 VNC running (socket "+w.l.Disp.VNCSocket()+"), window manager running") {
		t.Errorf("%s", out)
	}

	if err := w.l.StopDisplay(); err != nil {
		t.Fatal(err)
	}
	if _, ok := w.l.Disp.ServerDisplay(); ok {
		t.Error("display left")
	}
	if st, _ := state.Load(w.l.Paths.DisplayDir()); st != nil {
		t.Errorf("state left %+v", st)
	}
	if _, err := os.Stat(pwf); !os.IsNotExist(err) {
		t.Errorf("password file left: %v", err)
	}
	if err := w.l.StopDisplay(); ExitCode(err) != 1 {
		t.Errorf("%v", err)
	}
}
