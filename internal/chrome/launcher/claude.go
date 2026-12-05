package launcher

import (
	"fmt"
	"strings"

	"github.com/mithro/go-claude-profile/internal/launch"
)

// findClaude finds the claude program: l.Claude if it is a path,
// otherwise as claude-profile does (launch.FindClaude) on the caller's
// PATH, then where Claude Code installs itself under the home directory,
// passing over a claude that is really claude-profile.
func (l *Launcher) findClaude() (string, error) {
	if strings.Contains(l.Claude, "/") {
		if l.IsExec(l.Claude) {
			return l.Claude, nil
		}
		return "", fmt.Errorf("%s is not a program", l.Claude)
	}
	return launch.FindClaude(l.Env["PATH"], l.Paths.Home, l.IsExec, launch.IsClaudeProfile)
}

// ClaudeProgram is the claude program to run: where findClaude found it,
// or l.Claude as it is (whose run then fails) when it found none.
func (l *Launcher) ClaudeProgram() string {
	if p, err := l.findClaude(); err == nil {
		return p
	}
	return l.Claude
}
