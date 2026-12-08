package sessions

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// deletedSuffix is what the kernel puts after the name of a file that has
// been removed, in a /proc/<pid>/exe link.
const deletedSuffix = " (deleted)"

// VersionOf is the Claude Code version a file is, when it is one of the
// native installer's: <somewhere>/versions/<version> (the installer links
// ~/.local/bin/claude to ~/.local/share/claude/versions/<version>). A
// deleted file's " (deleted)" is ignored. "" for any other file.
func VersionOf(path string) string {
	path = strings.TrimSuffix(path, deletedSuffix)
	if path == "" || filepath.Base(filepath.Dir(path)) != "versions" {
		return ""
	}
	v := filepath.Base(path)
	// A version starts with a digit: the installer's partial downloads
	// and other files in the directory do not.
	if v == "" || v[0] < '0' || v[0] > '9' {
		return ""
	}
	return v
}

// runningBinary reads /proc/<pid>/exe: the version of the file the
// process runs, when it is one of the native installer's, and whether that
// file has been deleted. Only an installer's file can be a deleted Claude
// Code: node replaced by an upgrade of node is not one. Nothing when the
// link cannot be read.
func runningBinary(procRoot string, pid int) (version string, deleted bool) {
	target, err := os.Readlink(filepath.Join(procRoot, strconv.Itoa(pid), "exe"))
	if err != nil {
		return "", false
	}
	version = VersionOf(target)
	return version, version != "" && strings.HasSuffix(target, deletedSuffix)
}

// OnOldVersion reports whether a running session runs another Claude Code
// than the installed one: the file it runs has been deleted (an update
// removed it), or its version is not installed ("" when that is unknown).
// Only /restart in the session, or a new one, changes that.
func (s Session) OnOldVersion(installed string) bool {
	if s.State != Running {
		return false
	}
	return s.BinaryDeleted || (installed != "" && s.Version != "" && s.Version != installed)
}
