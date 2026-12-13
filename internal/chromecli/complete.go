package chromecli

import (
	"fmt"
	"strings"

	"github.com/mithro/go-claude-profile/internal/chrome/state"
	"github.com/mithro/go-claude-profile/internal/completion"
	"github.com/mithro/go-claude-profile/internal/config"
)

// __complete -- WORDS… is what claude-profile's bash script calls for
// claude-chrome's line: one candidate per line for the last word. It only
// reads config.json, and a failure prints nothing and exits 0: a Tab shows
// no error.
func init() {
	register(command{name: "__complete", run: func(args []string, d Deps) int {
		if len(args) < 3 || args[0] != "--" {
			return exitOK
		}
		words := args[1:]
		for _, c := range completion.Complete(chromeTable(), words, len(words)-1, chromeNames{d: d}) {
			if !strings.ContainsAny(c, "\n\r") {
				fmt.Fprintln(d.Stdout, c)
			}
		}
		return exitOK
	}})
}

// chromeNames gives the Chromes config.json names: the only names the
// commands take (Launcher.chrome).
type chromeNames struct{ d Deps }

func (s chromeNames) Names(k completion.Kind) []string {
	if k != completion.Chrome {
		return nil
	}
	paths, err := state.NewPaths(s.d.Env)
	if err != nil {
		return nil
	}
	cfg, err := config.Load(config.Path(s.d.Env, paths.Home), paths.Home)
	if err != nil {
		return nil
	}
	return cfg.ChromeNames()
}

// chromeTable is claude-chrome's commands for completion: every command
// help lists (not the internal clipbridge, scope-exec and cdp-broker),
// with its flags and what its arguments name. A test holds it to the
// registered commands and their flags.
func chromeTable() completion.Cmd {
	const (
		H = completion.Chrome
		N = completion.None
	)
	b := func(names ...string) completion.Flag { return completion.Flag{Names: names} }
	v := func(k completion.Kind, names ...string) completion.Flag {
		return completion.Flag{Names: names, Value: &completion.Arg{Kind: k}}
	}
	w := func(words []string, names ...string) completion.Flag {
		return completion.Flag{Names: names, Value: &completion.Arg{Kind: completion.Words, Words: words}}
	}
	a := func(kinds ...completion.Kind) []completion.Arg {
		out := make([]completion.Arg, len(kinds))
		for i, k := range kinds {
			out[i] = completion.Arg{Kind: k}
		}
		return out
	}
	return completion.Cmd{Name: toolName, Subs: []completion.Cmd{
		{Name: "adopt", Flags: []completion.Flag{v(N, "--device")}, Args: a(completion.Dir, N)},
		{Name: "cdp", Flags: []completion.Flag{b("--json"), v(N, "--tab"), v(N, "--url-match"), b("--await"), v(N, "--timeout")},
			Args: []completion.Arg{{Kind: H}, {Kind: completion.Words, Words: []string{"tabs", "eval"}}}},
		{Name: "check", Args: a(H)},
		{Name: "click", Flags: []completion.Flag{w([]string{"1", "2", "3", "4", "5"}, "--button"), b("--window")}, Args: a(H)},
		{Name: "close-chrome", Flags: []completion.Flag{v(completion.Dir, "--dir")}, Args: a(H)},
		{Name: "doctor"},
		{Name: "guard"},
		{Name: "help"},
		{Name: "key", Args: a(H)},
		{Name: "list", Flags: []completion.Flag{b("--json")}},
		{Name: "release", Args: a(H)},
		{Name: "screenshot", Flags: []completion.Flag{b("--window"), v(completion.File, "-o")}, Args: a(H)},
		{Name: "setup", Flags: []completion.Flag{b("--forget")}, Args: a(H)},
		{Name: "start", Flags: []completion.Flag{b("--fresh"), v(N, "--profile"), b("--seed-colour"), v(N, "--timeout"),
			v(N, "--purpose"), v(N, "--hosts"), v(N, "--home")}, Args: a(H)},
		{Name: "status", Args: a(H)},
		{Name: "stop", Args: a(H)},
		{Name: "stop-display"},
		{Name: "type", Args: a(H)},
		{Name: "version"},
		{Name: "windows", Flags: []completion.Flag{b("--all")}, Args: a(H)},
		{Name: "x", Args: a(H)},
	}}
}
