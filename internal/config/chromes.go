package config

import (
	"fmt"
	"maps"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/mithro/go-claude-profile/internal/colour"
)

// The two kinds of Chrome.
const (
	ChromeAccount = "account" // belongs to one Claude account
	ChromePurpose = "purpose" // made for one job, always fresh
)

// Chrome is one named agent browser: one user-data-dir run by claude-chrome.
// An account Chrome sets only Account; a purpose Chrome sets Purpose and
// Account, and optionally Hosts, Home (on one of Hosts) and Color, which
// overrides the account's colour.
type Chrome struct {
	Account string         `json:"account"`
	Purpose string         `json:"purpose"`
	Hosts   []string       `json:"hosts"`
	Home    string         `json:"home"`
	Color   *colour.Colour `json:"color"`
	// CDP starts it with the DevTools protocol on a pipe, served to this
	// user only by a broker in its scope (claude-chrome cdp).
	CDP bool `json:"cdp"`
}

// Kind is ChromeAccount or ChromePurpose.
func (c Chrome) Kind() string {
	if c.Purpose != "" {
		return ChromePurpose
	}
	return ChromeAccount
}

// ProfileNameSeparator joins a Chrome profile name's usage and account.
const ProfileNameSeparator = " · "

// Usage is what the Chrome is for, as its Chrome profile name says it: the
// purpose in title case with dashes as spaces ("google-docs": "Google
// Docs"), or "Generic" for an account Chrome, followed by " CDP" for a CDP
// Chrome (an account Chrome's is only "CDP").
func (c Chrome) Usage() string {
	// w[:1] is one whole character only because validateChromes holds a
	// purpose to profileNameRE (ASCII lower-case letters, digits and
	// dashes); a purpose with other characters would need rune handling.
	var words []string
	for _, w := range strings.Split(c.Purpose, "-") {
		if w != "" {
			words = append(words, strings.ToUpper(w[:1])+w[1:])
		}
	}
	switch {
	case len(words) > 0 && c.CDP:
		words = append(words, "CDP")
	case c.CDP:
		words = []string{"CDP"}
	case len(words) == 0:
		words = []string{"Generic"}
	}
	return strings.Join(words, " ")
}

// ProfileName is the name claude-chrome gives the Chrome's profile, which
// Chrome shows in its profile menu and picker: the usage and the account,
// "Discord · me@example.com", or the usage alone for a Chrome without an
// account.
func (c Chrome) ProfileName() string {
	if c.Account == "" {
		return c.Usage()
	}
	return c.Usage() + ProfileNameSeparator + c.Account
}

// UserDataDir is the Chrome's user-data-dir, derived from its name:
// ~/.config/chrome-nested-<name> for an account Chrome and
// ~/.config/chrome-purpose-<name> for a purpose Chrome.
func (c Chrome) UserDataDir(home, name string) string {
	prefix := "chrome-nested-"
	if c.Kind() == ChromePurpose {
		prefix = "chrome-purpose-"
	}
	return filepath.Join(home, ".config", prefix+name)
}

// Display modes.
const (
	DisplayAuto   = "auto"
	DisplayXephyr = "xephyr"
	DisplayVNC    = "vnc"
)

var displayModes = []string{DisplayAuto, DisplayXephyr, DisplayVNC}

// Display is this host's setting for where Chromes' windows appear.
type Display struct {
	Mode       string `json:"mode"`        // DisplayAuto when unset
	Limits     Limits `json:"limits"`      // each Chrome scope's limits
	VNCDisplay *int   `json:"vnc_display"` // nil: the lowest free from :50 up
}

// hostRE is a dotted host name whose last label starts with a letter, as
// nested_chrome.py required: no single labels such as localhost, and no IP
// literals, which a host limit could not mean.
var hostRE = regexp.MustCompile(`^(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z](?:[a-z0-9-]{0,61}[a-z0-9])$`)

// BaseHosts are allowed in every host-limited Chrome: the Claude extension,
// its login and updates. A home may be on one of them.
var BaseHosts = []string{"claude.ai", "claude.com", "anthropic.com", "claudeusercontent.com",
	"challenges.cloudflare.com", "clients2.google.com", "clients2.googleusercontent.com",
	"update.googleapis.com", "gvt1.com"}

func validHost(h string) bool { return len(h) <= 253 && hostRE.MatchString(h) }

// homeHost is an https URL's lower-cased host name; ok is false if s is not
// an https URL.
func homeHost(s string) (host string, ok bool) {
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil {
		return "", false
	}
	return strings.ToLower(u.Hostname()), true
}

// onHosts reports whether host is one of hosts or a subdomain of one.
func onHosts(host string, hosts []string) bool {
	return slices.ContainsFunc(hosts, func(h string) bool { return host == h || strings.HasSuffix(host, "."+h) })
}

// ValidChromeName reports whether name may name a Chrome: the profile-name
// pattern. Unlike profiles, "tmp" is allowed.
func ValidChromeName(name string) error {
	if !profileNameRE.MatchString(name) {
		return fmt.Errorf("invalid Chrome name %q: use lower-case letters, digits and dashes, starting with a letter or digit", name)
	}
	return nil
}

func (f *File) validateChromes() error {
	purposes := map[string]string{}
	for _, name := range f.ChromeNames() {
		c := f.Chromes[name]
		if err := ValidChromeName(name); err != nil {
			return fmt.Errorf("chromes: %w", err)
		}
		c.Account = strings.TrimSpace(c.Account)
		f.Chromes[name] = c
		if c.Account == "" {
			return fmt.Errorf("chromes.%s: account is required", name)
		}
		if c.Purpose == "" {
			if c.Hosts != nil || c.Home != "" {
				return fmt.Errorf("chromes.%s: hosts and home need purpose (an account Chrome has only account)", name)
			}
			if c.Color != nil {
				return fmt.Errorf("chromes.%s: color is only for a purpose Chrome; an account Chrome has its account's colour, so set it under accounts", name)
			}
		} else {
			if !profileNameRE.MatchString(c.Purpose) {
				return fmt.Errorf("chromes.%s: invalid purpose %q: use lower-case letters, digits and dashes", name, c.Purpose)
			}
			if other, ok := purposes[c.Purpose]; ok {
				return fmt.Errorf("chromes: purpose %q is used by both %s and %s; there is one Chrome per purpose", c.Purpose, other, name)
			}
			purposes[c.Purpose] = name
			if c.Hosts != nil && len(c.Hosts) == 0 {
				return fmt.Errorf("chromes.%s: hosts is empty; leave it out for no host limit", name)
			}
			for _, h := range c.Hosts {
				if !validHost(h) {
					return fmt.Errorf("chromes.%s: hosts: %q is not a bare host name (a dotted name such as discord.com: lower case, no scheme, port, path, wildcard or IP address)", name, h)
				}
			}
			if c.Home != "" {
				host, ok := homeHost(c.Home)
				if !ok {
					return fmt.Errorf("chromes.%s: home %q is not an https URL", name, c.Home)
				}
				if c.Hosts != nil && !onHosts(host, c.Hosts) && !onHosts(host, BaseHosts) {
					return fmt.Errorf("chromes.%s: home %q is not on one of its hosts (%s)", name, c.Home, strings.Join(c.Hosts, ", "))
				}
			}
		}
		if c.Color != nil {
			if err := c.Color.Validate(); err != nil {
				return fmt.Errorf("chromes.%s.color: %w", name, err)
			}
		}
	}
	return nil
}

func (f *File) validateProfileChromes(profile string, names []string) error {
	seen := map[string]bool{}
	for _, n := range names {
		if _, ok := f.Chromes[n]; !ok {
			return fmt.Errorf("profiles.%s.chromes: no Chrome named %q in chromes", profile, n)
		}
		if seen[n] {
			return fmt.Errorf("profiles.%s.chromes: %q is listed twice", profile, n)
		}
		seen[n] = true
	}
	return nil
}

func (d Display) validate() error {
	if d.Mode != "" && !slices.Contains(displayModes, d.Mode) {
		return fmt.Errorf("display.mode: %q is not one of %s", d.Mode, strings.Join(displayModes, ", "))
	}
	if err := checkLimits("display.limits", d.Limits); err != nil {
		return err
	}
	if n := d.VNCDisplay; n != nil && (*n < 0 || *n > 99) {
		return fmt.Errorf("display.vnc_display: %d is not from 0 to 99", *n)
	}
	return nil
}

// ChromeNames lists the Chromes, sorted.
func (f *File) ChromeNames() []string { return slices.Sorted(maps.Keys(f.Chromes)) }

// ProfileChromes is the Chromes a profile may use, default first; never nil.
func (f *File) ProfileChromes(profile string) []string {
	out := slices.Clone(f.Profiles[profile].Chromes)
	if out == nil {
		out = []string{}
	}
	return out
}

// ConfiguredColours lists every colour set in the file: the accounts', then
// the Chromes' by name.
func (f *File) ConfiguredColours() []colour.Colour {
	var out []colour.Colour
	for _, a := range f.Accounts {
		if a.Color != nil {
			out = append(out, *a.Color)
		}
	}
	for _, n := range f.ChromeNames() {
		if c := f.Chromes[n].Color; c != nil {
			out = append(out, *c)
		}
	}
	return out
}

// Colour sources.
const (
	ColourFromConfig   = "config"
	ColourFromFallback = "fallback"
)

// ColourFor is an account's colour, and where it came from: the accounts
// entry for that email (trimmed, ignoring case) if it has a colour, else the
// fallback palette, which never shares a colour with a configured one.
func (f *File) ColourFor(email string) (colour.Colour, string) {
	email = strings.TrimSpace(email)
	for _, a := range f.Accounts {
		if a.Color != nil && strings.EqualFold(a.Email, email) {
			return *a.Color, ColourFromConfig
		}
	}
	return colour.Fallback(email, f.ConfiguredColours()), ColourFromFallback
}

// ChromeColour is a Chrome's effective colour: a purpose Chrome's own color,
// else its account's (ColourFor).
func (f *File) ChromeColour(name string) colour.Colour {
	c := f.Chromes[name]
	if c.Color != nil {
		return *c.Color
	}
	col, _ := f.ColourFor(c.Account)
	return col
}
