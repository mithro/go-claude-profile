package chromeproc

import (
	"os"
	"path/filepath"
	"strings"
)

// Cmdline is a parsed /proc/<pid>/cmdline.
type Cmdline struct {
	// Argv0 is the first argument: the program as it was started.
	Argv0 string
	// Browser is whether the process is a browser rather than one of its
	// children: it has no --type= option.
	Browser bool
	// Opts are its --option=value arguments, keyed "--option"; Chrome also
	// takes -option=value, which is keyed the same way. Nothing after a bare
	// "--" is an option: Chrome takes the rest as URLs.
	Opts map[string]string
	// Spaced is whether the command line was rewritten with spaces.
	Spaced bool
}

// ParseCmdline parses /proc/<pid>/cmdline. It does not touch the filesystem.
//
// A real argv is NUL separated. Chrome usually rewrites its command line with
// spaces instead (the browser as well as its children); that form is cut
// before each " --option", so a value keeps its own spaces but also swallows
// any positional argument after it, such as a URL. The port is cut back to
// its digits here; ResolveUserDataDir repairs --user-data-dir.
func ParseCmdline(raw string) Cmdline {
	raw = strings.TrimRight(raw, "\x00")
	c := Cmdline{Spaced: !strings.Contains(raw, "\x00"), Opts: map[string]string{}}
	var args []string
	if c.Spaced {
		args = splitBeforeOptions(raw)
	} else {
		args = strings.Split(raw, "\x00")
	}
	if len(args) > 0 {
		c.Argv0 = args[0]
		if c.Spaced {
			// A rewritten command line has lost where the program's own
			// name ended; its first word is the best guess.
			c.Argv0, _, _ = strings.Cut(c.Argv0, " ")
		}
		args = args[1:]
	}
	for _, a := range args {
		if a == "--" || strings.HasPrefix(a, "-- ") {
			break
		}
		k, v, ok := strings.Cut(a, "=")
		if !ok || !strings.HasPrefix(k, "-") || k == "-" || k == "--" {
			continue
		}
		if !strings.HasPrefix(k, "--") {
			k = "-" + k
		}
		c.Opts[k] = v
	}
	if port, ok := c.Opts["--remote-debugging-port"]; ok {
		c.Opts["--remote-debugging-port"] = LeadingDigits(port)
	}
	_, child := c.Opts["--type"]
	c.Browser = !child
	return c
}

// maxCandidates bounds how many shorter forms of a space separated
// --user-data-dir are looked for on disk.
const maxCandidates = 64

// pathMax is Linux's PATH_MAX: no longer path names a directory.
const pathMax = 4096

// ResolveUserDataDir is c's --user-data-dir ("" when it has none), repaired
// by looking at the filesystem: from a space separated command line, trailing
// words are dropped until what is left is a directory (at most maxCandidates
// tries; the whole value when none is). A relative directory is taken from
// cwd, the browser's working directory, when that is known.
func ResolveUserDataDir(c Cmdline, cwd string) string {
	return resolveUserDataDir(c.Opts["--user-data-dir"], c.Spaced, cwd, isDirectory)
}

func isDirectory(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.IsDir()
}

func resolveUserDataDir(value string, spaced bool, cwd string, isDir func(string) bool) string {
	if value == "" {
		return ""
	}
	abs := func(p string) string {
		if filepath.IsAbs(p) || cwd == "" {
			return p
		}
		return filepath.Join(cwd, p)
	}
	if !spaced {
		return abs(value)
	}
	cand := value
	// Words past PATH_MAX cannot be part of the directory's name.
	for len(cand) > pathMax {
		i := strings.LastIndexByte(cand[:pathMax+1], ' ')
		if i <= 0 {
			return abs(value)
		}
		cand = cand[:i]
	}
	for n := 0; n < maxCandidates; n++ {
		if p := abs(cand); isDir(p) {
			return p
		}
		i := strings.LastIndexByte(cand, ' ')
		if i <= 0 {
			break
		}
		cand = cand[:i]
	}
	return abs(value)
}

// singleDash are the switches also looked for in their -switch= form in a
// space separated command line. Only these: a run of spaces followed by
// any "-" is too common inside a value.
var singleDash = []string{"-type=", "-user-data-dir=", "-remote-debugging-port="}

func optionAt(s string) bool {
	if strings.HasPrefix(s, "--") {
		return true
	}
	for _, p := range singleDash {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}

// splitBeforeOptions splits s at every run of spaces followed by "--" or by
// one of singleDash.
func splitBeforeOptions(s string) []string {
	var parts []string
	start := 0
	for i := 0; i < len(s); i++ {
		if s[i] != ' ' {
			continue
		}
		j := i
		for j < len(s) && s[j] == ' ' {
			j++
		}
		if optionAt(s[j:]) {
			parts = append(parts, s[start:i])
			start = j
		}
		i = j - 1
	}
	return append(parts, s[start:])
}

// LeadingDigits is the run of ASCII digits s starts with.
func LeadingDigits(s string) string {
	n := 0
	for n < len(s) && s[n] >= '0' && s[n] <= '9' {
		n++
	}
	return s[:n]
}

// defaultDirs is where a browser keeps its profiles when started without
// --user-data-dir: executable path prefix, base ("config": the config home;
// "home": the home directory) and the directory below it.
var defaultDirs = []struct{ prefix, base, rel string }{
	{"/opt/google/chrome/", "config", "google-chrome"},
	{"/opt/google/chrome-beta/", "config", "google-chrome-beta"},
	{"/opt/google/chrome-unstable/", "config", "google-chrome-unstable"},
	{"/opt/google/chrome-canary/", "config", "google-chrome-canary"},
	{"/usr/lib/chromium/", "config", "chromium"},
	{"/usr/lib/chromium-browser/", "config", "chromium"},
	{"/snap/chromium/", "home", "snap/chromium/common/chromium"},
}

// DefaultUserDataDir is the directory a browser run from exe uses without
// --user-data-dir, given its environment env, or "" when not known. A
// browser's environment usually reads empty (Chrome's rewritten command line
// overruns it); then this tool's own home and config home are used, which is
// right for a browser of the same user.
func DefaultUserDataDir(exe string, env map[string]string, home, configHome string) string {
	for _, d := range defaultDirs {
		if !strings.HasPrefix(exe, d.prefix) {
			continue
		}
		if d.base == "config" {
			return filepath.Join(configDir(env, configHome), d.rel)
		}
		// A snap sees a private $HOME; these name the directories it really uses.
		if c := env["SNAP_USER_COMMON"]; c != "" {
			return filepath.Join(c, filepath.Base(d.rel))
		}
		h := env["SNAP_REAL_HOME"]
		if h == "" {
			h = home
		}
		return filepath.Join(h, d.rel)
	}
	return ""
}

// configDir is the config home of a browser whose environment is env. A
// relative XDG_CONFIG_HOME is not ignored here, unlike in this tool's own
// directories (xdg.Dir): this is the browser's view, and Chrome uses the
// value as it is (base/nix/xdg_util.cc, GetXDGDirectory, tests only for an
// empty one).
func configDir(env map[string]string, configHome string) string {
	if c := env["XDG_CONFIG_HOME"]; c != "" {
		return c
	}
	if h := env["HOME"]; h != "" {
		return filepath.Join(h, ".config")
	}
	return configHome
}
