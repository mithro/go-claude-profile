package cli

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

// A session's ID comes from a registry file and a tmux session's name from
// tmux: either may hold an escape sequence (also the one-character CSI,
// U+009B) or a character that turns the direction of the text after it
// (U+202E: the command the message tells the user to run would be read
// backwards), and an error message or a warning that names one must not
// carry it to the terminal.
func TestErrorsCarryNoControlCharacterToTheTerminal(t *testing.T) {
	f, work := sessionWorld(t)
	id := "evil\x1b[2J\u202eid\u009b\x07"
	f.runOut["tmux -S /sock list-panes"] = "%4:@3:7:490:ma\x1b]0;x\x07in:build\n%1:@1:0:480:main:sh\n"
	f.process(700, 490, "7", "claude")
	f.write(filepath.Join(work, "sessions", "700.json"), `{"pid":700,"sessionId":"evil\u001b[2J\u202eid\u009b\u0007","procStart":"7","tmux":"old:@3.%4","name":"fresh-one","status":"idle"}`, 0o644)
	check := func(what string, want ...string) {
		t.Helper()
		got := f.errb.String()
		for _, w := range want {
			if !strings.Contains(got, w) {
				t.Errorf("%s: no %q in %q", what, w, got)
			}
		}
		if i := strings.IndexFunc(got, func(r rune) bool {
			return r != '\n' && r < 0x20 || r >= 0x7f && r < 0xa0 || // C0, DEL, C1
				r == 0x061c || r == 0x200e || r == 0x200f || r >= 0x202a && r <= 0x202e || r >= 0x2066 && r <= 0x2069
		}); i >= 0 {
			t.Errorf("%s: a control or direction character reaches the terminal: %q", what, got)
		}
		if !strings.HasSuffix(got, "\n") || strings.Count(got, "\n") != 1 {
			t.Errorf("%s: not one line: %q", what, got)
		}
		f.errb.Reset()
	}
	if code := f.run("claude-profile", "resume", "fresh-one"); code != exitFail {
		t.Errorf("resume: exit %d", code)
	}
	check("resume", "session evil?[2J?id?? is already running (tmux window ma?]0;x?in:7)", "goto evil?[2J?id??")

	warn(f.d, "the directory session %s was started in is gone", id)
	check("a warning", "warning: the directory session evil?[2J?id?? was started")

	// Each of the direction characters, in a warning.
	for _, r := range []rune{0x061c, 0x200e, 0x200f, 0x202a, 0x202b, 0x202c, 0x202d, 0x202e, 0x2066, 0x2067, 0x2068, 0x2069} {
		warn(f.d, "a%sb", string(r))
		check(fmt.Sprintf("U+%04X", r), "warning: a?b")
	}
}

// Text that is not ASCII is not what the writer is there for: accents,
// other scripts in both directions and emoji reach the terminal as they
// are.
func TestErrorsKeepOrdinaryText(t *testing.T) {
	f := newFixture(t)
	const text = "~/Büro/naïve café/日本語/한국어/Ελληνικά/שלום/مرحبا/🎉 ✓ → … “x” — ok"
	warn(f.d, "no such directory: %s", text)
	if got, want := f.errb.String(), "claude-profile: warning: no such directory: "+text+"\n"; got != want {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}

// An error of several lines stays several lines.
func TestErrorsKeepTheirLines(t *testing.T) {
	f := newFixture(t)
	warn(f.d, "two\n  lines")
	if got := f.errb.String(); got != "claude-profile: warning: two\n  lines\n" {
		t.Errorf("%q", got)
	}
}
