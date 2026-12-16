package cli

import (
	"flag"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/mithro/go-claude-profile/internal/chromeproc"
	"github.com/mithro/go-claude-profile/internal/colour"
	"github.com/mithro/go-claude-profile/internal/menu"
	"github.com/mithro/go-claude-profile/internal/profile"
	"github.com/mithro/go-claude-profile/internal/usage"
)

func init() {
	register(command{"list", "list accounts, profiles and configs [--json]", cmdList})
}

type listOutput struct {
	Accounts       []string     `json:"accounts"`
	AccountDetails []accountOut `json:"account_details"`
	Profiles       []profileOut `json:"profiles"`
	Configs        []configOut  `json:"configs"`
	Chromes        []chromeOut  `json:"chromes"`
}

type accountOut struct {
	Email string        `json:"email"`
	Color colour.Colour `json:"color"`
	// ColorName is the colour's name when it is one of colour.Named,
	// else "".
	ColorName   string `json:"color_name"`
	ColorSource string `json:"color_source"`
}

// accountOf is an account as list --json and colour --show --json have it.
func (w *world) accountOf(email string) accountOut {
	c, src := w.cfg.ColourFor(email)
	return accountOut{Email: email, Color: c, ColorName: colour.NameOf(c), ColorSource: src}
}

// accountEmails is every account: the ones profiles are logged into, as
// the profiles spell them, then the others of config.json's accounts;
// sorted without case.
func (w *world) accountEmails() []string {
	out := []string{}
	seen := map[string]bool{}
	add := func(a string) {
		if k := strings.ToLower(a); a != "" && !seen[k] {
			seen[k] = true
			out = append(out, a)
		}
	}
	for _, p := range w.profiles {
		add(p.Account)
	}
	for _, a := range w.cfg.AccountEmails() {
		add(a)
	}
	slices.SortFunc(out, func(a, b string) int { return strings.Compare(strings.ToLower(a), strings.ToLower(b)) })
	return out
}

type profileOut struct {
	Name    string `json:"name"`
	Dir     string `json:"dir"`
	Default bool   `json:"default"`
	// Reserved: the profile is Claude Desktop's; nothing is started in it.
	Reserved        bool     `json:"reserved"`
	Account         string   `json:"account"`
	ExpectedAccount string   `json:"expected_account,omitempty"`
	LoggedIn        bool     `json:"logged_in"`
	Note            string   `json:"note,omitempty"`
	Chromes         []string `json:"chromes"`
}

// configOut is one config a profile can be made from: the two built in
// (default, clean), then config.json's by name. From is its base: clean, a
// profile's name, or a directory.
type configOut struct {
	Name string `json:"name"`
	From string `json:"from"`
}

type chromeOut struct {
	Name    string        `json:"name"`
	Kind    string        `json:"kind"`
	Account string        `json:"account"`
	Purpose string        `json:"purpose,omitempty"`
	Hosts   []string      `json:"hosts,omitempty"`
	Home    string        `json:"home,omitempty"`
	Dir     string        `json:"dir"`
	Running bool          `json:"running"`
	PID     int           `json:"pid,omitempty"`
	Display string        `json:"display,omitempty"`
	Color   colour.Colour `json:"color"`
	CDP     bool          `json:"cdp,omitempty"`
	// ProfileName is the name claude-chrome start gives its Chrome profile.
	ProfileName string `json:"profile_name"`
}

func cmdList(args []string, d Deps) int {
	fs := flag.NewFlagSet("list", flag.ContinueOnError)
	fs.SetOutput(d.Stderr)
	asJSON := fs.Bool("json", false, "print JSON")
	if code, ok := parseFlags(fs, args); !ok {
		return code
	}
	if fs.NArg() != 0 {
		return fail(d, usage.Errorf("list takes no arguments"))
	}
	w, err := load(d)
	if err != nil {
		return fail(d, err)
	}
	warnLimitsWithoutEffect(d, w)
	if *asJSON {
		var procs []chromeproc.Process
		if len(w.cfg.Chromes) > 0 {
			if procs, err = chromeproc.Scan(chromeproc.Roots{ProcRoot: d.ProcRoot, UID: d.UID, Home: w.home, ConfigHome: filepath.Join(w.home, ".config")}); err != nil {
				warn(d, "cannot scan running Chromes: %v", err)
			}
		}
		return writeJSON(d, buildList(w, procs))
	}
	groups := menu.Build(w.profiles, w.cfg)
	if colourOn(d, d.Stdout) {
		menu.Colourise(groups, w.xterm)
	}
	for _, g := range groups {
		fmt.Fprintln(d.Stdout, g.Title())
		for _, e := range g.Entries {
			if e.Item.Kind != menu.KindNew {
				fmt.Fprintf(d.Stdout, "  %s\n", e.Label)
			}
		}
	}
	// What new and apply take as --config: the two built in, then
	// config.json's.
	fmt.Fprintln(d.Stdout, "configs")
	for _, n := range w.cfg.ConfigNames() {
		t, _ := w.cfg.ConfigNamed(n)
		fmt.Fprintf(d.Stdout, "  %-16s from %s\n", n, w.tilde(t.From))
	}
	return exitOK
}

// buildList assembles list --json; procs are the running Chrome browsers.
func buildList(w *world, procs []chromeproc.Process) listOutput {
	out := listOutput{Accounts: w.accountEmails(), AccountDetails: []accountOut{}, Profiles: []profileOut{},
		Configs: []configOut{}, Chromes: []chromeOut{}}
	for _, a := range out.Accounts {
		out.AccountDetails = append(out.AccountDetails, w.accountOf(a))
	}
	for _, p := range w.profiles {
		out.Profiles = append(out.Profiles, profileOut{Name: p.Name, Dir: p.Dir, Default: p.Default, Reserved: p.Reserved(), Account: p.Account,
			ExpectedAccount: p.Expected, LoggedIn: p.Account != "" && !profile.LoginLapsed(p.Dir), Note: p.Note, Chromes: w.cfg.ProfileChromes(p.Name)})
	}
	for _, n := range w.cfg.ConfigNames() {
		t, _ := w.cfg.ConfigNamed(n)
		out.Configs = append(out.Configs, configOut{Name: n, From: t.From})
	}
	for _, n := range w.cfg.ChromeNames() {
		c := w.cfg.Chromes[n]
		co := chromeOut{Name: n, Kind: c.Kind(), Account: c.Account, Purpose: c.Purpose, Hosts: c.Hosts, Home: c.Home,
			CDP: c.CDP, Dir: c.UserDataDir(w.home, n), Color: w.cfg.ChromeColour(n), ProfileName: c.ProfileName()}
		if p, ok := chromeproc.ByUserDataDir(procs, co.Dir); ok {
			co.Running, co.PID, co.Display = true, p.PID, p.Display()
		}
		out.Chromes = append(out.Chromes, co)
	}
	return out
}
