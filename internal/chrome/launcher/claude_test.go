package launcher

import (
	"errors"
	"strings"
	"testing"
)

// FindClaude looks where Claude Code installs itself: PATH first, then
// the native installer's ~/.local/bin/claude, then a local npm install's
// ~/.claude/local/claude (a non-interactive ssh's PATH often lacks
// ~/.local/bin).
func TestFindClaude(t *testing.T) {
	const home = "/home/u"
	for _, tc := range []struct {
		name   string
		onPath bool
		execs  []string
		want   string
	}{
		{"on PATH", true, []string{home + "/.local/bin/claude"}, "/opt/bin/claude"},
		{"native installer", false, []string{home + "/.local/bin/claude", home + "/.claude/local/claude"}, home + "/.local/bin/claude"},
		{"local npm install", false, []string{home + "/.claude/local/claude"}, home + "/.claude/local/claude"},
		{"nowhere", false, nil, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			look := func(name string) (string, error) {
				if tc.onPath && name == "claude" {
					return "/opt/bin/claude", nil
				}
				return "", errors.New("not found")
			}
			isExec := func(p string) bool {
				for _, e := range tc.execs {
					if e == p {
						return true
					}
				}
				return false
			}
			got, err := FindClaude("claude", home, look, isExec)
			if got != tc.want || (err != nil) != (tc.want == "") {
				t.Fatalf("FindClaude = %q, %v; want %q", got, err, tc.want)
			}
			if err != nil && (!strings.Contains(err.Error(), "~/.local/bin/claude") || !strings.Contains(err.Error(), "~/.claude/local/claude")) {
				t.Errorf("the error does not say where it looked: %v", err)
			}
		})
	}
	// A path given is used as it is, if it is a program.
	if got, err := FindClaude("/x/claude", home, nil, func(p string) bool { return p == "/x/claude" }); got != "/x/claude" || err != nil {
		t.Errorf("a path: %q %v", got, err)
	}
	if _, err := FindClaude("/x/claude", home, nil, func(string) bool { return false }); err == nil {
		t.Error("a path that is not a program was taken")
	}
}

// doctor finds claude off PATH and says where; start runs that claude.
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
	ran := w.exec.Ran[len(w.exec.Ran)-1].Argv
	if ran[0] != local {
		t.Errorf("ran %q, not %s", ran, local)
	}
	if w.l.ClaudeProgram() != local {
		t.Errorf("ClaudeProgram = %q", w.l.ClaudeProgram())
	}
}
