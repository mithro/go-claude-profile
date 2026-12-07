package tui

import (
	"fmt"
	"os"
	"strings"

	"github.com/mithro/go-claude-profile/internal/term"
)

// ColourChoice is one colour of the list an account's colour is chosen
// from: its name and its three values.
type ColourChoice struct {
	Name        string
	Light, Dark string // "#rrggbb"
	Xterm       int
}

// ActColour is what Colours.Update returns when a colour was chosen
// (Colours.Chosen says which). It is declared here and not among the
// profile picker's actions: the profile picker never returns it, and it
// ends the loop, as any action but those of Action.Stays does.
const ActColour ActionKind = 64

// The least terminal the list is drawn on.
const (
	coloursMinW = 56
	coloursMinH = 8
	// coloursTop and coloursBottom are the lines above and below the list.
	coloursTop, coloursBottom = 3, 3
)

// The cells of a row of the list, in columns. A swatch is spaces on the
// colour as a background; the sample, the account in the colour, takes
// what is left of the row.
const (
	colCursor = 3
	colSwatch = 6
	colName   = 12
	colXterm  = 5
	colHex    = 7
	colGap    = 2
)

// Colours is the list an account's colour is chosen from: one full
// screen, one row per colour, each with a swatch in that colour. Like
// Model it is all logic, reads nothing, and draws every cell with a fixed
// width; RunColours connects one to a terminal.
type Colours struct {
	// Set by the caller before the first View.
	Account string // whose colour is being chosen
	Choices []ColourChoice
	// Note is one line under the list: how many colours are left out
	// because another account has them, for example.
	Note string
	// Colour: the terminal is to be sent colours. Without it there are no
	// swatches, and the list says so.
	Colour bool

	W, H int

	sel, off int
}

// NewColours makes the list for account, with the cursor on choice
// current (the colour the account has now, when it is one of them).
func NewColours(account string, choices []ColourChoice, current int) *Colours {
	m := &Colours{Account: account, Choices: choices, W: 100, H: 30}
	if current > 0 && current < len(choices) {
		m.sel = current
	}
	m.scroll()
	return m
}

// scroll keeps the cursor on a colour and on the screen. Update ends with
// it, after a key and after a resize alike, so that View changes nothing.
func (m *Colours) scroll() {
	rows := m.listRows()
	m.sel = max(0, min(len(m.Choices)-1, m.sel))
	m.off = max(0, min(m.off, len(m.Choices)-rows))
	if m.sel < m.off {
		m.off = m.sel
	}
	if m.sel >= m.off+rows {
		m.off = m.sel - rows + 1
	}
}

// Chosen is the colour the cursor is on: the one chosen, once Update has
// returned ActColour.
func (m *Colours) Chosen() (ColourChoice, bool) {
	if m.sel < 0 || m.sel >= len(m.Choices) {
		return ColourChoice{}, false
	}
	return m.Choices[m.sel], true
}

func (m *Colours) small() bool { return m.W < coloursMinW || m.H < coloursMinH }

// listRows is how many colours are on the screen at once.
func (m *Colours) listRows() int { return max(1, m.H-coloursTop-coloursBottom) }

// Update takes a key or a MsgResize. It returns ActColour when a colour
// is chosen (Enter), ActQuit when the list is left (q, Esc, Ctrl-C), and
// otherwise no action.
func (m *Colours) Update(msg any) Action {
	switch t := msg.(type) {
	case MsgResize:
		m.W, m.H = t.W, t.H
	case term.Key:
		act := m.key(t)
		m.scroll()
		return act
	}
	m.scroll()
	return Action{}
}

func (m *Colours) key(k term.Key) Action {
	last := len(m.Choices) - 1
	switch k.Type {
	case term.KeyCtrlC, term.KeyEsc:
		return Action{Kind: ActQuit}
	case term.KeyUp:
		m.sel--
	case term.KeyDown:
		m.sel++
	case term.KeyHome:
		m.sel = 0
	case term.KeyEnd:
		m.sel = last
	case term.KeyPgUp:
		m.sel -= m.listRows()
	case term.KeyPgDn:
		m.sel += m.listRows()
	case term.KeyEnter:
		// Nothing is shown to choose from on a terminal too small to
		// draw the list: only leaving works there.
		if _, ok := m.Chosen(); ok && !m.small() {
			return Action{Kind: ActColour, Account: m.Account}
		}
	case term.KeyRune:
		switch k.Rune {
		case 'q':
			return Action{Kind: ActQuit}
		case 'k':
			m.sel--
		case 'j':
			m.sel++
		case 'g':
			m.sel = 0
		case 'G':
			m.sel = last
		}
	}
	return Action{}
}

// View is the screen: exactly H lines of exactly W columns each. It
// changes nothing of the model.
func (m *Colours) View() []string {
	blank := strings.Repeat(" ", max(0, m.W))
	out := make([]string, 0, max(0, m.H))
	if m.small() {
		out = append(out,
			term.Fit(fmt.Sprintf("The list of colours needs %d×%d; this terminal is %d×%d.", coloursMinW, coloursMinH, m.W, m.H), m.W),
			term.Fit("Enlarge it, or q and: claude-profile colour ACCOUNT VALUE", m.W))
		for len(out) < m.H {
			out = append(out, blank)
		}
		return out[:max(0, m.H)]
	}
	rows := m.listRows()

	account := term.Printable(m.Account)
	second := blank
	if !m.Colour {
		second = dim(term.Fit(" The swatches are not shown: colours are off (NO_COLOR).", m.W))
	}
	out = append(out, bold(term.Fit(" Colour of "+account, m.W)), second,
		dim(term.Fit(m.cells("", "colour", "xterm", "light", "dark")+"as it looks", m.W)))
	for i := m.off; i < m.off+rows; i++ {
		if i >= len(m.Choices) {
			out = append(out, blank)
			continue
		}
		out = append(out, m.row(m.Choices[i], i == m.sel, account))
	}
	pos := ""
	if len(m.Choices) > 0 {
		pos = fmt.Sprintf("%d/%d ", m.sel+1, len(m.Choices))
	}
	keys := " ↑↓ move · Enter choose · q leave without changing anything"
	out = append(out, blank, dim(term.Fit(" "+term.Printable(m.Note), m.W)),
		dim(term.Fit(keys, m.W-len(pos))+pos))
	return out
}

// cells is a row up to its sample: the cursor's cell, the swatch's (as
// spaces: row colours them), and the name and the three values, each in
// its own width whatever it holds.
func (m *Colours) cells(cursor, name, xterm, light, dark string) string {
	gap := strings.Repeat(" ", colGap)
	return term.Fit(cursor, colCursor) + strings.Repeat(" ", colSwatch) + " " + term.Fit(name, colName) + gap +
		term.FitRight(xterm, colXterm) + gap + term.Fit(light, colHex) + gap + term.Fit(dark, colHex) + gap
}

// row draws one colour in exactly W columns: its swatch, then its values,
// in reverse video under the cursor, then the account as it will look.
func (m *Colours) row(c ColourChoice, selected bool, account string) string {
	cursor := ""
	if selected {
		cursor = " " + symCursor
	}
	cells := m.cells(cursor, term.Printable(c.Name), fmt.Sprint(c.Xterm), term.Printable(c.Light), term.Printable(c.Dark))
	head, values := cells[:len(term.Fit(cursor, colCursor))], cells[len(term.Fit(cursor, colCursor))+colSwatch:]
	sample := term.Fit(account, m.W-term.Width(cells))
	swatch := strings.Repeat(" ", colSwatch)
	if m.Colour {
		swatch = sgr(fmt.Sprintf("48;5;%d", c.Xterm), swatch)
		sample = sgr(fmt.Sprintf("38;5;%d", c.Xterm), sample)
	}
	if selected {
		values = rev(values)
	}
	return head + swatch + values + sample
}

// RunColours shows the list on tty as Run shows the profile picker, with
// the same care of the terminal and of signals, until a colour is chosen
// (ActColour: see Colours.Chosen) or the list is left (ActQuit).
func RunColours(tty *os.File, m *Colours) (Action, error) {
	return RunScreen(tty, m, nil, nil, "", "")
}
