package launcher

import (
	"strings"
	"testing"
)

// doctor finds claude off PATH and says where; claude-chrome runs that
// claude itself.
func TestClaudeOffPath(t *testing.T) {
	w := doctorWorld(t, "no")
	w.exec.Missing = append(w.exec.Missing, "claude")
	local := w.l.Paths.Home + "/.local/bin/claude"
	w.l.IsExec = func(p string) bool { return p == local }
	out, code := w.doctor(nil)
	if code != 0 || !strings.Contains(out, "claude    ok       "+local) {
		t.Errorf("exit %d\n%s", code, out)
	}
	w.account = "a@example.com"
	if got, err := w.l.SessionAccount(); err != nil || got != "a@example.com" {
		t.Fatalf("SessionAccount: %q %v", got, err)
	}
	if ran := w.exec.Ran[len(w.exec.Ran)-1].Argv; ran[0] != local {
		t.Errorf("ran %q, not %s", ran, local)
	}
	if w.l.ClaudeProgram() != local {
		t.Errorf("ClaudeProgram = %q", w.l.ClaudeProgram())
	}
}

// On PATH, doctor names the claude it found there.
func TestClaudeOnPath(t *testing.T) {
	w := doctorWorld(t, "no")
	if out, _ := w.doctor(nil); !strings.Contains(out, "claude    ok       /usr/bin/claude") {
		t.Errorf("%s", out)
	}
}
