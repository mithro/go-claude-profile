package cli

import (
	"errors"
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
	"github.com/mithro/go-claude-profile/internal/slice"
	"github.com/mithro/go-claude-profile/internal/usage"
)

func init() {
	register(command{"doctor", "check that launching will work", cmdDoctor})
}

func cmdDoctor(args []string, d Deps) int {
	if len(args) != 0 {
		return fail(d, usage.Errorf("doctor takes no arguments"))
	}
	w, err := load(d)
	var cerr configError
	switch {
	case errors.As(err, &cerr):
		// A config this binary cannot read is a failed check. An unknown key
		// usually means the config was written for a newer claude-profile.
		fmt.Fprintf(d.Stdout, "FAIL  config: %v\n", err)
		if key, ok := config.UnknownField(err); ok {
			fmt.Fprintf(d.Stdout, "      the config uses a key this %s (%s) doesn't know (%q): "+
				"a newer %s's key, or a typo; upgrade the package or fix the key\n", toolName, Version, key, toolName)
		}
		return exitFail
	case err != nil:
		return fail(d, err)
	}
	failed := false
	check := func(name string, err error) {
		if err != nil {
			failed = true
			fmt.Fprintf(d.Stdout, "FAIL  %s: %v\n", name, err)
			return
		}
		fmt.Fprintf(d.Stdout, "ok    %s\n", name)
	}

	claude, err := launch.ResolveClaude(w.cfg.ClaudePath, d.Env["PATH"], w.home, d.Self)
	check("claude binary "+claude, err)
	if path, err := d.LookPath("systemd-run"); err != nil {
		check("systemd-run --user", err)
	} else {
		check("systemd-run --user", d.Run([]string{path, "--user", "--scope", "--collect", "--quiet", "true"},
			launch.EnvList(d.Env), nil, d.Stdout, d.Stdout))
	}
	check("cgroup controllers delegated", checkControllers(d))
	check("temp directory "+w.cfg.TmpDir, d.CheckTmp(w.cfg.TmpDir, d.UID))
	check("slice units", checkSlices(d, w))
	if err := d.Run([]string{"systemctl", "--user", "is-active", "--quiet", tmpfilesTimer},
		launch.EnvList(d.Env), nil, d.Stdout, d.Stdout); err != nil {
		check("tmpfiles cleanup timer", fmt.Errorf("%w (run: %s)", err, strings.Join(tmpfilesTimerEnable, " ")))
	} else {
		check("tmpfiles cleanup timer", nil)
	}
	for _, p := range w.profiles {
		switch {
		case p.Mismatch():
			check("profile "+p.Name, fmt.Errorf("logged in as %s, expected %s", p.Account, p.Expected))
		case p.Account == "":
			fmt.Fprintf(d.Stdout, "note  profile %s is not logged in %s\n", p.Name, p.Note)
		default:
			check("profile "+p.Name+" ("+p.Account+")", nil)
		}
	}
	for _, name := range w.cfg.ConfigNames() {
		var err error
		if c := w.cfg.Configs[name]; !hasProfile(w.profiles, c.Profile) {
			err = fmt.Errorf("names profile %q, which does not exist", c.Profile)
		}
		check("config "+name, err)
	}
	for _, name := range w.cfg.ChromeNames() {
		c := w.cfg.Chromes[name]
		check("chrome "+name+" ("+c.Account+")", checkChromeAccount(w, name, c))
		if !knownAccount(w, c.Account) {
			fmt.Fprintf(d.Stdout, "warn  chrome %s: its account %s is neither in accounts nor logged in to any profile\n", name, c.Account)
		}
	}
	if failed {
		return exitFail
	}
	return exitOK
}

// checkChromeAccount compares a Chrome's account with that of every profile
// listing it: the profile's configured account, else the one it is logged in
// to. A session can only use a browser signed in to its own account.
func checkChromeAccount(w *world, name string, c config.Chrome) error {
	var bad []string
	for _, pn := range slices.Sorted(maps.Keys(w.cfg.Profiles)) {
		pc := w.cfg.Profiles[pn]
		if !slices.Contains(pc.Chromes, name) {
			continue
		}
		acct := pc.Account
		if acct == "" {
			if p, ok := profile.Find(w.profiles, pn); ok {
				acct = p.Account
			}
		}
		if acct != "" && !strings.EqualFold(acct, c.Account) {
			bad = append(bad, fmt.Sprintf("profile %s is %s", pn, acct))
		}
	}
	if len(bad) > 0 {
		return fmt.Errorf("its account is %s, but %s", c.Account, strings.Join(bad, "; "))
	}
	return nil
}

func hasProfile(ps []profile.Profile, name string) bool {
	_, ok := profile.Find(ps, name)
	return ok
}

func checkControllers(d Deps) error {
	path := filepath.Join(d.CgroupRoot, "user.slice", fmt.Sprintf("user-%d.slice", d.UID),
		fmt.Sprintf("user@%d.service", d.UID), "cgroup.controllers")
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	have := strings.Fields(string(data))
	var missing []string
	for _, c := range []string{"cpu", "memory", "pids"} {
		if !slices.Contains(have, c) {
			missing = append(missing, c)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("not delegated to the user manager: %s", strings.Join(missing, ", "))
	}
	return nil
}

func checkSlices(d Deps, w *world) error {
	res, err := managed.Sync(slice.UnitDir(d.Env, w.home), slice.Desired(w.profiles, w.cfg), true)
	if err != nil {
		return err
	}
	if len(res.Foreign) > 0 {
		return fmt.Errorf("not managed by %s: %s", toolName, strings.Join(res.Foreign, ", "))
	}
	if res.Changed() {
		return errors.New("out of date; run claude-profile setup install")
	}
	return nil
}

// knownAccount reports whether email is in accounts or logged in to a profile.
func knownAccount(w *world, email string) bool {
	match := func(a string) bool { return strings.EqualFold(strings.TrimSpace(a), email) }
	return slices.ContainsFunc(w.cfg.AccountEmails(), match) ||
		slices.ContainsFunc(w.profiles, func(p profile.Profile) bool { return match(p.Account) })
}
