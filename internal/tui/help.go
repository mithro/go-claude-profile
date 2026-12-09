package tui

import (
	"strings"

	"github.com/mithro/go-claude-profile/internal/marks"
	"github.com/mithro/go-claude-profile/internal/term"
)

// helpKey is one line of a help screen: a key (or a symbol), and what it
// does. A nil Style draws the key plain.
type helpKey struct {
	Key, Text string
	Style     styler
}

// keyWidth is the width of the key column of a help screen: its widest key
// and a space, over all the sections, so every line has its text in the
// same column and no key runs into its text.
func keyWidth(sections ...[]helpKey) int {
	w := 0
	for _, keys := range sections {
		for _, k := range keys {
			w = max(w, term.Width(k.Key))
		}
	}
	return w + 1
}

// helpSection is a heading and its lines, each w wide with a key column kw
// wide (keyWidth), after a blank line when out already has some. Both help
// screens build their lines from it, so a line looks the same on each.
func helpSection(out []string, w, kw int, heading styler, title string, keys []helpKey) []string {
	if len(out) > 0 {
		out = append(out, strings.Repeat(" ", w))
	}
	out = append(out, heading(term.Fit(" "+title, w)))
	for _, k := range keys {
		style := k.Style
		if style == nil {
			style = plain
		}
		var l line
		l.add("  "+term.Fit(k.Key, kw), style)
		l.add(k.Text, plain)
		out = append(out, render(l, w, false))
	}
	return out
}

// legendKeys is a help line for each of marks.Legend's states, the mark
// drawn by mark (which gives its style).
func legendKeys(mark func(marks.Mark) (string, styler)) []helpKey {
	var keys []helpKey
	for _, l := range marks.Legend() {
		text, style := mark(l.Mark)
		keys = append(keys, helpKey{text + " " + l.Word, l.Meaning, style})
	}
	return keys
}

// helpLines is the "Keys" and the "Symbols" of a help screen, w wide: the
// keys given, and what each mark in marks.Legend means, in plain text.
func helpLines(w int, keys []helpKey) []string {
	symbols := legendKeys(func(m marks.Mark) (string, styler) { return m.Text, plain })
	kw := keyWidth(keys, symbols)
	out := helpSection(nil, w, kw, bold, "Keys", keys)
	return helpSection(out, w, kw, bold, "Symbols", symbols)
}
