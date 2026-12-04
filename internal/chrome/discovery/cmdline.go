package discovery

import (
	"os"
	"path/filepath"
	"strings"
)

// ParseCmdline reads /proc/<pid>/cmdline: whether the process is a browser
// rather than one of its children (no --type= option), and its --option=value
// arguments.
//
// A real argv is NUL separated. Chrome usually rewrites its command line with
// spaces instead (the browser as well as its children); that form is cut
// before each " --option", so a value keeps its own spaces but also swallows
// any positional argument after it, such as a URL. Two values are repaired:
// the port is cut back to its digits, and --user-data-dir drops trailing
// words until what is left is a directory. A relative --user-data-dir is
// taken from cwd, the browser's working directory.
func ParseCmdline(raw, cwd string) (isBrowser bool, opts map[string]string) {
	raw = strings.TrimRight(raw, "\x00")
	spaced := !strings.Contains(raw, "\x00")
	var args []string
	if spaced {
		args = splitBeforeOptions(raw)
	} else {
		args = strings.Split(raw, "\x00")
	}
	opts = map[string]string{}
	for _, a := range args {
		if k, v, ok := strings.Cut(a, "="); ok && strings.HasPrefix(a, "--") {
			opts[k] = v
		}
	}
	if port, ok := opts["--remote-debugging-port"]; ok {
		opts["--remote-debugging-port"] = leadingDigits(port)
	}
	if udd := opts["--user-data-dir"]; udd != "" {
		candidates := []string{udd}
		if spaced {
			words := strings.Split(udd, " ")
			candidates = candidates[:0]
			for n := len(words); n > 0; n-- {
				candidates = append(candidates, strings.Join(words[:n], " "))
			}
		}
		for i, c := range candidates {
			if !filepath.IsAbs(c) {
				candidates[i] = filepath.Join(cwd, c)
			}
		}
		opts["--user-data-dir"] = candidates[0]
		for _, c := range candidates {
			if st, err := os.Stat(c); err == nil && st.IsDir() {
				opts["--user-data-dir"] = c
				break
			}
		}
	}
	_, child := opts["--type"]
	return !child, opts
}

// splitBeforeOptions splits s at every run of spaces followed by "--".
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
		if strings.HasPrefix(s[j:], "--") {
			parts = append(parts, s[start:i])
			start = j
		}
		i = j - 1
	}
	return append(parts, s[start:])
}

func leadingDigits(s string) string {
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
// overruns it); then this tool's own home and config home from r are used,
// which is right for a browser of the same user.
func DefaultUserDataDir(exe string, env map[string]string, r Roots) string {
	for _, d := range defaultDirs {
		if !strings.HasPrefix(exe, d.prefix) {
			continue
		}
		if d.base == "config" {
			return filepath.Join(configHome(env, r), d.rel)
		}
		// A snap sees a private $HOME; these name the directories it really uses.
		if c := env["SNAP_USER_COMMON"]; c != "" {
			return filepath.Join(c, filepath.Base(d.rel))
		}
		home := env["SNAP_REAL_HOME"]
		if home == "" {
			home = r.Home
		}
		return filepath.Join(home, d.rel)
	}
	return ""
}

func configHome(env map[string]string, r Roots) string {
	if c := env["XDG_CONFIG_HOME"]; c != "" {
		return c
	}
	if h := env["HOME"]; h != "" {
		return filepath.Join(h, ".config")
	}
	return r.ConfigHome
}
