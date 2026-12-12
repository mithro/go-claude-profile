package cli

import (
	"cmp"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/mithro/go-claude-profile/internal/config"
	"github.com/mithro/go-claude-profile/internal/launch"
	"github.com/mithro/go-claude-profile/internal/managed"
	"github.com/mithro/go-claude-profile/internal/profile"
	"github.com/mithro/go-claude-profile/internal/setup"
	"github.com/mithro/go-claude-profile/internal/slice"
	"github.com/mithro/go-claude-profile/internal/tmpdir"
	"github.com/mithro/go-claude-profile/internal/usage"
)

const tmpfilesTimer = "systemd-tmpfiles-clean.timer"

var (
	tmpfilesTimerEnable = []string{"systemctl", "--user", "enable", "--now", tmpfilesTimer}
	pluginsTimerEnable  = []string{"systemctl", "--user", "enable", "--now", setup.PluginsUpdateTimer}
	pluginsTimerDisable = []string{"systemctl", "--user", "disable", "--now", setup.PluginsUpdateTimer}
)

// setupUnits are the systemd user units setup install writes, by file
// name: the slices, and the timer and service that update plugins. The
// last two only when pluginsUnits gives them.
func setupUnits(d Deps, w *world) map[string]string {
	units := slice.Desired(w.profiles, w.cfg)
	if pu, refused := pluginsUnits(d); refused == "" {
		maps.Copy(units, pu)
	}
	return units
}

// pluginsUnits are the plugins update timer and service, or why they are
// not written. The service runs this program by a path whose file name
// starts with claude-profile: under any other name the program is a
// launcher, and would start Claude with the arguments "plugins update".
// That is the file it is (Self, links resolved), else the path it was
// run by, when that is a link with such a name to the same file (a
// packaged claude-profile that links to a file named otherwise).
func pluginsUnits(d Deps) (units map[string]string, refused string) {
	program, refused := toolProgram(d, "the service")
	if refused != "" {
		return nil, refused
	}
	units, err := setup.PluginsUpdateUnits(program)
	if err != nil {
		return nil, err.Error()
	}
	return units, ""
}

// toolProgram is the path that runs this program as the tool, for what
// (the service, the completion files) to run it by, or why there is none:
// see pluginsUnits.
func toolProgram(d Deps, what string) (program, refused string) {
	switch {
	case launch.IsToolName(filepath.Base(d.Self)):
		program = d.Self
	default:
		if p := invokedPath(d); p != "" && launch.IsToolName(filepath.Base(p)) {
			program = p
		}
	}
	if program == "" {
		return "", fmt.Sprintf("this program's file is %s, and it was not run through a path named %s… that leads to it (it was run as %s): %s runs it by a file name, and under any name but %s… it is a launcher; run setup install through a file or link named %s",
			d.Self, toolName, cmp.Or(d.Argv0, "?"), what, toolName, toolName)
	}
	return program, ""
}

// completionFiles are the bash completion files setup install writes, by
// file name: one per launcher link of its own (names), which loads the
// script by the path toolProgram gives. None, and why, when there is no
// such path: a launcher name would start Claude at every Tab.
func completionFiles(d Deps, names []string) (map[string]string, string) {
	program, refused := toolProgram(d, "the completion files")
	if refused != "" {
		return nil, refused
	}
	return setup.CompletionFiles(program, names), ""
}

// completionLinks are the names of the launcher links that are setup's
// own after SyncLinks: made (or, with dryRun, to be made), already there,
// or kept. Not one reported not managed: that name is someone else's.
func completionLinks(r setup.LinkResult) []string {
	var out []string
	for _, group := range [][]string{r.Created, r.Unchanged, r.Kept} {
		for _, p := range group {
			out = append(out, filepath.Base(p))
		}
	}
	return out
}

// invokedPath is the absolute path the program was run by (argv[0], found
// on PATH when it has no slash), when that leads to this program's file;
// "" otherwise.
func invokedPath(d Deps) string {
	p := d.Argv0
	switch {
	case p == "":
		return ""
	case !strings.Contains(p, "/"):
		found, err := d.LookPath(p)
		if err != nil {
			return ""
		}
		p = found
	}
	p, err := filepath.Abs(p)
	if err != nil {
		return ""
	}
	if r, err := filepath.EvalSymlinks(p); err != nil || r != d.Self {
		return ""
	}
	return p
}

func init() {
	register(command{"setup", "manage per-user files: setup install|status|uninstall", cmdSetup})
}

func cmdSetup(args []string, d Deps) int {
	if len(args) != 1 {
		return fail(d, usage.Errorf("usage: %s setup install|status|uninstall", toolName))
	}
	w, err := load(d)
	if err != nil {
		return fail(d, err)
	}
	switch args[0] {
	case "install":
		return setupApply(d, w, false)
	case "status":
		return setupApply(d, w, true)
	case "uninstall":
		return setupUninstall(d, w)
	}
	return fail(d, usage.Errorf("usage: %s setup install|status|uninstall", toolName))
}

// setupApply installs (or, with dryRun, reports) the slice units, the
// timer and service that run plugins update (enabled with the tmpfiles
// timer), the tmpfiles.d rule and the launcher symlinks in link_dir: one claude-XXX
// per profile and per config (launcherLinks), without those of its own
// that are named after nothing now; and a bash completion file for each
// of those links (completionFiles), without its own files of links that
// are gone. With dryRun it fails if anything
// would change; either way it fails if a path is not ours: a file or
// another program's link where a launcher link belongs is reported and
// left as it is.
//
// link_dir is looked at before anything is written. When it cannot be read
// (it is a file, or not this user's to read) that is a warning and the
// links are left out: the units, the rule, the reload and the timer do not
// depend on them.
func setupApply(d Deps, w *world, dryRun bool) int {
	if err := d.CheckTmp(w.cfg.TmpDir, d.UID); err != nil {
		return fail(d, usage.Errorf("%v", err))
	}
	names, keep, unlinked := launcherLinks(w)
	linksRead := true
	if _, err := setup.SyncLinks(w.cfg.LinkDir, d.Self, nil, keep, true); err != nil {
		warnLinksNotRead(d, w, err)
		linksRead = false
	}
	if !dryRun {
		if err := tmpdir.Ensure(w.cfg.TmpDir); err != nil {
			return fail(d, err)
		}
	}
	units, err := managed.Sync(slice.UnitDir(d.Env, w.home), setupUnits(d, w), dryRun)
	if err != nil {
		return fail(d, err)
	}
	rule, err := managed.Sync(setup.TmpfilesDir(d.Env, w.home), tmpfilesRule(w), dryRun)
	if err != nil {
		return fail(d, err)
	}
	// A link that cannot be made or removed is reported last: it stops
	// nothing either.
	var links setup.LinkResult
	var linkErr error
	if linksRead {
		links, linkErr = setup.SyncLinks(w.cfg.LinkDir, d.Self, names, keep, dryRun)
	}
	// One bash completion file per launcher link of its own, made now or
	// before (completionLinks); its files of other names go. None when
	// link_dir was not read: which links are its own is not known.
	compDir := setup.CompletionDir(d.Env, w.home)
	var comps managed.Result
	var compsRemoved []string
	compFiles, compRefused := completionFiles(d, completionLinks(links))
	if compRefused == "" && linksRead {
		if comps, compsRemoved, err = setup.SyncCompletions(compDir, compFiles, dryRun); err != nil {
			return fail(d, err)
		}
	}
	written, linked, removed := "wrote", "linked", "removed"
	if dryRun {
		written, linked, removed = "would write", "would link", "would remove"
	}
	report := func(status string, paths []string) {
		for _, p := range paths {
			fmt.Fprintf(d.Stdout, "%-12s %s\n", status, p)
		}
	}
	for _, r := range []managed.Result{units, rule} {
		report(written, r.Written)
		report("ok", r.Unchanged)
		report("not managed", r.Foreign)
	}
	report(linked, links.Created)
	report("ok", links.Unchanged)
	report("not managed", links.Foreign)
	report("kept", links.Kept)
	reportRemovedLinks(d, removed, links.Removed)
	report(written, comps.Written)
	report("ok", comps.Unchanged)
	report("not managed", comps.Foreign)
	report(removed, compsRemoved)
	_, refused := pluginsUnits(d)
	if refused != "" {
		fmt.Fprintf(d.Stdout, "%-12s %s (%s)\n", "not written", filepath.Join(slice.UnitDir(d.Env, w.home), setup.PluginsUpdateTimer), refused)
	}
	if compRefused != "" {
		fmt.Fprintf(d.Stdout, "%-12s %s (%s)\n", "not written", filepath.Join(compDir, setup.CompletionGlob), compRefused)
	}
	if linksRead {
		// Said, and no failure: there is nothing to mend.
		for _, n := range unlinked {
			link, _ := setup.LinkName(n)
			program := toolName + " itself"
			if setup.IsChromeName(link) {
				program = "claude-chrome's"
			}
			fmt.Fprintf(d.Stdout, "%-12s %s (that name is %s: start %s with %s run --profile %s)\n",
				"no link", filepath.Join(w.cfg.LinkDir, link), program, n, toolName, n)
		}
	}

	if !dryRun && units.Changed() {
		if err := reloadUnits(d, units.Written); err != nil {
			return fail(d, err)
		}
	}
	if !dryRun {
		if err := d.Run(tmpfilesTimerEnable, launch.EnvList(d.Env), nil, d.Stderr, d.Stderr); err != nil {
			return fail(d, fmt.Errorf("%s: %w", strings.Join(tmpfilesTimerEnable, " "), err))
		}
		fmt.Fprintf(d.Stdout, "%-8s %s\n", "enabled", tmpfilesTimer)
		// Enabled when its file was just written (made, or changed by a
		// new version): a timer the user disabled stays off, and one
		// someone else wrote is theirs.
		if refused == "" && slices.Contains(units.Written, filepath.Join(slice.UnitDir(d.Env, w.home), setup.PluginsUpdateTimer)) {
			if err := d.Run(pluginsTimerEnable, launch.EnvList(d.Env), nil, d.Stderr, d.Stderr); err != nil {
				return fail(d, fmt.Errorf("%s: %w", strings.Join(pluginsTimerEnable, " "), err))
			}
			fmt.Fprintf(d.Stdout, "%-8s %s\n", "enabled", setup.PluginsUpdateTimer)
		}
	}
	bad := len(units.Foreign)+len(rule.Foreign)+len(links.Foreign)+len(comps.Foreign) > 0 || refused != ""
	if dryRun && (units.Changed() || rule.Changed() || comps.Changed() || len(links.Created)+len(links.Removed)+len(compsRemoved) > 0) {
		bad = true
	}
	if linkErr != nil {
		return fail(d, fmt.Errorf("launcher links in %s: %w", w.cfg.LinkDir, linkErr))
	}
	if bad {
		return exitFail
	}
	return exitOK
}

// reportRemovedLinks lists the launcher links that were, or would be,
// removed. One under a name no link is ever given (claude-chrome,
// claude-chrome-…, claude-tmp) goes even when a profile has the rest of
// the name, which is not the rule for the others: so it says why. (A link
// under one of the tool's names is not among them: it is the tool, and is
// never setup's own.)
func reportRemovedLinks(d Deps, status string, paths []string) {
	for _, p := range paths {
		note := ""
		if _, ok := setup.LinkName(strings.TrimPrefix(filepath.Base(p), "claude-")); !ok {
			note = " (a launcher of that name can only fail)"
		}
		fmt.Fprintf(d.Stdout, "%-12s %s%s\n", status, p, note)
	}
}

// warnLinksNotRead says that link_dir could not be read, so no launcher
// link in it was made, removed or reported.
func warnLinksNotRead(d Deps, w *world, err error) {
	warn(d, "launcher links in %s were not looked at: %v", w.cfg.LinkDir, err)
}

// launcherLinks names the launcher links of link_dir. names are the ones
// setup install makes and setup uninstall removes: claude-XXX for each
// profile that can be started in, and for each config of config.json (the
// link of a config with no profile yet is how its profile gets made).
// There is none for what such a launcher would only refuse: the profile
// reserved for Claude Desktop and one in ignore_profiles. There is none
// for the two built-in configs either, unless a profile has the name:
// every machine has them, and few want a profile called clean. And none
// is ever named like a program (setup.LinkName): unlinked are the profiles
// and configs that get no link for that reason alone.
//
// keep are the links that are left as they are when they look like
// setup's own (a symlink to this program named claude-<x>) and are not
// among names: those where <x> is any profile or any config, the built-in
// ones included. Someone made them, and they are named after something.
func launcherLinks(w *world) (names, keep, unlinked []string) {
	add := func(to *[]string, name string) bool {
		link, ok := setup.LinkName(name)
		if ok && !slices.Contains(*to, link) {
			*to = append(*to, link)
		}
		return ok
	}
	wanted := profileNames(usableProfiles(w.profiles))
	for _, n := range slices.Sorted(maps.Keys(w.cfg.Configs)) {
		if p, ok := profile.Find(w.profiles, n); ok && p.Reserved() || w.cfg.Ignores(n) {
			continue
		}
		wanted = append(wanted, n)
	}
	for _, n := range wanted {
		if !add(&names, n) && !slices.Contains(unlinked, n) {
			unlinked = append(unlinked, n)
		}
		// The other spelling of an address launches it too (the owner:
		// "Make me@example.org and me-example-org be the same profile and config",
		// with their own address as the example).
		for _, other := range otherSpellings(w, n) {
			add(&names, other)
		}
	}
	for _, p := range w.profiles {
		add(&keep, p.Name)
		for _, other := range otherSpellings(w, p.Name) {
			add(&keep, other)
		}
	}
	for _, n := range w.cfg.ConfigNames() {
		add(&keep, n)
		for _, other := range otherSpellings(w, n) {
			add(&keep, other)
		}
	}
	keep = slices.DeleteFunc(keep, func(link string) bool { return slices.Contains(names, link) })
	return names, keep, unlinked
}

// otherSpellings is the other spelling of the profile or config name
// (config.SameName): an address's dashed form, or, for a dashed name, the
// addresses known here whose dashed form it is (a profile's account, the
// account expected of it, accounts, and the keys of profiles and
// configs). A dashed name could be two addresses' (a@b.c and a.b@c):
// then it is the other spelling of neither, and none is given.
func otherSpellings(w *world, name string) []string {
	if d := config.Dashed(name); d != "" {
		return []string{d}
	}
	var known []string
	for _, p := range w.profiles {
		known = append(known, p.Name, p.Account, p.Expected)
	}
	known = append(known, w.cfg.AccountEmails()...)
	known = append(known, slices.Collect(maps.Keys(w.cfg.Profiles))...)
	known = append(known, slices.Collect(maps.Keys(w.cfg.Configs))...)
	var out []string
	for _, k := range known {
		if k != name && config.Dashed(k) == name && !slices.Contains(out, k) {
			out = append(out, k)
		}
	}
	if len(out) != 1 {
		return nil
	}
	return out
}

// setupUninstall removes the slice units, the plugins update timer and
// service (the timer stopped and disabled first), the tmpfiles.d rule and the
// launcher links: the ones setup install makes and the ones it would
// remove. A link someone else made that is named after a profile or a
// config (launcherLinks' keep) stays. link_dir is looked at first, and one
// that cannot be read is a warning, as in setupApply.
func setupUninstall(d Deps, w *world) int {
	_, keep, _ := launcherLinks(w)
	linksRead := true
	if _, err := setup.RemoveLinks(w.cfg.LinkDir, d.Self, keep, true); err != nil {
		warnLinksNotRead(d, w, err)
		linksRead = false
	}
	unitDir := slice.UnitDir(d.Env, w.home)
	// The timer is stopped before its file goes, when the file is its own.
	if data, err := os.ReadFile(filepath.Join(unitDir, setup.PluginsUpdateTimer)); err == nil && managed.Owned(data) {
		if err := d.Run(pluginsTimerDisable, launch.EnvList(d.Env), nil, d.Stderr, d.Stderr); err != nil {
			warn(d, "%s: %v", strings.Join(pluginsTimerDisable, " "), err)
		}
	}
	units, err := managed.Remove(unitDir, "claude*.slice")
	if err != nil {
		return fail(d, err)
	}
	timer, err := managed.Remove(unitDir, setup.PluginsUpdateGlob)
	units = append(units, timer...)
	if err != nil {
		return fail(d, err)
	}
	rules, err := managed.Remove(setup.TmpfilesDir(d.Env, w.home), setup.TmpfilesName)
	if err != nil {
		return fail(d, err)
	}
	comps, err := managed.Remove(setup.CompletionDir(d.Env, w.home), setup.CompletionGlob)
	if err != nil {
		return fail(d, err)
	}
	var links setup.LinkResult
	var linkErr error
	if linksRead {
		links, linkErr = setup.RemoveLinks(w.cfg.LinkDir, d.Self, keep, false)
	}
	for _, group := range [][]string{units, rules, comps} {
		for _, p := range group {
			fmt.Fprintf(d.Stdout, "%-12s %s\n", "removed", p)
		}
	}
	reportRemovedLinks(d, "removed", links.Removed)
	for _, p := range links.Kept {
		fmt.Fprintf(d.Stdout, "%-12s %s\n", "kept", p)
	}
	fmt.Fprintf(d.Stdout, "The temp directory %s is left in place.\n", w.cfg.TmpDir)
	if len(units) > 0 {
		if err := d.Run([]string{"systemctl", "--user", "daemon-reload"}, launch.EnvList(d.Env), nil, d.Stderr, d.Stderr); err != nil {
			return fail(d, err)
		}
	}
	if linkErr != nil {
		return fail(d, fmt.Errorf("launcher links in %s: %w", w.cfg.LinkDir, linkErr))
	}
	return exitOK
}

// tmpfilesRule is the tmpfiles.d rule file setup install writes, by name.
func tmpfilesRule(w *world) map[string]string {
	return map[string]string{setup.TmpfilesName: setup.TmpfilesContent(w.cfg.TmpDir)}
}
