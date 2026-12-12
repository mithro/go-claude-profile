package tui

import (
	"strings"

	"github.com/mithro/go-claude-profile/internal/term"
)

// refusal is why an action was not done, and the command line that does it
// all the same, for the person to copy and run elsewhere. The footer's one
// line would cut it off, so it takes as many of the screen's last lines as
// it needs, over what is drawn there, until the next key. Only the end of an
// action the person started brings one up.
//
// It looks like a box, so the keys that close one (closesRefusal) close it
// and do nothing else: one that left the screen as well would take the
// command with it. Any other key acts, and it goes.
type refusal struct {
	reason, command string
}

// closesRefusal reports whether k only closes a refusal that shows. Where
// keys go to something else that is open (a line being typed, a form), they
// are that thing's, and this is not asked.
func closesRefusal(k term.Key) bool {
	return k.Type == term.KeyEsc || k.Type == term.KeyEnter || k.Type == term.KeyRune && k.Rune == 'q'
}

// over draws it on the last of a screen's lines, each w columns wide: the
// reason, and the command under it. With foot, the last line is in use and
// is left as it is. Where there is no room for both, the command comes
// first, and as much of the reason as fits after it.
//
// The command is cut into rows nowhere but at the screen's edge, and nothing
// is put in it: no indent, and no mark where it goes on. The rows that go on
// from the one before are returned, for the terminal to take as one line
// (frame): copied, the command has no line end in it, which a shell would
// run half of it for.
func (r *refusal) over(lines []string, foot bool, w int, style styler) (joined []int) {
	end := len(lines)
	if foot {
		end--
	}
	command := cutRows(term.Printable(r.command), w)
	reason := wrap(term.Printable(r.reason), w-2)
	// The first line, the screen's title, stays where it can.
	room := end - 1
	if len(command) > room {
		room = end
	}
	first := end - len(reason) - len(command)
	at := first + len(reason)
	if left := room - len(command); len(reason) > left {
		at = end - room
		first = at + len(command)
		reason = reason[:max(left, 0)]
		if len(reason) > 0 {
			last := len(reason) - 1
			reason[last] = term.Truncate(reason[last]+"…", w-2)
		}
	} else if at-len(reason) > end-room {
		// What is drawn over is told from it by a rule, where one fits.
		lines[first-1] = strings.Repeat("─", w)
	}
	for i, l := range reason {
		lines[first+i] = term.Fit(" "+l, w)
	}
	for i, l := range command {
		if at+i >= end {
			break
		}
		lines[at+i] = style(term.Fit(l, w))
		if i > 0 {
			joined = append(joined, at+i)
		}
	}
	return joined
}

// cutRows is text cut into rows of w columns, with nothing lost or added.
func cutRows(text string, w int) []string {
	var rows []string
	row := ""
	for _, c := range text {
		if row != "" && term.Width(row+string(c)) > w {
			rows, row = append(rows, row), ""
		}
		row += string(c)
	}
	return append(rows, row)
}
