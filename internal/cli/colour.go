package cli

import (
	"flag"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"github.com/mithro/go-claude-profile/internal/colour"
	"github.com/mithro/go-claude-profile/internal/config"
	"github.com/mithro/go-claude-profile/internal/tui"
	"github.com/mithro/go-claude-profile/internal/usage"
)

func init() {
	register(command{"colour", "show, set or clear an account's colour: colour [ACCOUNT] [VALUE | --next | --show | --clear]", cmdColour})
	// The config key's spelling works too; help lists the one above.
	register(command{"color", "", cmdColour})
}

// colourUsage is the one line a usage error ends with.
const colourUsage = "usage: " + toolName + " colour [ACCOUNT] [VALUE | --next | --show | --clear] (" + toolName + " colour --help says more)\n"

const colourHelp = "usage: " + toolName + " colour ACCOUNT [VALUE] [--light HEX] [--dark HEX]\n" +
	"                             [--xterm N]\n" +
	"       " + toolName + " colour ACCOUNT --next\n" +
	"       " + toolName + " colour [ACCOUNT] --show [--json]\n" +
	"       " + toolName + " colour\n" +
	"       " + toolName + " colour ACCOUNT --clear\n" + `
Sets the colour of an account (its email): the colour of its heading in the
picker and in list, of the status line, and of its Chromes' theme. It is
written to config.local.json, as the "color" of the account's entry in
"accounts". "color" is the same command.

A colour has three values: light and dark (#rrggbb, for light and for dark
backgrounds) and xterm (an xterm-256 number, 16 to 255, for terminals).

  VALUE         one of them, from which the other two are made:
                  a hex value (d75f00, or '#d75f00' in quotes: an unquoted #
                  starts a comment in a shell): it is light, dark is it
                  made a little lighter, and xterm is the xterm-256 colour
                  that looks nearest to it;
                  an xterm number, 16 to 255: light is that colour's own
                  value, and dark is it made a little lighter.
                or a name, which gives all three: a colour of Chrome's theme
                picker, with the terminal colour that looks like it:
                  blue, grey, navy, steel-blue, slate, teal, green, sage,
                  citron, orange, brown, rose, mauve, pink, violet
                (in any case; steel-blue also as steel, "steel blue" or
                steelblue, grey also as gray). These are not the colours of
                the list below, where some of the names are used too.
  --light HEX   use this value for light, whatever VALUE would give
  --dark HEX    the same for dark
  --xterm N     the same for xterm
                Without VALUE these change those values of the colour the
                account has and keep the others. For an account without a
                colour the missing values are made from --light, else from
                --xterm.
  (nothing)     at a terminal: choose from a list of colours that no other
                account has (arrow keys, Enter; q leaves without changing
                anything, with exit status 1). Elsewhere it is an error.
  --next        give the account the first of the named colours that no
                other account has, in the order above and without grey, navy,
                steel-blue, sage and mauve, which look too much like another
                of them in a terminal. It takes no VALUE.
  --show        print the account's colour and change nothing; for an
                account without one, the colour reserved for such accounts.
                A colour that is one of the named ones, in all three
                values, is shown with its name. Without ACCOUNT: every
                account's colour, in the order of their emails; so does
                the command with no argument at all.
  --json        with --show: {"email", "color": {"light", "dark", "xterm"},
                "color_name": the name or "", "color_source": "config" or
                "fallback"}; without ACCOUNT, a list of them
  --clear       remove the colour; the account stays in "accounts"

The colour reserved for accounts without one (xterm 243, #767676) is
refused, and so is a light or dark that looks like it (777777), and a hex
value whose nearest xterm colour is 243 unless --xterm gives another.
After -- every argument is ACCOUNT or VALUE. An account that is in no
profile and not in "accounts" is added to "accounts". The picker and list
show a new colour at once, the status line within half a minute, and a
Chrome that is running keeps its theme until it is stopped and started
again.
`

func cmdColour(args []string, d Deps) int {
	// After -- nothing is a flag: all of it is ACCOUNT and VALUE.
	flags, after := args, []string(nil)
	if i := colourTerminator(args); i >= 0 {
		flags, after = args[:i], args[i+1:]
	}
	for _, a := range flags {
		if a == "-h" || a == "--help" || a == "-help" {
			fmt.Fprint(d.Stdout, colourHelp)
			return exitOK
		}
	}
	fs := flag.NewFlagSet("colour", flag.ContinueOnError)
	fs.SetOutput(d.Stderr)
	fs.Usage = func() { fmt.Fprint(d.Stderr, colourUsage) }
	light := fs.String("light", "", "")
	dark := fs.String("dark", "", "")
	xterm := fs.String("xterm", "", "")
	show := fs.Bool("show", false, "")
	asJSON := fs.Bool("json", false, "")
	clear := fs.Bool("clear", false, "")
	next := fs.Bool("next", false, "")
	// The flags may come before, between and after ACCOUNT and VALUE.
	var pos []string
	for rest := flags; ; {
		if code, ok := parseFlags(fs, rest); !ok {
			return code
		}
		if fs.NArg() == 0 {
			break
		}
		pos = append(pos, fs.Arg(0))
		rest = fs.Args()[1:]
	}
	pos = append(pos, after...)
	given := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { given[f.Name] = true })
	parts := given["light"] || given["dark"] || given["xterm"]
	value := ""
	if len(pos) == 2 {
		// Trimmed as ACCOUNT is; an empty one is still a VALUE, and not
		// a colour.
		if value = strings.TrimSpace(pos[1]); value == "" {
			return fail(d, notAColour("VALUE", pos[1]))
		}
	}
	// Without ACCOUNT, --show is about every account; so is the command
	// with nothing at all.
	all := len(pos) == 0 && (*show || len(given) == 0)
	switch {
	case *asJSON && !*show:
		return fail(d, usage.Errorf("--json goes with --show"))
	case len(pos) > 2 || len(pos) == 0 && !all:
		return fail(d, usage.Errorf("an account (its email) and at most one colour are expected\n%s", strings.TrimSuffix(colourUsage, "\n")))
	case *show && *clear, (*show || *clear) && (len(pos) == 2 || parts):
		return fail(d, usage.Errorf("--show and --clear each stand alone: neither takes a colour, nor the other\n%s", strings.TrimSuffix(colourUsage, "\n")))
	case *next && (*show || *clear || len(pos) == 2 || parts):
		return fail(d, usage.Errorf("--next stands alone: it chooses the colour, so it takes no VALUE, --light, --dark or --xterm, and neither --show nor --clear\n%s", strings.TrimSuffix(colourUsage, "\n")))
	}
	w, err := load(d)
	if err != nil {
		return fail(d, err)
	}
	if all {
		accounts := []accountOut{}
		for _, email := range w.accountEmails() {
			accounts = append(accounts, w.accountOf(email))
		}
		if *asJSON {
			return writeJSON(d, accounts)
		}
		if len(accounts) == 0 {
			fmt.Fprintf(d.Stderr, "There are no accounts: no profile is logged in, and the configuration has none in accounts.\n")
		}
		for i, a := range accounts {
			if i > 0 {
				fmt.Fprintln(d.Stdout)
			}
			showColour(d, a)
		}
		return exitOK
	}
	acct, err := w.colourAccount(pos[0])
	if err != nil {
		return fail(d, err)
	}
	path := config.Path(d.Env, w.home)
	switch {
	case *show:
		if !acct.known() {
			warn(d, "%s is in no profile and not in accounts", acct.email)
		}
		if *asJSON {
			return writeJSON(d, w.accountOf(acct.email))
		}
		showColour(d, w.accountOf(acct.email))
		return exitOK
	case *clear:
		if acct.current == nil {
			fmt.Fprintf(d.Stderr, "%s has no colour in the configuration: nothing was changed.\n", acct.email)
			return exitOK
		}
		if err := config.ClearAccountColour(path, w.home, acct.email); err != nil {
			return fail(d, err)
		}
		printColour(d, acct.email, "colour removed; it now has the colour reserved for accounts without one", colour.Reserved)
		fmt.Fprintf(d.Stderr, "Written to %s. %s stays in accounts.\n", w.tilde(path), acct.email)
		w.colourFollows(d, acct.email)
		return exitOK
	}

	var c colour.Colour
	nextName := ""
	if *next {
		n, ok := colour.NextDefault(func(c colour.Colour) bool { return w.colourOfAnother(acct, c) })
		if !ok {
			return fail(d, fmt.Errorf("other accounts have every colour that --next gives: give one (%s colour %s VALUE)", toolName, acct.email))
		}
		c, nextName = n.Colour, n.Name
	} else if value == "" && !parts {
		tty, why := pickerTerminal(d)
		if tty == nil {
			return fail(d, usage.Errorf("give a colour (VALUE, --next, or --light, --dark, --xterm), --show or --clear: the list of colours to choose from needs a terminal, and %s\n%s",
				why, strings.TrimSuffix(colourUsage, "\n")))
		}
		defer tty.Close()
		choices, current, note := w.colourChoices(acct)
		if len(choices) == 0 {
			return fail(d, fmt.Errorf("other accounts have every colour of the list: give one (%s colour %s VALUE)", toolName, acct.email))
		}
		m := tui.NewColours(acct.email, choices, current)
		m.Note, m.Colour = note, d.Env["NO_COLOR"] == ""
		act, err := tui.RunColours(tty, m)
		if err != nil {
			return fail(d, fmt.Errorf("the list of colours: %w", err))
		}
		chosen, ok := m.Chosen()
		if act.Kind != tui.ActColour || !ok {
			// Left with q, Esc or Ctrl-C, or the terminal went away:
			// nothing is changed and nothing printed, as for the picker.
			return exitFail
		}
		c = colour.Colour{Light: chosen.Light, Dark: chosen.Dark, Xterm: chosen.Xterm}
	} else if c, err = buildColour(value, *light, *dark, *xterm, given, acct.current); err != nil {
		return fail(d, err)
	}
	// Refused here, before anything is written, with what the config's
	// own check would say.
	if err := c.Validate(); err != nil {
		return fail(d, usage.Errorf("%v", err))
	}
	if c.CheckNotNearReserved() != nil {
		// A dark value the command made itself can be given instead.
		or := ""
		if !given["dark"] && colour.LooksReserved(c.Dark) && !colour.LooksReserved(c.Light) && c.Xterm != colour.ReservedXterm {
			or = ", or give the value for dark backgrounds with --dark HEX"
		}
		return fail(d, usage.Errorf("%s: an account shown in it would look like one that has no colour. Choose another colour%s", reservedValues(c), or))
	}
	if acct.current != nil && *acct.current == c {
		printColour(d, acct.email, "it already has this colour; nothing was changed", c)
		return exitOK
	}
	if err := config.SetAccountColour(path, w.home, acct.email, c); err != nil {
		return fail(d, err)
	}
	printColour(d, acct.email, "colour set", c)
	if nextName != "" {
		fmt.Fprintf(d.Stderr, "It is %s, the first of the named colours that no other account has.\n", nextName)
	}
	fmt.Fprintf(d.Stderr, "Written to %s.\n", w.tilde(path))
	switch {
	case !acct.known():
		fmt.Fprintf(d.Stderr, "%s is in no profile and was not in accounts: it was added to accounts, which makes it one the picker and list show.\n", acct.email)
	case !acct.listed:
		fmt.Fprintf(d.Stderr, "%s was not in accounts: it was added there, to hold the colour.\n", acct.email)
	}
	for _, a := range w.cfg.Accounts {
		if a.Color == nil || strings.EqualFold(a.Email, acct.email) {
			continue
		}
		if same := sameColour(*a.Color, c); same != "" {
			warn(d, "%s has the same %s: the two accounts will look alike there", a.Email, same)
		}
	}
	w.colourFollows(d, acct.email)
	return exitOK
}

// colourAccount is the account a colour command is about.
type colourAccount struct {
	email    string         // as a profile spells it, else config.json, else as given
	listed   bool           // it has an entry in accounts
	profiles []string       // the profiles logged into it
	current  *colour.Colour // the colour it has in config.json, if any
}

func (a colourAccount) known() bool { return a.listed || len(a.profiles) > 0 }

// colourAccount finds the account named by arg, an email, compared as
// config.json compares accounts: without case and the space around it.
func (w *world) colourAccount(arg string) (colourAccount, error) {
	email := strings.TrimSpace(arg)
	local, domain, _ := strings.Cut(email, "@")
	blank := strings.ContainsFunc(email, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) })
	if local == "" || domain == "" || strings.Contains(domain, "@") || blank {
		for _, p := range w.profiles {
			if p.Name == email && p.Account != "" {
				return colourAccount{}, usage.Errorf("%q is a profile, and a colour belongs to an account: %s colour %s", email, toolName, p.Account)
			}
		}
		return colourAccount{}, usage.Errorf("%q is not an account's email address (see %s list)", email, toolName)
	}
	out := colourAccount{email: email}
	for _, p := range w.profiles {
		if strings.EqualFold(p.Account, email) {
			if len(out.profiles) == 0 {
				out.email = p.Account
			}
			out.profiles = append(out.profiles, p.Name)
		}
	}
	for _, a := range w.cfg.Accounts {
		if strings.EqualFold(a.Email, email) {
			out.listed, out.current = true, a.Color
			// As list has it: a profile's spelling before the entry's.
			if len(out.profiles) == 0 {
				out.email = a.Email
			}
		}
	}
	return out, nil
}

var (
	hexValueRE   = regexp.MustCompile(`^#?[0-9A-Fa-f]{6}$`)
	xtermValueRE = regexp.MustCompile(`^[0-9]{1,3}$`)
)

// hexValue is a hex colour as the command line gives it, with or without
// its #, as config.json holds it: "#rrggbb" in lower case.
func hexValue(what, s string) (string, error) {
	if !hexValueRE.MatchString(s) {
		return "", usage.Errorf("%s: %q is not a hex colour: six hex digits, as d75f00 or '#d75f00' (in quotes: an unquoted # starts a comment in a shell)", what, s)
	}
	return "#" + strings.ToLower(strings.TrimPrefix(s, "#")), nil
}

// xtermValue is an xterm-256 number an account's colour may have.
func xtermValue(what, s string) (int, error) {
	n, err := strconv.Atoi(s)
	if err != nil || !xtermValueRE.MatchString(s) || n > 255 {
		return 0, usage.Errorf("%s: %q is not an xterm-256 colour number, 16 to 255", what, s)
	}
	if n < 16 {
		return 0, usage.Errorf("%s: %d is one of the terminal's own 16 colours (0 to 15), which differ from one terminal to the next: an account's xterm colour is 16 to 255", what, n)
	}
	return n, nil
}

// notAColour is the error for a VALUE that is not a hex colour, a number
// or a colour's name.
func notAColour(what, s string) error {
	return usage.Errorf("%s: %q is not a colour: give a hex value (six hex digits, as d75f00 or '#d75f00' in quotes: an unquoted # starts a comment in a shell), an xterm-256 number, 16 to 255, or a name (%s)", what, s, strings.Join(colour.Names(), ", "))
}

// colourTerminator is where in args the -- is that ends the flags, -1 when
// there is none. A -- that is the value of --light, --dark or --xterm is
// that flag's value (and refused as one), not the end of the flags.
func colourTerminator(args []string) int {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			return i
		}
		switch strings.TrimPrefix(strings.TrimPrefix(a, "-"), "-") {
		case "light", "dark", "xterm":
			if strings.HasPrefix(a, "-") {
				i++ // its value, whatever that is
			}
		}
	}
	return -1
}

// buildColour makes the whole colour the command line asks for. value is
// VALUE, a hex colour or an xterm number, from which all three values are
// made; light, dark and xterm are the flags, each of which (when given)
// replaces its value. Without VALUE the flags change current, the colour
// the account has; without that too, the values not given are made from
// --light, else from --xterm.
func buildColour(value, light, dark, xterm string, given map[string]bool, current *colour.Colour) (colour.Colour, error) {
	var c colour.Colour
	var err error
	named := false
	from := func(what, s string) (colour.Colour, error) {
		if c, ok := colour.ByName(s); ok {
			named = true
			return c, nil
		}
		if xtermValueRE.MatchString(s) {
			n, err := xtermValue(what, s)
			if err != nil {
				return colour.Colour{}, err
			}
			return colour.FromXterm(n)
		}
		if !hexValueRE.MatchString(s) {
			return colour.Colour{}, notAColour(what, s)
		}
		hex, err := hexValue(what, s)
		if err != nil {
			return colour.Colour{}, err
		}
		return colour.FromHex(hex)
	}
	// The flags are checked whatever else is wrong or right.
	var l, dk string
	var x int
	if given["light"] {
		if l, err = hexValue("--light", light); err != nil {
			return c, err
		}
	}
	if given["dark"] {
		if dk, err = hexValue("--dark", dark); err != nil {
			return c, err
		}
	}
	if given["xterm"] {
		if x, err = xtermValue("--xterm", xterm); err != nil {
			return c, err
		}
	}
	derivedXterm := ""
	switch {
	case value != "":
		if c, err = from("VALUE", value); err != nil {
			return c, err
		}
		// A name gives its own xterm number: it is not made from light.
		if !named && !xtermValueRE.MatchString(value) {
			derivedXterm = c.Light
		}
	case current != nil:
		c = *current
	case given["light"]:
		if c, err = colour.FromHex(l); err != nil {
			return c, err
		}
		derivedXterm = l
	case given["xterm"]:
		if c, err = colour.FromXterm(x); err != nil {
			return c, err
		}
	default:
		return c, usage.Errorf("--dark alone does not make a colour for an account that has none: give a VALUE, --light or --xterm too")
	}
	if given["light"] {
		c.Light = l
	}
	if given["dark"] {
		c.Dark = dk
	}
	if given["xterm"] {
		c.Xterm = x
	} else if derivedXterm != "" && c.Xterm == colour.ReservedXterm && !strings.EqualFold(c.Light, colour.ReservedHex) {
		// (The reserved value itself is refused for what it is, by the
		// caller, not for the number it would give.)
		return c, usage.Errorf("the xterm-256 colour nearest to %s is %d, which is reserved for accounts without a configured colour: an account shown in it would look like one that has no colour. Choose another colour, or give the terminal's with --xterm N",
			derivedXterm, c.Xterm)
	}
	return c, nil
}

// reservedValues says which of c's values are the reserved colour's, and
// that they are reserved: every one of them, since one given value makes
// the others. When none is, it says which of light and dark look like the
// reserved colour (colour.LooksReserved) without being it.
func reservedValues(c colour.Colour) string {
	var which []string
	if c.Xterm == colour.ReservedXterm {
		which = append(which, fmt.Sprintf("xterm %d", c.Xterm))
	}
	if strings.EqualFold(c.Light, colour.ReservedHex) {
		which = append(which, "light "+c.Light)
	}
	if strings.EqualFold(c.Dark, colour.ReservedHex) {
		which = append(which, "dark "+c.Dark)
	}
	if len(which) > 0 {
		verb := "is"
		if len(which) > 1 {
			verb = "are"
		}
		return strings.Join(which, " and ") + " " + verb + " reserved for accounts without a configured colour"
	}
	if colour.LooksReserved(c.Light) {
		which = append(which, "light "+c.Light)
	}
	if colour.LooksReserved(c.Dark) {
		which = append(which, "dark "+c.Dark)
	}
	verb := "looks"
	if len(which) > 1 {
		verb = "look"
	}
	return strings.Join(which, " and ") + " " + verb + " like " + colour.ReservedHex + ", the colour reserved for accounts without one"
}

// sameColour says which value two colours share ("xterm 166"), or "" when
// they share none: then they are told apart everywhere.
func sameColour(a, b colour.Colour) string {
	switch {
	case a.Xterm == b.Xterm:
		return fmt.Sprintf("xterm colour (%d)", a.Xterm)
	case strings.EqualFold(a.Light, b.Light):
		return fmt.Sprintf("light colour (%s)", b.Light)
	case strings.EqualFold(a.Dark, b.Dark):
		return fmt.Sprintf("dark colour (%s)", b.Dark)
	}
	return ""
}

// colourOfAnother reports whether an account other than acct has a colour
// that shares a value with c: the two would look alike somewhere.
func (w *world) colourOfAnother(acct colourAccount, c colour.Colour) bool {
	for _, a := range w.cfg.Accounts {
		if a.Color != nil && !strings.EqualFold(a.Email, acct.email) && sameColour(*a.Color, c) != "" {
			return true
		}
	}
	return false
}

// colourChoices is the list to choose acct's colour from: colour.Palette
// without the colours other accounts have. current is where in it the
// account's own colour is (-1: nowhere), and note says how many were left
// out.
func (w *world) colourChoices(acct colourAccount) (choices []tui.ColourChoice, current int, note string) {
	current = -1
	taken := 0
palette:
	for _, p := range colour.Palette {
		if w.colourOfAnother(acct, p.Colour) {
			taken++
			continue palette
		}
		if acct.current != nil && *acct.current == p.Colour {
			current = len(choices)
		}
		choices = append(choices, tui.ColourChoice{Name: p.Name, Light: p.Light, Dark: p.Dark, Xterm: p.Xterm})
	}
	switch taken {
	case 0:
	case 1:
		note = fmt.Sprintf("1 of the %d colours is not listed: another account has it.", len(colour.Palette))
	default:
		note = fmt.Sprintf("%d of the %d colours are not listed: other accounts have them.", taken, len(colour.Palette))
	}
	return choices, current, note
}

// showColour prints what --show says of an account: where its colour is
// from, the colour's name when it is a named one, and its values.
func showColour(d Deps, a accountOut) {
	head := "colour from the configuration"
	if a.ColorSource != config.ColourFromConfig {
		head = "no colour set; this is the colour reserved for accounts without one"
	}
	printNamedColour(d, a.Email, head, a.ColorName, a.Color)
}

// printColour prints an account's colour on stdout: a line saying what it
// is, then its three values, each with a swatch where stdout is a terminal
// that takes colours.
func printColour(d Deps, email, what string, c colour.Colour) {
	printNamedColour(d, email, what, "", c)
}

// printNamedColour is printColour with the colour's name, when it has one,
// on a line before the values.
func printNamedColour(d Deps, email, what, name string, c colour.Colour) {
	out := printableWriter{d.Stdout}
	fmt.Fprintf(out, "%s: %s\n", email, what)
	if name != "" {
		fmt.Fprintf(out, "  name   %s\n", name)
	}
	ct := d.Env["COLORTERM"]
	for _, l := range colourLines(c, colourOn(d, d.Stdout), ct == "truecolor" || ct == "24bit") {
		// The swatches are this program's own escape sequences.
		io.WriteString(d.Stdout, l+"\n")
	}
}

// colourLines is a colour's three values, one per line. With swatches,
// the xterm line ends in one, in the terminal's own colour of that
// number; the two hex values have one only with truecolor, the terminal
// saying (COLORTERM) that it shows a colour given as red, green and blue:
// any other swatch would not be the colour itself.
func colourLines(c colour.Colour, swatches, truecolor bool) []string {
	const block = "      "
	lines := []string{fmt.Sprintf("  xterm  %-7d", c.Xterm), fmt.Sprintf("  light  %-7s", c.Light), fmt.Sprintf("  dark   %-7s", c.Dark)}
	if !swatches {
		return lines
	}
	lines[0] += fmt.Sprintf("  \x1b[48;5;%dm%s\x1b[0m", c.Xterm, block)
	if truecolor {
		for i, hex := range []string{c.Light, c.Dark} {
			if v, err := colour.ParseHex(hex); err == nil {
				lines[i+1] += fmt.Sprintf("  \x1b[48;2;%d;%d;%dm%s\x1b[0m", v>>16&0xff, v>>8&0xff, v&0xff, block)
			}
		}
	}
	return lines
}

// colourFollows says on stderr where a changed colour shows at once, and
// where not: the status line's script keeps list's answer for 30 seconds,
// and a running Chrome has its theme from when it was started.
func (w *world) colourFollows(d Deps, email string) {
	var chromes []string
	for _, n := range w.cfg.ChromeNames() {
		if c := w.cfg.Chromes[n]; c.Color == nil && strings.EqualFold(c.Account, email) {
			chromes = append(chromes, n)
		}
	}
	of := ""
	if len(chromes) > 0 {
		of = " (this account's: " + strings.Join(chromes, ", ") + ")"
	}
	fmt.Fprintf(printableWriter{d.Stderr}, "The picker and list show it at once, the status line within half a minute (it caches the answer).\n"+
		"A Chrome%s takes it at its next start: one that is running keeps its theme until it is\n"+
		"stopped and started again (claude-chrome stop NAME, then claude-chrome start NAME; other\n"+
		"sessions may be using it).\n", of)
}
