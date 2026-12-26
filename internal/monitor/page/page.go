// Package page draws the monitor's table as an HTML page: the rows
// internal/monitor made, each cell saying what the terminal's says. It
// reads nothing and knows no HTTP; the page it makes fetches nothing from
// anywhere but, when it is served, its own table.
package page

import (
	_ "embed"
	"fmt"
	"html/template"
	"io"
	"regexp"
	"strings"
	"time"

	"github.com/mithro/go-claude-profile/internal/monitor"
	"github.com/mithro/go-claude-profile/internal/term"
)

// StaleAfter is how old a one-shot page's reading is before the page
// says it is stale. A served page's is stale after three of its periods.
const StaleAfter = 5 * time.Minute

// Page is what is drawn, and nothing it is worked out from.
type Page struct {
	// Rows are monitor.Rows' (a blank row is the terminal's spacing, and
	// is left out); Order, the columns shown, in their order.
	Rows  []monitor.Row
	Order []string
	// Title is the document's title: monitor.Snapshot.Title. Heading is
	// what the page calls itself above the table, "claude-profile
	// monitor" when it is ""; Machines, what it says of the machines
	// there, "" for one machine's page.
	Title    string
	Heading  string
	Machines string
	Totals   monitor.Totals
	// Installed is the installed Claude Code's version, "" when unknown;
	// Outdated, how many sessions run another; Note, what to do about
	// them (monitor.Snapshot.RestartNote), "" for nothing.
	Installed string
	Outdated  int
	Note      string
	TakenAt   time.Time
	// Now is the time on the clock TakenAt was read from, when the page
	// was made: the served page works the reading's age out from the
	// two, whatever the browser's clock says. Zero leaves it out.
	Now time.Time
	// Colours are the accounts' colours; an account with none, or with
	// one that is no colour, has a plain heading.
	Colours map[string]Colour
	// Full: the transcripts are read. A reading made without them says so.
	Full bool
	// Served: the page of monitor --serve, which fetches "table" again
	// every Period while it is looked at.
	Served bool
	Period time.Duration
}

// Colour is an account's colour, as #rrggbb, on a light background and on
// a dark one.
type Colour struct{ Light, Dark string }

// classes are the SGR parameters the rows are coloured with (monitor.Seg,
// internal/marks), as CSS classes.
var classes = map[string]string{
	"1":  "bold",
	"2":  "dim",
	"90": "dim",
	"31": "red",
	"32": "green",
	"33": "yellow",
	"35": "magenta",
	"36": "cyan",
}

// Class is the CSS classes of an SGR code, one for each of its
// parameters ("1;31" is "bold red"); ok is false for a code with a
// parameter the page has no class for, which is drawn plain.
func Class(code string) (class string, ok bool) {
	if code == "" {
		return "", true
	}
	var out []string
	for _, p := range strings.Split(code, ";") {
		c, known := classes[p]
		if !known {
			return "", false
		}
		out = append(out, c)
	}
	return strings.Join(out, " "), true
}

type cellView struct {
	Text, Class string
}

type rowView struct {
	Class string
	// Style is an account heading's colour, "" for none.
	Style template.CSS
	// Session rows have a mark, where they are and a name; every other
	// row a name only, which runs over Span cells.
	Session   bool
	Mark      string
	MarkClass string
	Where     string
	Name      string
	Span      int
	Cells     []cellView
}

type headView struct {
	Head, About, Class string
}

type view struct {
	Heading, Machines      string
	Title, Installed, Note string
	Totals                 monitor.Totals
	CPU, Memory            string
	Outdated               int
	Full, Served           bool
	Taken, TakenText, Now  string
	PeriodMS, StaleMS      int64
	PeriodSeconds          int64
	TableStyle             template.CSS
	Heads                  []headView
	Rows                   []rowView
}

var colourRE = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

func align(c monitor.Column) string {
	switch {
	case c.Right:
		return "r"
	case c.Centre:
		return "c"
	}
	return ""
}

func join(classes ...string) string {
	var out []string
	for _, c := range classes {
		if c != "" {
			out = append(out, c)
		}
	}
	return strings.Join(out, " ")
}

func build(p Page) view {
	v := view{Title: p.Title, Installed: p.Installed, Note: p.Note, Totals: p.Totals, Outdated: p.Outdated, Full: p.Full, Served: p.Served,
		CPU: fmt.Sprintf("%.0f%%", p.Totals.CPU), Memory: monitor.Bytes(p.Totals.Memory),
		StaleMS: StaleAfter.Milliseconds()}
	v.Heading, v.Machines = p.Heading, p.Machines
	if v.Heading == "" {
		v.Heading = "claude-profile monitor"
	}
	if !p.TakenAt.IsZero() {
		v.Taken = p.TakenAt.Format(time.RFC3339)
		v.TakenText = p.TakenAt.Format("2006-01-02 15:04:05 MST")
	}
	if !p.Now.IsZero() {
		v.Now = p.Now.Format(time.RFC3339)
	}
	if p.Served {
		period := p.Period
		if period <= 0 {
			period = 5 * time.Second
		}
		v.PeriodMS, v.StaleMS = period.Milliseconds(), 3*period.Milliseconds()
		v.PeriodSeconds = max(int64(period/time.Second), 1)
	}
	var cols []monitor.Column
	for _, id := range p.Order {
		if c, ok := monitor.ColumnByID(id); ok {
			cols = append(cols, c)
			v.Heads = append(v.Heads, headView{Head: c.Head, About: c.About, Class: align(c)})
		}
	}
	where := 0
	for _, r := range p.Rows {
		where = max(where, term.Width(r.Where))
	}
	v.TableStyle = template.CSS(fmt.Sprintf("--where:%dch", where))
	for _, r := range p.Rows {
		if r.Kind == "blank" {
			continue
		}
		rv := rowView{Name: r.Name, Span: 1}
		state := ""
		switch {
		case r.Kind != "session":
		case r.Alert:
			state = "alert"
		case r.Dim:
			state = "dim"
		case r.Busy:
			state = "busy"
		default:
			state = "idle"
		}
		if (r.Kind == "chrome" || r.Kind == "machine") && r.Dim {
			state = "dim"
		}
		rv.Class = join(r.Kind, state)
		mark, markCode := r.MarkCell()
		switch r.Kind {
		case "account", "note", "machine":
			rv.Span = 1 + len(cols)
			if c := p.Colours[r.Account]; r.Kind == "account" && colourRE.MatchString(c.Light) && colourRE.MatchString(c.Dark) {
				rv.Style = template.CSS("--light:" + strings.ToLower(c.Light) + ";--dark:" + strings.ToLower(c.Dark))
			}
		case "session":
			rv.Session, rv.Mark, rv.Where = true, mark, r.Where
			rv.MarkClass, _ = Class(markCode)
		default:
			// A heading runs on over the cells after it that it leaves
			// empty, as in the terminal.
			rv.Name = mark + r.Name
		}
		if rv.Span == 1 {
			rest := cols
			for !rv.Session && len(rest) > 0 {
				if text, _ := r.Cell(rest[0].ID); text != "" {
					break
				}
				rv.Span++
				rest = rest[1:]
			}
			for _, c := range rest {
				text, code := r.Cell(c.ID)
				class, _ := Class(code)
				rv.Cells = append(rv.Cells, cellView{Text: strings.TrimSpace(text), Class: join(align(c), class)})
			}
		}
		v.Rows = append(v.Rows, rv)
	}
	return v
}

//go:embed page.tmpl
var source string

var tmpl = template.Must(template.New("page").Parse(source))

// Render writes the whole document.
func Render(w io.Writer, p Page) error {
	return tmpl.ExecuteTemplate(w, "page", build(p))
}

// RenderTable writes the part of the document that a reading changes: the
// element with the id "reading", exactly as Render has it.
func RenderTable(w io.Writer, p Page) error {
	return tmpl.ExecuteTemplate(w, "reading", build(p))
}
