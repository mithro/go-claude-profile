package cli

import (
	"path/filepath"
	"strings"
	"testing"
)

// A session's ID comes from a registry file and a tmux session's name from
// tmux: either may hold an escape sequence, and an error message or a
// warning that names one must not carry it to the terminal.
func TestErrorsCarryNoControlCharacterToTheTerminal(t *testing.T) {
	f, work := sessionWorld(t)
	id := "evil\x1b[2Jid\x07"
	f.runOut["tmux -S /sock list-panes"] = "%4:@3:7:490:ma\x1b]0;x\x07in:build\n%1:@1:0:480:main:sh\n"
	f.process(490, 1, "3", "bash")
	f.process(700, 490, "7", "claude")
	f.write(filepath.Join(work, "sessions", "700.json"), `{"pid":700,"sessionId":"evil\u001b[2Jid\u0007","procStart":"7","tmux":"old:@3.%4","name":"fresh-one","status":"idle"}`, 0o644)
	check := func(what string, want ...string) {
		t.Helper()
		got := f.errb.String()
		for _, w := range want {
			if !strings.Contains(got, w) {
				t.Errorf("%s: no %q in %q", what, w, got)
			}
		}
		if i := strings.IndexFunc(got, func(r rune) bool { return r != '\n' && r < 0x20 || r == 0x7f }); i >= 0 {
			t.Errorf("%s: a control character reaches the terminal: %q", what, got)
		}
		if !strings.HasSuffix(got, "\n") || strings.Count(got, "\n") != 1 {
			t.Errorf("%s: not one line: %q", what, got)
		}
		f.errb.Reset()
	}
	if code := f.run("claude-profile", "resume", "fresh-one"); code != exitFail {
		t.Errorf("resume: exit %d", code)
	}
	check("resume", "session evil?[2Jid? is already running (tmux window ma?]0;x?in:7)", "goto evil?[2Jid?")

	warn(f.d, "the directory session %s was started in is gone", id)
	check("a warning", "warning: the directory session evil?[2Jid? was started")
}

// An error of several lines stays several lines.
func TestErrorsKeepTheirLines(t *testing.T) {
	f := newFixture(t)
	warn(f.d, "two\n  lines")
	if got := f.errb.String(); got != "claude-profile: warning: two\n  lines\n" {
		t.Errorf("%q", got)
	}
}
