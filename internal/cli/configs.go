package cli

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/mithro/go-claude-profile/internal/config"
	"github.com/mithro/go-claude-profile/internal/configs"
	"github.com/mithro/go-claude-profile/internal/launch"
	"github.com/mithro/go-claude-profile/internal/profile"
	"github.com/mithro/go-claude-profile/internal/term"
	"github.com/mithro/go-claude-profile/internal/tmpdir"
	"github.com/mithro/go-claude-profile/internal/tui"
	"github.com/mithro/go-claude-profile/internal/usage"
)

func init() {
	register(command{"apply", "make a profile match its config", cmdApply})
}

const applyUsage = "apply [--config NAME] [--dry-run] PROFILE"

// shortDiff is the longest diff doctor prints whole.
const shortDiff = 20

// resolveConfig works out what the config named name gives a profile now. An
// unknown name is the caller's mistake.
func (w *world) resolveConfig(name string) (*configs.Expected, error) {
	if m := w.cfg.Ambiguous(name); m != nil {
		return nil, usage.Errorf("%q could be config %s: name one of them", name, strings.Join(m, " or "))
	}
	if _, ok := w.cfg.ConfigNamed(name); !ok {
		return nil, usage.Errorf("no config named %q (configs: %s)", name, strings.Join(w.cfg.ConfigNames(), ", "))
	}
	lookup := func(name string) (configs.Dir, bool) {
		p, ok := profile.Find(w.profiles, name)
		return configs.Dir{Path: p.Dir, GlobalJSON: p.GlobalJSON(w.home)}, ok
	}
	return configs.Resolve(w.cfg, w.home, lookup, name)
}

func dirOf(w *world, p profile.Profile) configs.Dir {
	return configs.Dir{Path: p.Dir, GlobalJSON: p.GlobalJSON(w.home)}
}

// toolEnv is the environment Claude Code's own commands (plugin, mcp) are
// run in for the profile in dir: not a continuation of the session this is
// run from. `claude mcp add-json NAME -` refuses to read a definition from
// stdin inside a session, so the session's own variables go.
func toolEnv(env map[string]string, dir string) []string {
	env = maps.Clone(env)
	for k := range env {
		if k == "CLAUDECODE" || strings.HasPrefix(k, "CLAUDE_CODE_") {
			delete(env, k)
		}
	}
	env["CLAUDE_CONFIG_DIR"] = dir
	return launch.EnvList(env)
}

// connectorsEnv is toolEnv without the API key and token too: with either
// set, Claude Code fetches no claude.ai connectors, and the ones to deny
// are those of the profile's claude.ai login.
func connectorsEnv(env map[string]string, dir string) []string {
	env = maps.Clone(env)
	delete(env, "ANTHROPIC_API_KEY")
	delete(env, "ANTHROPIC_AUTH_TOKEN")
	return toolEnv(env, dir)
}

// connectorsTimeout is how long `claude mcp list` may take: a server that
// does not answer must not hold up apply or doctor.
var connectorsTimeout = 60 * time.Second

// accountConnectors asks Claude Code which claude.ai connectors the account
// of the profile in dir has: `claude mcp list`, which makes no model
// request but does connect to the servers it lists. It is run in an empty
// directory of its own, so that no project's servers or choices come into
// it, and Claude Code (2.1.339) starts none of the profile's stdio servers
// in a folder that is not trusted. It is stopped after connectorsTimeout.
// A connector settings.json denies is not reported. An answer that cannot
// be read is an error (configs.ParseMCPList). It is not asked when the
// profile's .claude.json or .credentials.json is a link: Claude Code
// could write through it to another profile's file. Nor is it when the
// profile trusts the temp directory or a folder above it (by hand, or with
// e's config): the stdio servers would then be started.
func accountConnectors(d Deps, w *world, dir configs.Dir, e *configs.Expected) ([]string, error) {
	for _, path := range []string{dir.GlobalJSON, filepath.Join(dir.Path, ".credentials.json")} {
		if isLink(path) {
			return nil, fmt.Errorf("not asked: %s is a link to a file other profiles use, which Claude Code could write to", path)
		}
	}
	claude, err := launch.ResolveClaude(w.cfg.ClaudePath, d.Env["PATH"], w.home, d.Self)
	if err != nil {
		return nil, err
	}
	if err := tmpdir.Ensure(w.cfg.TmpDir); err != nil {
		return nil, err
	}
	if trusted, err := configs.TrustedAbove(e, dir, w.cfg.TmpDir); err != nil {
		return nil, fmt.Errorf("not asked: whether the profile trusts the temp directory %s cannot be told: %w", w.cfg.TmpDir, err)
	} else if trusted != "" {
		return nil, fmt.Errorf("not asked: the profile trusts %s, which holds the temp directory %s that claude mcp list is run in, so it would start the profile's own MCP servers; set tmp_dir in config.json to a directory outside it", trusted, w.cfg.TmpDir)
	}
	empty, err := os.MkdirTemp(w.cfg.TmpDir, "connectors-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(empty)
	var out, errOut bytes.Buffer
	ctx, cancel := context.WithTimeout(context.Background(), connectorsTimeout)
	defer cancel()
	err = d.RunIn(ctx, empty, []string{claude, "mcp", "list"}, connectorsEnv(d.Env, dir.Path), &out, &errOut)
	if errors.Is(err, context.DeadlineExceeded) {
		return nil, fmt.Errorf("claude mcp list did not finish within %v", connectorsTimeout)
	}
	if err != nil {
		msg := strings.TrimSpace(errOut.String())
		if i := strings.LastIndexByte(msg, '\n'); i >= 0 {
			msg = msg[i+1:]
		}
		if msg != "" {
			return nil, fmt.Errorf("claude mcp list: %v: %s", err, msg)
		}
		return nil, fmt.Errorf("claude mcp list: %v", err)
	}
	return configs.ParseMCPList(out.String())
}

// forProfile is e for the profile in dir: with the claude.ai connectors its
// config does not allow denied, when it names them (configs.ForProfile).
// When Claude Code cannot be asked which the account has, only those the
// profile has connected to before or denies already are known, and why is
// the second value.
func forProfile(d Deps, w *world, dir configs.Dir, e *configs.Expected) (*configs.Expected, string, error) {
	if !e.LimitsConnectors {
		return e, "", nil
	}
	reported, err := accountConnectors(d, w, dir, e)
	why := ""
	if err != nil {
		why = fmt.Sprintf("claude.ai connectors: Claude Code could not be asked which the account has (%v), so only those connected to before or denied already are known", err)
	}
	e, err = e.ForProfile(dir, reported)
	return e, why, err
}

// applied is what bringing a profile to a config did.
type applied struct {
	// changes counts what was changed, or with dryRun would be.
	changes int
	// failures are the steps that did not work, each a line to print.
	failures []string
}

// applyConfig makes the profile in dir what e expects: the files and links
// first, then the first run and the trusted folders in its .claude.json, then the MCP servers, marketplaces and plugins through Claude
// Code's own commands, removing the servers and plugins an exact config
// does not give. Each change is a line on d.Stderr. With dryRun nothing is
// changed, and each file's diff is printed whole.
func applyConfig(d Deps, w *world, dir configs.Dir, e *configs.Expected, dryRun bool) (applied, error) {
	var res applied
	say := func(format string, a ...any) {
		fmt.Fprintf(d.Stderr, "  %s\n", term.Printable(fmt.Sprintf(format, a...)))
	}
	for _, note := range e.Notes {
		say("note: %s", note)
	}
	e, unknown, err := forProfile(d, w, dir, e)
	if err != nil {
		return res, err
	}
	if unknown != "" {
		res.failures = append(res.failures, unknown)
	}
	changes, err := configs.ApplyFiles(e, dir.Path, dryRun)
	for _, c := range changes {
		res.changes++
		say("%s: %s", c.Path, c.What)
		if dryRun {
			printDiff(d.Stderr, "    ", c.Have, c.Want, -1)
		}
	}
	switch {
	case errors.Is(err, configs.ErrInTheWay):
		res.failures = append(res.failures, err.Error()+" (nothing is made or replaced there: move it away, or make the directory the profile's own)")
	case err != nil:
		return res, err
	}

	// The two things Claude Code has no command for. The commands below
	// rewrite .claude.json too, and keep what they find in it.
	marks, err := configs.ApplyGlobal(e, dir, dryRun)
	for _, c := range marks {
		res.changes++
		if err == nil {
			say("%s: %s", c.Path, c.What)
			continue
		}
		res.failures = append(res.failures, fmt.Sprintf("%s: %s: not done: %v", c.Path, c.What, err))
	}
	if err != nil && len(marks) == 0 {
		return res, err
	}

	// The same claude, found the same way, as the login's.
	claude, err := launch.ResolveClaude(w.cfg.ClaudePath, d.Env["PATH"], w.home, d.Self)
	if err != nil {
		return res, err
	}
	env := toolEnv(d.Env, dir.Path)
	// run reports what is being done, does it, and records a failure.
	// value is the one argument that comes from a file (a name, an ID, a
	// source): one that starts with a dash would be read as an option.
	run := func(what string, stdin io.Reader, value string, args ...string) bool {
		res.changes++
		if value == "" || strings.HasPrefix(value, "-") {
			res.failures = append(res.failures, fmt.Sprintf("%s: %q cannot be given to claude as an argument", what, value))
			return false
		}
		if dryRun {
			say("%s (would run: claude %s)", what, strings.Join(args, " "))
			return true
		}
		say("%s", what)
		var out bytes.Buffer
		if err := d.Run(append([]string{claude}, args...), env, stdin, &out, &out); err != nil {
			msg := strings.TrimSpace(out.String())
			if i := strings.LastIndexByte(msg, '\n'); i >= 0 {
				msg = msg[i+1:]
			}
			if args[0] == "mcp" {
				// What claude says about a definition may repeat it,
				// token and all.
				msg = "run it by hand to see why: CLAUDE_CONFIG_DIR=" + dir.Path + " claude " + strings.Join(args[:4], " ") + " …"
			}
			res.failures = append(res.failures, fmt.Sprintf("%s: %v: %s", what, err, msg))
			return false
		}
		return true
	}

	have, err := configs.MCPServers(dir.GlobalJSON)
	if err != nil {
		return res, err
	}
	sharedFile := sharedFiles(dir)
	shared := sharedFile != ""
	for _, name := range slices.Sorted(maps.Keys(e.MCP)) {
		got, ok := have[name]
		if ok && configs.Equal(got, e.MCP[name]) {
			continue
		}
		if shared {
			res.changes++
			res.failures = append(res.failures, fmt.Sprintf("MCP server %s: not changed, %s is a link to a file other profiles use", name, sharedFile))
			continue
		}
		if ok && !run("MCP server "+name+": removed, to be added again", nil, name, "mcp", "remove", "--scope", "user", name) {
			continue
		}
		// On stdin, never the command line: a definition can hold a token.
		def, err := json.Marshal(e.MCP[name])
		if err != nil {
			return res, err
		}
		run("MCP server "+name+": added", bytes.NewReader(def), name, "mcp", "add-json", "--scope", "user", name, "-")
	}
	// An exact config's extras go: the user-scope servers of .claude.json
	// only. A claude.ai connector is not among them (claude_ai governs
	// those), nor a project's server.
	// Each definition is kept first, in a 0600 file of the profile's, so
	// that a server can be put back; it is never printed (it can hold a
	// token). A dry run keeps nothing.
	if e.Exact {
		extra := map[string]any{}
		for name, def := range have {
			if _, given := e.MCP[name]; !given {
				extra[name] = def
			}
		}
		kept, keepErr := filepath.Join(dir.Path, configs.MCPKeptFile), error(nil)
		if len(extra) > 0 && !shared && !dryRun {
			kept, keepErr = configs.KeepMCP(dir.Path, extra)
		}
		for _, name := range slices.Sorted(maps.Keys(extra)) {
			switch {
			case shared:
				res.changes++
				res.failures = append(res.failures, fmt.Sprintf("MCP server %s: not removed, %s is a link to a file other profiles use", name, sharedFile))
			case keepErr != nil:
				res.changes++
				res.failures = append(res.failures, fmt.Sprintf("MCP server %s: not removed, its definition could not be kept first: %v", name, keepErr))
			default:
				run("MCP server "+name+": removed, the config does not give it; its definition is kept in "+kept+" (claude mcp add-json --scope user "+name+" puts it back from there)",
					nil, name, "mcp", "remove", "--scope", "user", name)
			}
		}
	}

	installed, err := configs.Installed(dir.Path)
	if err != nil {
		return res, err
	}
	known, err := configs.Marketplaces(dir.Path)
	if err != nil {
		return res, err
	}
	sharedStore := sharedPluginStore(dir)
	failed := map[string]bool{}
	for _, p := range e.Plugins {
		// One whose marketplace the profile already knows is installed
		// from it, though no source for it is known; one from the plugin
		// directory needs no marketplace added.
		switch {
		case installed[p.ID]:
			continue
		case p.Directory:
		case p.Source == "" && p.Why != "" && !known[p.Marketplace]:
			res.changes++
			res.failures = append(res.failures, "plugin "+p.ID+": not installed: "+p.Why)
			continue
		case p.Source == "" && (p.Why == "" || !known[p.Marketplace]):
			// A synced plugin (no Why) is never installed from here.
			continue
		}
		if sharedStore != "" {
			res.changes++
			res.failures = append(res.failures, fmt.Sprintf("plugin %s: not installed, %s is a link to what other profiles use", p.ID, sharedStore))
			continue
		}
		if !p.Directory && !known[p.Marketplace] && !failed[p.Marketplace] {
			if run("marketplace "+p.Marketplace+": added from "+p.Source, nil, p.Source, "plugin", "marketplace", "add", p.Source) {
				known[p.Marketplace] = true
			} else {
				failed[p.Marketplace] = true
			}
		}
		if !p.Directory && failed[p.Marketplace] {
			res.changes++
			res.failures = append(res.failures, "plugin "+p.ID+": not installed, its marketplace could not be added")
			continue
		}
		run("plugin "+p.ID+": installed", nil, p.ID, "plugin", "install", p.ID, "--scope", "user")
	}
	// An exact config's extra plugins are uninstalled, keeping their data
	// and their marketplace, so that the command in the message puts one
	// back as it was. One from the plugin directory is left alone: Claude
	// Code keeps records of its own for it (doctor notes it).
	if e.Exact {
		extra, err := configs.ExtraPlugins(e, dir.Path)
		if err != nil {
			return res, err
		}
		for _, p := range extra {
			switch {
			case p.Directory:
				say("note: plugin %s: installed from the plugin directory, and not in the config: left alone (/plugin in a session removes it)", p.ID)
				continue
			case sharedStore != "":
				res.changes++
				res.failures = append(res.failures, fmt.Sprintf("plugin %s: not uninstalled, %s is a link to what other profiles use", p.ID, sharedStore))
				continue
			}
			back := fmt.Sprintf("it came from the marketplace %s, and CLAUDE_CONFIG_DIR=%s claude plugin install %s --scope user puts it back", p.Marketplace, dir.Path, p.ID)
			if !p.KnownMarketplace {
				back = fmt.Sprintf("it came from %s, a marketplace the profile does not list, so to put it back add that marketplace first (claude plugin marketplace add SOURCE), then install %s again", p.Marketplace, p.ID)
			}
			run(fmt.Sprintf("plugin %s: uninstalled, the config does not give it; %s", p.ID, back),
				nil, p.ID, "plugin", "uninstall", p.ID, "--scope", "user", "--keep-data")
		}
	}
	if dryRun {
		return res, nil
	}
	// Claude Code's commands write settings.json themselves. What they
	// write is what the config expects (the marketplace and the plugin's
	// entry); if one wrote anything else, the file is put right again.
	// Nothing is kept of what this pass replaces: the file the first pass
	// kept is the user's own.
	again, err := configs.Reapply(e, dir.Path)
	for _, c := range again {
		say("%s: %s, after Claude Code changed it", c.Path, c.What)
	}
	if err != nil && !errors.Is(err, configs.ErrInTheWay) {
		return res, err
	}
	return res, nil
}

// printDiff prints the line diff of have against want, each line after
// indent. A diff of more than limit lines is replaced by its counts; a
// negative limit prints any diff whole. Nothing is printed when there is
// nothing to compare.
func printDiff(w io.Writer, indent string, have, want []byte, limit int) {
	if len(have) == 0 && len(want) == 0 {
		return
	}
	diff := configs.Unified(have, want, 3)
	if diff.Lines == nil || (limit >= 0 && len(diff.Lines) > limit) {
		fmt.Fprintf(w, "%s%s\n", indent, diff.Summary())
		return
	}
	for _, line := range diff.Lines {
		fmt.Fprintf(w, "%s%s\n", indent, term.Printable(line))
	}
}

func cmdApply(args []string, d Deps) int {
	fs := flag.NewFlagSet("apply", flag.ContinueOnError)
	fs.SetOutput(d.Stderr)
	configName := fs.String("config", "", "the config to bring the profile to, and record for it")
	dryRun := fs.Bool("dry-run", false, "print what would change, and change nothing")
	if code, ok := parseFlags(fs, args); !ok {
		return code
	}
	if fs.NArg() != 1 {
		return fail(d, usage.Errorf("usage: %s %s", toolName, applyUsage))
	}
	w, err := load(d)
	if err != nil {
		return fail(d, err)
	}
	p, err := w.lookup(fs.Arg(0))
	if err != nil {
		return fail(d, err)
	}
	// Either spelling of the profile's entry in config.json, and of a
	// config's name: recorded as config.json has it.
	recorded := w.cfg.ProfileConf(p.Name).Config
	name := cmp.Or(w.cfg.ConfigKey(*configName), recorded)
	// The account the profile is for, as new works it out: config.json's
	// for the profile, else the config's.
	tmpl, _ := w.cfg.ConfigNamed(name)
	account := cmp.Or(w.cfg.ProfileConf(p.Name).Account, tmpl.Account)
	switch {
	case p.Reserved():
		return fail(d, w.reserved(p, "changes nothing"))
	case p.Account == "":
		login := "claude auth login"
		if account != "" {
			login += " --claudeai --email " + account
		}
		return fail(d, usage.Errorf("profile %s is not logged in: log it in first (CLAUDE_CONFIG_DIR=%s %s)", p.Name, p.Dir, login))
	}
	if name == "" {
		return fail(d, usage.Errorf("profile %s has no config recorded: name one with --config (configs: %s)", p.Name, strings.Join(w.cfg.ConfigNames(), ", ")))
	}
	e, err := w.resolveConfig(name)
	if err != nil {
		return fail(d, err)
	}
	if ownBase(e, p) {
		return fail(d, usage.Errorf("config %s is made from profile %s itself: a profile cannot be brought to its own state", name, p.Name))
	}
	// A profile with no config recorded is one new may have left, and
	// apply is how it is finished: in the right account only, as new
	// itself would (wrongAccount). One with its config recorded is not
	// compared here: doctor and every launch compare it with
	// profiles.<name>.account.
	finishing := recorded == ""
	if wrong := wrongLogin(p, account); finishing && wrong != "" {
		return fail(d, fmt.Errorf("%s: nothing is changed or recorded; %s", wrong, howToRelogin(p.Dir, name, p.Name, account)))
	}
	verb := "Bringing"
	if *dryRun {
		verb = "What would bring"
	}
	fmt.Fprintf(d.Stderr, "%s profile %s to config %s:\n", verb, p.Name, name)
	res, err := applyConfig(d, w, dirOf(w, p), e, *dryRun)
	if err != nil {
		return fail(d, err)
	}
	if *dryRun {
		if res.changes == 0 && len(res.failures) == 0 {
			fmt.Fprintf(d.Stdout, "profile %s matches config %s: nothing to do\n", p.Name, name)
			return exitOK
		}
		for _, f := range res.failures {
			fmt.Fprintf(d.Stderr, "  cannot be done: %s\n", term.Printable(f))
		}
		fmt.Fprintf(d.Stdout, "profile %s does not match config %s: %s (nothing was changed)\n", p.Name, name, countOf(res.changes, "change"))
		return exitFail
	}
	if recorded != name {
		path := config.Path(d.Env, w.home)
		var err error
		if finishing {
			// As new records it: the config's account too, when it was
			// the one used (RecordNewProfile keeps one the file gives).
			err = config.RecordNewProfile(path, w.home, p.Name, name, tmpl.Account)
		} else {
			err = config.SetProfileConfig(path, w.home, p.Name, name)
		}
		if err != nil {
			return fail(d, fmt.Errorf("profile %s was changed, but its config could not be recorded: %w", p.Name, err))
		}
	}
	code := reportApplied(d, p.Name, name, res)
	if code == exitOK {
		recordProfile(d, w, p.Name, "")
	}
	return code
}

// reportApplied prints how bringing a profile to a config went, and gives
// the exit status.
func reportApplied(d Deps, name, configName string, res applied) int {
	if len(res.failures) > 0 {
		for _, f := range res.failures {
			fmt.Fprintf(d.Stderr, "  FAILED: %s\n", term.Printable(f))
		}
		fmt.Fprintf(d.Stderr, "%s: profile %s does not match config %s yet (%s); when the cause is mended, run: %s apply %s\n",
			toolName, name, configName, countOf(len(res.failures), "failure"), toolName, name)
		return exitFail
	}
	if res.changes == 0 {
		fmt.Fprintf(d.Stdout, "profile %s matches config %s: nothing to do\n", name, configName)
	} else {
		fmt.Fprintf(d.Stdout, "profile %s now matches config %s (%s)\n", name, configName, countOf(res.changes, "change"))
	}
	return exitOK
}

// sharedFiles is the first of the profile's .claude.json and
// .credentials.json that is a link, "" if neither is. A .claude.json that
// is a link is another profile's too (Claude Desktop's, if it leads to
// ~/.claude.json): not changed through here. The login file likewise:
// claude may write a renewed token to it.
func sharedFiles(dir configs.Dir) string {
	for _, path := range []string{dir.GlobalJSON, filepath.Join(dir.Path, ".credentials.json")} {
		if isLink(path) {
			return path
		}
	}
	return ""
}

// sharedPluginStore is what makes the profile's plugins other profiles'
// too, "" if nothing does: sharedFiles, else plugins/ or one of its
// entries that is a link. A link there is another profile's store (the
// base's, if it is shared), and claude would install into it. Any entry
// of plugins/ counts: claude clones marketplaces into one and unpacks
// plugins into another.
func sharedPluginStore(dir configs.Dir) string {
	if file := sharedFiles(dir); file != "" {
		return file
	}
	store := filepath.Join(dir.Path, "plugins")
	if isLink(store) {
		return store
	}
	entries, _ := os.ReadDir(store)
	for _, entry := range entries {
		if entry.Type()&os.ModeSymlink != 0 {
			return filepath.Join(store, entry.Name())
		}
	}
	return ""
}

func isLink(path string) bool {
	fi, err := os.Lstat(path)
	return err == nil && fi.Mode()&os.ModeSymlink != 0
}

// ownBase reports whether the config is made from the profile's own
// directory.
func ownBase(e *configs.Expected, p profile.Profile) bool {
	if e.Base == "" {
		return false
	}
	base, err1 := filepath.EvalSymlinks(e.Base)
	dir, err2 := filepath.EvalSymlinks(p.Dir)
	return err1 == nil && err2 == nil && base == dir
}

func countOf(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}

// removeApplied takes away again what applying a config's files to a new,
// empty profile directory made, so that a login that failed leaves nothing
// behind. Only what a config makes is removed: anything else stays.
func removeApplied(dir string, e *configs.Expected) {
	os.Remove(filepath.Join(dir, "settings.json"))
	os.Remove(filepath.Join(dir, "CLAUDE.md"))
	links := slices.Sorted(maps.Keys(e.Links))
	for _, link := range links {
		// Only in directories that are the profile's own, as ApplyFiles
		// made them.
		if !ownDirs(dir, filepath.Dir(link)) {
			continue
		}
		if fi, err := os.Lstat(filepath.Join(dir, link)); err == nil && fi.Mode()&os.ModeSymlink != 0 {
			os.Remove(filepath.Join(dir, link))
		}
	}
	// The directories made to hold them, deepest first; one that is not
	// empty stays.
	var dirs []string
	for _, link := range links {
		for sub := filepath.Dir(link); sub != "."; sub = filepath.Dir(sub) {
			dirs = append(dirs, sub)
		}
	}
	dirs = append(dirs, configs.LinkDirs...)
	slices.SortFunc(dirs, func(a, b string) int { return len(b) - len(a) })
	for _, sub := range slices.Compact(dirs) {
		os.Remove(filepath.Join(dir, sub))
	}
}

// onlyApplied reports whether dir holds nothing but what applying e's
// files made.
func onlyApplied(dir string, e *configs.Expected) bool {
	ours := map[string]bool{"settings.json": true, "CLAUDE.md": true}
	for link := range e.Links {
		ours[strings.Split(link, "/")[0]] = true
	}
	for _, sub := range configs.LinkDirs {
		ours[sub] = true
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, entry := range entries {
		if !ours[entry.Name()] {
			return false
		}
	}
	return true
}

// ownDirs reports whether rel, under dir, is real directories all the way.
func ownDirs(dir, rel string) bool {
	if rel == "." {
		return true
	}
	at := dir
	for _, part := range strings.Split(rel, "/") {
		at = filepath.Join(at, part)
		if fi, err := os.Lstat(at); err != nil || !fi.IsDir() {
			return false
		}
	}
	return true
}

// doctorConfigs checks every profile with a recorded config against it, and
// reports the profiles that have none. mode is fail, warn or skip; it
// returns whether a check failed.
func doctorConfigs(d Deps, w *world, mode string) (failed bool) {
	if mode == "skip" {
		return false
	}
	label := "FAIL"
	if mode == "warn" {
		label = "warn"
	}
	for _, name := range slices.Sorted(maps.Keys(w.cfg.Profiles)) {
		configName := w.cfg.ProfileConf(name).Config
		if configName == "" {
			continue
		}
		check := fmt.Sprintf("profile %s config (%s)", name, configName)
		bad := func(format string, a ...any) {
			failed = failed || mode == "fail"
			fmt.Fprintf(d.Stdout, "%s  %s: %s\n", label, check, term.Printable(fmt.Sprintf(format, a...)))
		}
		p, ok := profile.Find(w.profiles, name)
		switch {
		case !ok:
			bad("the profile does not exist")
			continue
		case p.Reserved():
			bad("the profile is %s, and has no config", profile.ReservedNote)
			continue
		}
		e, err := w.resolveConfig(configName)
		if err != nil {
			bad("%v", err)
			continue
		}
		if ownBase(e, p) {
			bad("the config is made from this profile itself; give it another with %s apply --config NAME %s", toolName, name)
			continue
		}
		e, unknown, err := forProfile(d, w, dirOf(w, p), e)
		if err != nil {
			bad("%v", err)
			continue
		}
		if unknown != "" {
			fmt.Fprintf(d.Stdout, "note  profile %s: %s\n", name, term.Printable(unknown))
		}
		diffs, err := configs.Diff(e, dirOf(w, p))
		if err != nil {
			bad("%v", err)
			continue
		}
		var wrong, extra []configs.Difference
		for _, diff := range diffs {
			if diff.Mismatch() {
				wrong = append(wrong, diff)
			} else {
				extra = append(extra, diff)
			}
		}
		// apply mends every difference but a plugin it cannot install,
		// whose line says what does.
		cannot := 0
		for _, diff := range wrong {
			if diff.Kind == configs.KindPluginUnreachable {
				cannot++
			}
		}
		switch {
		case len(wrong) == 0:
			fmt.Fprintf(d.Stdout, "ok    %s\n", check)
		case cannot == len(wrong):
			bad("%s, which apply cannot mend: see below", countOf(len(wrong), "difference"))
		case cannot > 0:
			bad("%s; to mend, run %s apply %s (%s apply --dry-run %s shows what it would do), which cannot mend %d of them: see below",
				countOf(len(wrong), "difference"), toolName, name, toolName, name, cannot)
		default:
			bad("%s; to mend, run %s apply %s (%s apply --dry-run %s shows what it would do)",
				countOf(len(wrong), "difference"), toolName, name, toolName, name)
		}
		for _, diff := range wrong {
			fmt.Fprintf(d.Stdout, "      %s\n", term.Printable(diff.Name()+": "+diff.What))
			printDiff(d.Stdout, "        ", diff.Have, diff.Want, shortDiff)
		}
		for _, diff := range extra {
			fmt.Fprintf(d.Stdout, "note  profile %s: %s\n", name, term.Printable(diff.Name()+" is "+diff.What))
		}
	}
	doctorNoConfig(d, w)
	return failed
}

// doctorNoConfig reports each profile that has no recorded config (every one
// made before configs, or by hand): the config it already matches, which one
// command then records with nothing changed, or else the nearest. These
// are notes whatever the mode: nothing says what such a profile should
// hold, so nothing is wrong with it.
func doctorNoConfig(d Deps, w *world) {
	// Each config is worked out once, not once for each profile.
	type resolved struct {
		name string
		e    *configs.Expected
	}
	var all []resolved
	for _, name := range w.cfg.ConfigNames() { // default, clean, then config.json's
		if e, err := w.resolveConfig(name); err == nil {
			all = append(all, resolved{name, e})
		}
	}
	for _, p := range w.profiles {
		if p.Reserved() || w.cfg.ProfileConf(p.Name).Config != "" {
			continue
		}
		note := func(format string, a ...any) {
			fmt.Fprintf(d.Stdout, "note  profile %s has no config recorded, so it is not checked: %s\n",
				p.Name, term.Printable(fmt.Sprintf(format, a...)))
		}
		if p.Account == "" {
			// apply refuses it, so there is no command to give yet.
			note("it is not logged in, and can be given one only when it is")
			continue
		}
		var matches []string
		nearest, fewest := "", 0
		var failed error
		for _, s := range all {
			if ownBase(s.e, p) {
				continue
			}
			// Claude Code is not asked here: only the connectors the
			// profile has connected to before or denies are known.
			e, err := s.e.ForProfile(dirOf(w, p), nil)
			if err != nil {
				failed = err
				continue
			}
			diffs, err := configs.Diff(e, dirOf(w, p))
			if err != nil {
				failed = err
				continue
			}
			wrong := 0
			for _, diff := range diffs {
				if diff.Mismatch() {
					wrong++
				}
			}
			switch {
			case wrong == 0:
				matches = append(matches, s.name)
			case nearest == "" || wrong < fewest:
				nearest, fewest = s.name, wrong
			}
		}
		switch {
		case len(matches) == 1:
			note("it matches %s; record that with %s apply --config %s %s", matches[0], toolName, matches[0], p.Name)
		case len(matches) > 1:
			// Which one it should follow from here on is the user's to say.
			note("it matches %s; record the one it is to keep to with %s apply --config NAME %s",
				strings.Join(matches, " and "), toolName, p.Name)
		case nearest != "":
			note("it matches none, and is nearest to %s (%s); %s apply --dry-run --config %s %s shows them",
				nearest, countOf(fewest, "difference"), toolName, nearest, p.Name)
		case failed != nil:
			note("it cannot be compared with a config: %v", failed)
		default:
			note("give it one with %s apply --config NAME %s", toolName, p.Name)
		}
	}
}

// pickerConfigs is what the picker offers a new profile: default first,
// then clean, then config.json's by name, each with what it is.
func pickerConfigs(w *world) []tui.Config {
	out := []tui.Config{
		{Name: config.ConfigDefault, About: "your usual: what ~/.claude has"},
		{Name: config.ConfigClean, About: "nothing but the status line"},
	}
	for _, name := range w.cfg.ConfigNames() {
		s, ok := w.cfg.Configs[name]
		if !ok {
			continue // a built-in, listed above
		}
		from := s.From
		if s.FromDir() {
			from = w.tilde(s.From)
		}
		about := "from " + from
		var with []string
		if n := len(s.Settings); n > 0 {
			with = append(with, countOf(n, "setting"))
		}
		if n := len(s.Plugins); n > 0 {
			with = append(with, countOf(n, "plugin"))
		}
		if s.ClaudeMD != "" {
			with = append(with, "its own CLAUDE.md")
		}
		if n := len(s.Links); n > 0 {
			with = append(with, countOf(n, "link"))
		}
		if c := s.ClaudeAI; c != nil && c.Connectors != nil {
			if n := len(*c.Connectors); n > 0 {
				with = append(with, countOf(n, "claude.ai connector"))
			} else {
				with = append(with, "no claude.ai connectors")
			}
		}
		if c := s.ClaudeAI; c != nil && c.SyncedPlugins != nil && !*c.SyncedPlugins {
			with = append(with, "no synced plugins")
		}
		if n := len(s.TrustedFolders); n > 0 {
			with = append(with, countOf(n, "trusted folder"))
		}
		if len(with) > 0 {
			about += ", with " + strings.Join(with, ", ")
		}
		if s.Exact {
			about += ", exact"
		}
		out = append(out, tui.Config{Name: name, About: about})
	}
	return out
}
