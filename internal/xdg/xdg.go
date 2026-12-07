// Package xdg reads the XDG base-directory variables from an environment.
package xdg

import "path/filepath"

// Dir is the directory the variable name gives in env, and dflt when the
// variable is unset, empty or not an absolute path. The XDG Base Directory
// specification: "All paths set in these environment variables must be
// absolute. If an implementation encounters a relative path in any of
// these variables it should consider the path invalid and ignore it." A
// relative one would otherwise name a different directory each time the
// program changes directory, and put its files in whatever project it was
// run from. For a variable without a default (XDG_RUNTIME_DIR) pass what
// the caller does without it, "" where that is nothing.
func Dir(env map[string]string, name, dflt string) string {
	if v := env[name]; filepath.IsAbs(v) {
		return v
	}
	return dflt
}
