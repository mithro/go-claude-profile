package monitor

import "fmt"

// OldVersions counts the running sessions on another Claude Code than the
// installed one (Session.Outdated), and those of them whose file has been
// deleted.
func (s Snapshot) OldVersions() (outdated, deleted int) {
	for _, x := range s.Sessions {
		if x.Outdated {
			outdated++
		}
		if x.Outdated && x.BinaryDeleted {
			deleted++
		}
	}
	return outdated, deleted
}

// RestartNote says how many sessions run an old Claude Code and how one is
// brought up to date: Claude Code's own /restart, typed in it, which keeps
// the session. claude-profile restarts nothing itself. "" when none does.
func (s Snapshot) RestartNote() string {
	outdated, deleted := s.OldVersions()
	if outdated == 0 {
		return ""
	}
	what, in := "1 session runs", "it"
	if outdated > 1 {
		what, in = fmt.Sprintf("%d sessions run", outdated), "each"
	}
	note := what + " an old Claude Code"
	if deleted > 0 {
		note += fmt.Sprintf(" (%d deleted)", deleted)
	}
	to := ""
	if s.Installed != "" {
		to = " on " + s.Installed
	}
	return note + ": type /restart in " + in + " to start it again" + to + ", keeping the conversation"
}
