package prep

import (
	"fmt"
	"slices"
	"strings"

	"github.com/mithro/go-claude-profile/internal/config"
)

// BaseHosts are allowed in every host-limited Chrome (config.BaseHosts).
var BaseHosts = config.BaseHosts

// HostLimit is the switches that let Chrome reach only hosts (and their
// subdomains) and BaseHosts directly; the rest goes to a proxy that does not
// exist. Port 9 is privileged, so no program of the user's can listen there.
// It covers IP addresses, and loopback too. Nil without hosts.
func HostLimit(hosts []string) []string {
	if len(hosts) == 0 {
		return nil
	}
	allowed := []string{"<-loopback>"}
	for _, h := range append(slices.Clone(hosts), BaseHosts...) {
		allowed = append(allowed, h, "*."+h)
	}
	return []string{"--proxy-server=socks5://127.0.0.1:9", "--proxy-bypass-list=" + strings.Join(allowed, ";")}
}

// ChromeArgs is the Chrome command line for user-data-dir dest, without the
// program: window size and position, and the host limit. It never has a
// remote-debugging port, which has no password. With cdp it has
// --remote-debugging-pipe: the DevTools protocol on fds 3 and 4, which only
// the broker in its scope holds. Remote debugging of either kind tells every
// site Chrome is automated: in a CDP Chrome navigator.webdriver is true
// (TestLiveCDP, Chrome 158).
func ChromeArgs(dest string, width, height int, hosts []string, cdp bool) []string {
	args := []string{"--user-data-dir=" + dest, "--profile-directory=Default",
		"--ozone-platform=x11", "--disable-sync", "--allow-browser-signin=false",
		"--no-first-run", "--no-default-browser-check", "--hide-crash-restore-bubble", "--disable-default-apps",
		"--window-position=0,0", fmt.Sprintf("--window-size=%d,%d", width, height)}
	if cdp {
		args = append(args, PipeSwitch)
	}
	return append(args, HostLimit(hosts)...)
}

// PipeSwitch turns on the DevTools protocol over a pipe.
const PipeSwitch = "--remote-debugging-pipe"

// HomeChanged compares the home a running Chrome was started with (its
// https argument, as ChromeArgs' caller appends it) with home, the one
// config.json names now. old is the one it was started with, "" for none.
// Chrome rewrites its command line into one string with spaces between the
// arguments, so the arguments cannot be told apart by what separates them.
// The home is the last one given, so it is what follows the first word
// that starts an https URL (in any case, as config.json accepts it), up to
// a switch Chrome may have added after it; a space in the home is then
// part of it.
func HomeChanged(running []string, home string) (old string, changed bool) {
	line := strings.Join(running, " ")
	for rest := line; rest != ""; {
		rest = strings.TrimLeft(rest, " ")
		if len(rest) >= len("https://") && strings.EqualFold(rest[:len("https://")], "https://") {
			old, _, _ = strings.Cut(rest, " --")
			old = strings.TrimRight(old, " ")
			break
		}
		_, rest, _ = strings.Cut(rest, " ")
	}
	return old, old != home
}

// WrongSetup says why a running Chrome with these arguments cannot be
// reused for dest with hosts, or "". It looks at the real command line,
// not at what was recorded.
func WrongSetup(running []string, dest string, hosts []string, cdp bool) string {
	have := map[string]bool{}
	for _, a := range running {
		for _, w := range strings.Fields(a) {
			have[w] = true
		}
	}
	var missing []string
	for _, a := range ChromeArgs(dest, 1, 1, hosts, cdp) {
		if !strings.HasPrefix(a, "--window-") && !have[a] {
			missing = append(missing, a)
		}
	}
	if len(missing) > 0 {
		slices.Sort(missing)
		return "it runs without " + strings.Join(missing, ", ")
	}
	var extra []string
	want := map[string]bool{}
	for _, a := range HostLimit(hosts) {
		want[a] = true
	}
	for a := range have {
		if (strings.HasPrefix(a, "--remote-debugging") && !(cdp && a == PipeSwitch)) || strings.HasPrefix(a, "--enable-automation") ||
			(strings.HasPrefix(a, "--proxy-") && !want[a]) {
			extra = append(extra, a)
		}
	}
	if len(extra) > 0 {
		slices.Sort(extra)
		return "it runs with " + strings.Join(extra, ", ")
	}
	return ""
}
