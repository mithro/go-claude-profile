package cli

import (
	"fmt"
	"strings"

	"github.com/mithro/go-claude-profile/internal/launch"
	"github.com/mithro/go-claude-profile/internal/managed"
	"github.com/mithro/go-claude-profile/internal/setup"
	"github.com/mithro/go-claude-profile/internal/slice"
	"github.com/mithro/go-claude-profile/internal/tmpdir"
	"github.com/mithro/go-claude-profile/internal/usage"
)

const tmpfilesTimer = "systemd-tmpfiles-clean.timer"

var tmpfilesTimerEnable = []string{"systemctl", "--user", "enable", "--now", tmpfilesTimer}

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

// setupApply installs (or, with dryRun, reports) the slice units and the
// tmpfiles.d rule, and removes the launcher symlinks an earlier version
// made in link_dir for launch presets that are named after nothing now
// (keptLinks): this version makes none. With dryRun it fails if anything
// would change; either way it fails if a path is not ours.
func setupApply(d Deps, w *world, dryRun bool) int {
	if err := d.CheckTmp(w.cfg.TmpDir, d.UID); err != nil {
		return fail(d, usage.Errorf("%v", err))
	}
	if !dryRun {
		if err := tmpdir.Ensure(w.cfg.TmpDir); err != nil {
			return fail(d, err)
		}
	}
	units, err := managed.Sync(slice.UnitDir(d.Env, w.home), slice.Desired(w.profiles, w.cfg), dryRun)
	if err != nil {
		return fail(d, err)
	}
	rule, err := managed.Sync(setup.TmpfilesDir(d.Env, w.home), tmpfilesRule(w), dryRun)
	if err != nil {
		return fail(d, err)
	}
	links, err := setup.SyncLinks(w.cfg.LinkDir, d.Self, nil, keptLinks(w), dryRun)
	if err != nil {
		return fail(d, err)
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
	report(removed, links.Removed)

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
	}
	bad := len(units.Foreign)+len(rule.Foreign)+len(links.Foreign) > 0
	if dryRun && (units.Changed() || rule.Changed() || len(links.Created)+len(links.Removed) > 0) {
		bad = true
	}
	if bad {
		return exitFail
	}
	return exitOK
}

// keptLinks names the launcher links setup install and uninstall leave in
// link_dir although they look like setup's own (a symlink to this program
// named claude-<x>): those where <x> is a profile or a config, the two
// built-in configs included. They are what the next step of the names
// design makes (claude-XXX is the profile XXX, one link per profile and
// per config), so they are not taken away now to be made again then.
func keptLinks(w *world) []string {
	var keep []string
	for _, p := range w.profiles {
		keep = append(keep, setup.LinkName(p.Name))
	}
	for _, n := range w.cfg.ConfigNames() {
		keep = append(keep, setup.LinkName(n))
	}
	return keep
}

// setupUninstall removes the slice units, the tmpfiles.d rule and the
// launcher links setup install would remove: a link named after a profile
// or a config (keptLinks) was not made by an install that removes links,
// and stays.
func setupUninstall(d Deps, w *world) int {
	units, err := managed.Remove(slice.UnitDir(d.Env, w.home), "claude*.slice")
	if err != nil {
		return fail(d, err)
	}
	rules, err := managed.Remove(setup.TmpfilesDir(d.Env, w.home), setup.TmpfilesName)
	if err != nil {
		return fail(d, err)
	}
	links, err := setup.RemoveLinks(w.cfg.LinkDir, d.Self, keptLinks(w), false)
	if err != nil {
		return fail(d, err)
	}
	for _, group := range [][]string{units, rules, links.Removed} {
		for _, p := range group {
			fmt.Fprintf(d.Stdout, "%-12s %s\n", "removed", p)
		}
	}
	for _, p := range links.Kept {
		fmt.Fprintf(d.Stdout, "%-12s %s\n", "kept", p)
	}
	fmt.Fprintf(d.Stdout, "The temp directory %s is left in place.\n", w.cfg.TmpDir)
	if len(units) > 0 {
		if err := d.Run([]string{"systemctl", "--user", "daemon-reload"}, launch.EnvList(d.Env), nil, d.Stderr, d.Stderr); err != nil {
			return fail(d, err)
		}
	}
	return exitOK
}

// tmpfilesRule is the tmpfiles.d rule file setup install writes, by name.
func tmpfilesRule(w *world) map[string]string {
	return map[string]string{setup.TmpfilesName: setup.TmpfilesContent(w.cfg.TmpDir)}
}
