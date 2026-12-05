package launcher

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// claudeHomes are where Claude Code installs itself under the home
// directory, after PATH: the native installer's ~/.local/bin/claude and a
// local npm install's ~/.claude/local/claude. A non-interactive ssh's
// PATH often lacks ~/.local/bin.
var claudeHomes = []string{".local/bin/claude", ".claude/local/claude"}

// FindClaude finds the claude program name: a path as it is, otherwise
// on PATH (lookPath), then in the places under home where Claude Code
// installs itself.
func FindClaude(name, home string, lookPath func(string) (string, error), isExec func(string) bool) (string, error) {
	if strings.Contains(name, "/") {
		if isExec(name) {
			return name, nil
		}
		return "", fmt.Errorf("%s is not a program", name)
	}
	if p, err := lookPath(name); err == nil {
		return p, nil
	}
	var tried []string
	if name == "claude" && home != "" {
		for _, rel := range claudeHomes {
			if p := filepath.Join(home, rel); isExec(p) {
				return p, nil
			}
			tried = append(tried, "~/"+rel)
		}
	}
	if len(tried) == 0 {
		return "", fmt.Errorf("%s is not on PATH", name)
	}
	return "", fmt.Errorf("%s is not on PATH, nor at %s", name, strings.Join(tried, " or "))
}

// isExecutable says whether p is a regular file someone may run.
func isExecutable(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.Mode().IsRegular() && fi.Mode().Perm()&0o111 != 0
}

// findClaude is FindClaude for l.Claude.
func (l *Launcher) findClaude() (string, error) {
	return FindClaude(l.Claude, l.Paths.Home, l.Exec.LookPath, l.IsExec)
}

// ClaudeProgram is the claude program to run: where findClaude found it,
// or l.Claude as it is (whose run then fails) when it found none.
func (l *Launcher) ClaudeProgram() string {
	if p, err := l.findClaude(); err == nil {
		return p
	}
	return l.Claude
}
