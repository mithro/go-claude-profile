package cli

import (
	_ "embed"
	"fmt"
	"slices"
	"strings"

	colourpkg "github.com/mithro/go-claude-profile/internal/colour"
	"github.com/mithro/go-claude-profile/internal/completion"
	"github.com/mithro/go-claude-profile/internal/profile"
	"github.com/mithro/go-claude-profile/internal/resume"
	"github.com/mithro/go-claude-profile/internal/slice"
	"github.com/mithro/go-claude-profile/internal/usage"
)

// The hidden commands behind tab completion. __complete is what the bash
// script (completion bash) calls with the words on the line, the last one
// being the word typed; it answers one candidate per line. It only reads,
// and a failure prints nothing and exits 0: a Tab shows no error.
func init() {
	register(command{"__complete", "", cmdComplete})
	register(command{"__complete-launcher", "", cmdCompleteLauncher})
}

func cmdComplete(args []string, d Deps) int {
	words, ok := completeWords(args)
	if !ok {
		return exitOK
	}
	src := newLiveSource(d, "")
	src.words = words
	printCandidates(d, completion.Complete(profileTable(), words, len(words)-1, src))
	return exitOK
}

// cmdCompleteLauncher is __complete-launcher NAME -- WORDS…: the
// completion of a launcher's line (claude, cc, claude-XXX), which is
// Claude's own. It is asked by claude-profile's name, never the
// launcher's, which would start Claude. NAME says whose sessions --resume
// offers: XXX's for claude-XXX, every profile's for any other name.
func cmdCompleteLauncher(args []string, d Deps) int {
	if len(args) < 1 {
		return exitOK
	}
	words, ok := completeWords(args[1:])
	if !ok {
		return exitOK
	}
	src := newLiveSource(d, "")
	if xxx, named := strings.CutPrefix(args[0], launcherPrefix); named {
		src.only, src.named = xxx, true
	}
	printCandidates(d, completion.Complete(claudeTable(), words, len(words)-1, src))
	return exitOK
}

// completeWords are the words after the -- that __complete takes: the
// program, then the words typed, the last being the one completed.
func completeWords(args []string) ([]string, bool) {
	if len(args) < 3 || args[0] != "--" {
		return nil, false
	}
	return args[1:], true
}

func printCandidates(d Deps, cands []string) {
	for _, c := range cands {
		if !strings.ContainsAny(c, "\n\r") {
			fmt.Fprintln(d.Stdout, c)
		}
	}
}

// liveSource gives the names that change from what is on disk, read once
// when first asked for. A config.json that does not load gives no names:
// commands and flags still complete. With only set, sessions are those of
// that profile alone (a claude-XXX launcher's).
type liveSource struct {
	d      Deps
	only   string
	named  bool     // only is set (claude-XXX)
	words  []string // the line, for what a name depends on (listedFiles)
	loaded bool
	w      *world
}

func newLiveSource(d Deps, only string) *liveSource {
	d.oldFile = nil // a Tab shows no warning
	return &liveSource{d: d, only: only}
}

func (s *liveSource) world() *world {
	if !s.loaded {
		s.loaded = true
		if w, err := load(s.d); err == nil {
			s.w = w
		}
	}
	return s.w
}

func (s *liveSource) Names(k completion.Kind) []string {
	w := s.world()
	if w == nil {
		return nil
	}
	switch k {
	case completion.Profile:
		return profileNames(w.profiles)
	case completion.Config:
		return w.cfg.ConfigNames()
	case completion.Account:
		var out []string
		for _, p := range w.profiles {
			out = append(out, p.Account)
		}
		return append(out, w.cfg.AccountEmails()...)
	case completion.Session:
		owner := ""
		if s.named {
			p, ok := profile.Find(w.profiles, s.only)
			if !ok {
				return nil // a launcher of no profile: it has no sessions
			}
			owner = p.Name
		}
		var out []string
		for _, r := range resume.Refs(w.profiles) {
			if owner == "" || r.Profile == owner {
				out = append(out, r.ID)
				out = append(out, r.Names...)
			}
		}
		return out
	case completion.Chrome:
		return w.cfg.ChromeNames()
	case completion.ListedFile:
		return listedFiles(w, s.words)
	}
	return nil
}

// listedFiles are the files import's --file takes, as the lists write them:
// those of the profile of --for when that is on the line, else those of
// every profile, as PROFILE itself is only typed after the flags.
func listedFiles(w *world, words []string) []string {
	ps := usableProfiles(w.profiles)
	for i, word := range words[:max(0, len(words)-1)] {
		name, isFor := strings.CutPrefix(word, "--for=")
		if word == "--for" && i+2 < len(words) {
			name, isFor = words[i+1], true
		}
		if !isFor {
			continue
		}
		p, ok := profile.Find(ps, name)
		if !ok {
			return nil
		}
		ps = []profile.Profile{p}
		break
	}
	var out []string
	for _, p := range ps {
		lists := w.cfg.ListsFor(p.Name, "")
		out = append(append(out, lists.Settings...), lists.Global...)
	}
	return out
}

// Shorthands for the tables.
func boolFlag(names ...string) completion.Flag { return completion.Flag{Names: names} }

func valueFlag(k completion.Kind, names ...string) completion.Flag {
	return completion.Flag{Names: names, Value: &completion.Arg{Kind: k}}
}

func wordsFlag(words []string, names ...string) completion.Flag {
	return completion.Flag{Names: names, Value: &completion.Arg{Kind: completion.Words, Words: words}}
}

func argsOf(kinds ...completion.Kind) []completion.Arg {
	out := make([]completion.Arg, len(kinds))
	for i, k := range kinds {
		out[i] = completion.Arg{Kind: k}
	}
	return out
}

func restOf(k completion.Kind) *completion.Arg { return &completion.Arg{Kind: k} }

// profileTable is claude-profile's commands for completion: every command
// help lists, with its flags and what its arguments name. Those whose flags
// are parsed by Go's flag package take them only before their first
// argument (FlagsFirst); colour and new take them anywhere. color, the other
// spelling of colour, is completed but not offered. A test holds it to the
// registered commands and their flags.
func profileTable() completion.Cmd {
	const (
		P = completion.Profile
		C = completion.Config
		A = completion.Account
		S = completion.Session
		H = completion.Chrome
		N = completion.None
	)
	claude := claudeTable()
	window := wordsFlag([]string{"here", "new"}, "--window")
	colour := completion.Cmd{Name: "colour",
		Flags: []completion.Flag{boolFlag("--show"), boolFlag("--clear"), boolFlag("--json"), boolFlag("--next"),
			valueFlag(N, "--light"), valueFlag(N, "--dark"), valueFlag(N, "--xterm")},
		Args: []completion.Arg{{Kind: A}, {Kind: completion.Words, Words: colourpkg.Names()}}}
	color := colour
	color.Name, color.Hidden = "color", true
	limits := make([]string, len(limitProps()))
	for i, p := range limitProps() {
		limits[i] = p + "="
	}
	return completion.Cmd{Name: toolName, Subs: []completion.Cmd{
		{Name: "apply", FlagsFirst: true, Flags: []completion.Flag{valueFlag(C, "--config"), boolFlag("--dry-run")}, Args: argsOf(P)},
		{Name: "chrome", Args: argsOf(P, H)},
		colour, color,
		{Name: "completion", Hidden: true, Subs: []completion.Cmd{{Name: "bash"}}},
		{Name: "copy", FlagsFirst: true, Flags: migrateFlags(), Args: argsOf(S)},
		{Name: "doctor", FlagsFirst: true, Flags: []completion.Flag{wordsFlag([]string{"fail", "warn", "skip"}, "--configs")}},
		{Name: "goto", Args: argsOf(S)},
		{Name: "global-monitor", FlagsFirst: true, Flags: []completion.Flag{boolFlag("--report"), boolFlag("--no-local"), boolFlag("--once"), boolFlag("--json"),
			boolFlag("--html"), boolFlag("--serve"), valueFlag(completion.File, "--output"), valueFlag(N, "--listen"), boolFlag("--no-open"),
			valueFlag(N, "--sample"), valueFlag(N, "--timeout")}, Rest: restOf(N)},
		{Name: "help"},
		{Name: "import", FlagsFirst: true, Flags: []completion.Flag{valueFlag(completion.ListedFile, "--file"), valueFlag(P, "--for"),
			boolFlag("--drift")}, Args: argsOf(P)},
		{Name: "inventory", FlagsFirst: true, Flags: []completion.Flag{boolFlag("--json")}, Rest: restOf(P)},
		{Name: "limits", Args: argsOf(S), Rest: &completion.Arg{Kind: completion.Words, Words: limits}},
		{Name: "list", FlagsFirst: true, Flags: []completion.Flag{boolFlag("--json")}},
		{Name: "migrate", FlagsFirst: true, Flags: append([]completion.Flag{boolFlag("--move"), boolFlag("--copy")}, migrateFlags()...), Args: argsOf(S)},
		{Name: "move", FlagsFirst: true, Flags: migrateFlags(), Args: argsOf(S)},
		{Name: "monitor", FlagsFirst: true, Flags: []completion.Flag{boolFlag("--once"), boolFlag("--json"), boolFlag("--html"), boolFlag("--serve"),
			valueFlag(completion.File, "--output"), valueFlag(N, "--listen"), boolFlag("--no-open"), valueFlag(N, "--sample")}},
		{Name: "new", Flags: []completion.Flag{valueFlag(A, "--account"), valueFlag(C, "--config")}, Args: argsOf(N)},
		{Name: "plugins", Subs: []completion.Cmd{
			{Name: "update", FlagsFirst: true, Flags: []completion.Flag{boolFlag("--dry-run"), boolFlag("-v")}, Rest: restOf(P)}}},
		{Name: "remote", Subs: []completion.Cmd{
			{Name: "status", FlagsFirst: true, Flags: []completion.Flag{boolFlag("--json"), valueFlag(N, "--unit")}, Args: argsOf(P)},
			{Name: "watchdog", FlagsFirst: true, Flags: []completion.Flag{valueFlag(N, "--unit"), valueFlag(N, "--strikes"),
				valueFlag(N, "--probe")}, Args: argsOf(P)},
			{Name: "refresh", FlagsFirst: true, Flags: []completion.Flag{valueFlag(N, "--unit"), valueFlag(N, "--force-after")}, Args: argsOf(P)}}},
		{Name: "restart", Args: argsOf(S)},
		{Name: "resume", FlagsFirst: true, Flags: []completion.Flag{window}, Args: argsOf(S)},
		{Name: "run", FlagsFirst: true, Flags: []completion.Flag{valueFlag(P, "--profile"), window}, Pass: &claude},
		{Name: "sessions", FlagsFirst: true, Flags: []completion.Flag{valueFlag(P, "--profile"),
			wordsFlag([]string{"active", "running", "suspended", "past", "all"}, "--state"),
			valueFlag(N, "--limit"), boolFlag("--json")}},
		{Name: "settings", FlagsFirst: true, Flags: []completion.Flag{boolFlag("--path")}, Args: argsOf(P)},
		{Name: "setup", Subs: []completion.Cmd{{Name: "install"}, {Name: "status"}, {Name: "uninstall"}}},
		{Name: "show", FlagsFirst: true, Flags: []completion.Flag{boolFlag("--json"), boolFlag("--expected"),
			boolFlag("--expected-global")}, Args: argsOf(P)},
		{Name: "suspend", Args: argsOf(S)},
		{Name: "version"},
		{Name: "which", FlagsFirst: true, Flags: []completion.Flag{boolFlag("--json")}, Args: argsOf(S)},
	}}
}

// limitProps are the properties limits takes, sorted.
func limitProps() []string {
	return slices.Sorted(slices.Values(slice.Props))
}

// completionScript is what completion bash prints.
//
//go:embed completion.bash
var completionScript string

func init() {
	register(command{"completion", "", cmdCompletion})
}

const completionUsage = "usage: %s completion bash"

// cmdCompletion prints the bash script, for a shell without the package's
// copy: eval "$(claude-profile completion bash)". bash is the only shell.
func cmdCompletion(args []string, d Deps) int {
	if len(args) == 1 && (args[0] == "-h" || args[0] == "--help") {
		fmt.Fprintf(d.Stdout, completionUsage+"\n", toolName)
		return exitOK
	}
	if len(args) != 1 || args[0] != "bash" {
		return fail(d, usage.Errorf(completionUsage, toolName))
	}
	fmt.Fprint(d.Stdout, completionScript)
	return exitOK
}

// migrateFlags are the flags migrate, move and copy all take: migrate also
// takes --move and --copy.
func migrateFlags() []completion.Flag {
	return []completion.Flag{valueFlag(completion.Profile, "--to"), valueFlag(completion.Profile, "--from"), boolFlag("--allow-limited-retention"),
		boolFlag("--dry-run"), boolFlag("--json")}
}
