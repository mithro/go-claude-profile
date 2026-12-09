package tui

import (
	"strings"
	"testing"

	"github.com/mithro/go-claude-profile/internal/term"
)

// edited is the line and where the cursor is, drawn as a |.
func edited(e *lineEditor) string {
	r := []rune(e.String())
	return string(r[:e.cur]) + "|" + string(r[e.cur:])
}

// at is an editor holding s, with the cursor where s has its |.
func at(s string) *lineEditor {
	var e lineEditor
	i := strings.IndexRune(s, '|')
	e.set(strings.Replace(s, "|", "", 1))
	e.cur = len([]rune(s[:i]))
	return &e
}

func keyOf(t term.KeyType) term.Key { return term.Key{Type: t} }

func TestLineEditorKeys(t *testing.T) {
	cases := []struct {
		name, from string
		key        term.Key
		want       string
	}{
		{"typing inserts at the cursor", "ab|cd", term.Key{Type: term.KeyRune, Rune: 'X'}, "abX|cd"},
		{"a pasted character inserts at the cursor", "ab|cd", term.Key{Type: term.KeyRune, Rune: 'X', Paste: true}, "abX|cd"},
		{"a wide character inserts as one", "a|b", term.Key{Type: term.KeyRune, Rune: '日'}, "a日|b"},
		{"left", "ab|c", keyOf(term.KeyLeft), "a|bc"},
		{"left at the start", "|abc", keyOf(term.KeyLeft), "|abc"},
		{"right", "a|bc", keyOf(term.KeyRight), "ab|c"},
		{"right at the end", "abc|", keyOf(term.KeyRight), "abc|"},
		{"left over a multi-byte character", "aé|b", keyOf(term.KeyLeft), "a|éb"},
		{"right over a wide character", "a|日b", keyOf(term.KeyRight), "a日|b"},
		{"home", "ab|c", keyOf(term.KeyHome), "|abc"},
		{"ctrl-a", "ab|c", keyOf(term.KeyCtrlA), "|abc"},
		{"end", "a|bc", keyOf(term.KeyEnd), "abc|"},
		{"ctrl-e", "a|bc", keyOf(term.KeyCtrlE), "abc|"},
		{"backspace deletes before the cursor", "ab|c", keyOf(term.KeyBackspace), "a|c"},
		{"backspace at the start", "|abc", keyOf(term.KeyBackspace), "|abc"},
		{"backspace of a multi-byte character", "aé|b", keyOf(term.KeyBackspace), "a|b"},
		{"delete deletes under the cursor", "a|bc", keyOf(term.KeyDelete), "a|c"},
		{"delete at the end", "abc|", keyOf(term.KeyDelete), "abc|"},
		{"delete of a wide character", "a|日b", keyOf(term.KeyDelete), "a|b"},
		{"ctrl-u to the start", "ab|cd", keyOf(term.KeyCtrlU), "|cd"},
		{"ctrl-u at the end clears", "abcd|", keyOf(term.KeyCtrlU), "|"},
		{"ctrl-k to the end", "ab|cd", keyOf(term.KeyCtrlK), "ab|"},
		{"alt-b back a word", "foo bar-baz|", keyOf(term.KeyAltB), "foo bar-|baz"},
		{"alt-b over the gap", "foo bar|", keyOf(term.KeyAltB), "foo |bar"},
		{"alt-b from inside a word", "foo ba|r", keyOf(term.KeyAltB), "foo |bar"},
		{"alt-b skips what is between words", "foo  --|bar", keyOf(term.KeyAltB), "|foo  --bar"},
		{"alt-b at the start", "|foo", keyOf(term.KeyAltB), "|foo"},
		{"alt-f forward a word", "|foo bar", keyOf(term.KeyAltF), "foo| bar"},
		{"alt-f over the gap", "foo| bar", keyOf(term.KeyAltF), "foo bar|"},
		{"alt-f at the end", "foo|", keyOf(term.KeyAltF), "foo|"},
		{"ctrl-left back a word", "foo bar|", term.Key{Type: term.KeyLeft, Ctrl: true}, "foo |bar"},
		{"ctrl-right forward a word", "|foo bar", term.Key{Type: term.KeyRight, Ctrl: true}, "foo| bar"},
		{"a word may be in any script", "über straße|", keyOf(term.KeyAltB), "über |straße"},
		{"ctrl-w deletes back to a space", "foo bar-baz|", keyOf(term.KeyCtrlW), "foo |"},
		{"ctrl-w takes the spaces before the cursor too", "foo bar  |x", keyOf(term.KeyCtrlW), "foo |x"},
		{"ctrl-w at the start", "|foo", keyOf(term.KeyCtrlW), "|foo"},
		{"alt-backspace deletes back a word", "foo bar-baz|", keyOf(term.KeyAltBackspace), "foo bar-|"},
		{"alt-backspace from inside a word", "foo ba|r", keyOf(term.KeyAltBackspace), "foo |r"},
		// A character and its combining marks are one: e + U+0301 is é.
		{"left over a combining mark", "café|x", keyOf(term.KeyLeft), "caf|éx"},
		{"right over a combining mark", "caf|éx", keyOf(term.KeyRight), "café|x"},
		{"right over two marks", "|ẹ́x", keyOf(term.KeyRight), "ẹ́|x"},
		{"backspace takes the marks too", "café|x", keyOf(term.KeyBackspace), "caf|x"},
		{"delete takes the marks too", "caf|éx", keyOf(term.KeyDelete), "caf|x"},
		{"alt-b over a word with marks", "a café|", keyOf(term.KeyAltB), "a |café"},
		{"alt-b from after a mark in the middle", "a é|té", keyOf(term.KeyAltB), "a |été"},
		{"alt-f over a word with marks", "|été x", keyOf(term.KeyAltF), "été| x"},
		{"ctrl-w over marks", "a café|", keyOf(term.KeyCtrlW), "a |"},
		{"alt-backspace over marks", "a b-é|", keyOf(term.KeyAltBackspace), "a b-|"},
		{"a mark typed goes onto the character before", "e|x", term.Key{Type: term.KeyRune, Rune: 0x301}, "é|x"},
		{"a hangul syllable from jamo is one", "각|x", keyOf(term.KeyLeft), "|각x"},
		{"a key that is not editing changes nothing", "a|b", keyOf(term.KeyUp), "a|b"},
		{"tab changes nothing", "a|b", keyOf(term.KeyTab), "a|b"},
		{"a control character is not inserted", "a|b", term.Key{Type: term.KeyRune, Rune: 0x85}, "a|b"},
	}
	for _, c := range cases {
		e := at(c.from)
		done, cancelled := e.key(c.key)
		if got := edited(e); got != c.want || done || cancelled {
			t.Errorf("%s: %q + key %+v = %q (done %v, cancelled %v), want %q", c.name, c.from, c.key, got, done, cancelled, c.want)
		}
	}
}

func TestLineEditorEnterAndEsc(t *testing.T) {
	e := at("ab|c")
	if done, cancelled := e.key(keyOf(term.KeyEnter)); !done || cancelled || edited(e) != "ab|c" {
		t.Errorf("Enter: done %v cancelled %v, %q", done, cancelled, edited(e))
	}
	if done, cancelled := e.key(keyOf(term.KeyEsc)); done || !cancelled || edited(e) != "ab|c" {
		t.Errorf("Esc: done %v cancelled %v, %q", done, cancelled, edited(e))
	}
}

// The line holds at most 200 characters, counted as characters, not bytes;
// set cuts what it is given to them and puts the cursor at the end.
func TestLineEditorHoldsAtMost200Characters(t *testing.T) {
	var e lineEditor
	for range 250 {
		e.key(term.Key{Type: term.KeyRune, Rune: 'é'})
	}
	if n := len([]rune(e.String())); n != maxLine {
		t.Errorf("typed 250: %d characters, want %d", n, maxLine)
	}
	e.key(keyOf(term.KeyHome))
	e.key(term.Key{Type: term.KeyRune, Rune: 'x'})
	if strings.HasPrefix(e.String(), "x") {
		t.Errorf("a full line took a character in the middle")
	}
	e.set(strings.Repeat("日", 300))
	if n := len([]rune(e.String())); n != maxLine || e.cur != maxLine {
		t.Errorf("set: %d characters, cursor %d", n, e.cur)
	}
}

// The 200 counts runes, a mark among them.
func TestLineEditorCountsMarksInTheLimit(t *testing.T) {
	var e lineEditor
	for range 100 {
		e.key(term.Key{Type: term.KeyRune, Rune: 'e'})
		e.key(term.Key{Type: term.KeyRune, Rune: 0x301})
	}
	e.key(term.Key{Type: term.KeyRune, Rune: 'x'})
	if n := len(e.text); n != maxLine || strings.HasSuffix(e.String(), "x") {
		t.Errorf("%d runes, %q at the end", n, e.String()[len(e.String())-3:])
	}
}

// Under the cursor is the whole character, marks and all, as wide as it
// is drawn; marks with nothing before them are drawn on a space.
func TestLineEditorViewOfMarks(t *testing.T) {
	e := at("caf|éx")
	if b, u, a := e.view(20); b != "caf" || u != "é" || a != "x" {
		t.Errorf("cursor on é: %q %q %q", b, u, a)
	}
	e = at("|́x")
	if b, u, a := e.view(20); b != "" || u != " ́" || a != "x" || term.Width(u) != 1 {
		t.Errorf("cursor on a lone mark: %q %q %q", b, u, a)
	}
	// A long line of é scrolls by whole characters.
	e = at(strings.Repeat("é", 30) + "|")
	for range 35 {
		b, u, a := e.view(10)
		if strings.HasPrefix(b, "́") || strings.HasPrefix(a, "́") || strings.HasPrefix(u, "́") {
			t.Errorf("cursor %d: a mark cut from its letter: %q %q %q", e.cur, b, u, a)
		}
		cw := max(1, term.Width(u))
		if w := term.Width(b) + cw + term.Width(a); w > 10 {
			t.Errorf("cursor %d: %d columns", e.cur, w)
		}
		e.key(keyOf(term.KeyLeft))
	}
}

// view shows the line in w columns with the cursor always in sight: all of
// it when it fits, else a window that moves only as far as the cursor
// makes it. The cursor at the end is a block; anywhere else it is the
// character under it, which the caller draws reversed.
func TestLineEditorView(t *testing.T) {
	e := at("abc|")
	if b, u, a := e.view(10); b != "abc" || u != "" || a != "" {
		t.Errorf("short, cursor at the end: %q %q %q", b, u, a)
	}
	e = at("a|bc")
	if b, u, a := e.view(10); b != "a" || u != "b" || a != "c" {
		t.Errorf("short, cursor inside: %q %q %q", b, u, a)
	}
	// A long line, the cursor at its end: its end is shown.
	e = at("0123456789abcdefghij|")
	if b, u, a := e.view(10); b != "bcdefghij" || u != "" || a != "" {
		t.Errorf("long, cursor at the end: %q %q %q", b, u, a)
	}
	// Moving left within the window does not move the window.
	e.key(keyOf(term.KeyLeft))
	e.key(keyOf(term.KeyLeft))
	if b, u, a := e.view(10); b != "bcdefgh" || u != "i" || a != "j" {
		t.Errorf("moved left: %q %q %q", b, u, a)
	}
	// Past its left edge, the window follows the cursor.
	e.key(keyOf(term.KeyHome))
	if b, u, a := e.view(10); b != "" || u != "0" || a != "123456789" {
		t.Errorf("home: %q %q %q", b, u, a)
	}
	e.key(keyOf(term.KeyEnd))
	if b, u, a := e.view(10); b != "bcdefghij" || u != "" || a != "" {
		t.Errorf("end: %q %q %q", b, u, a)
	}
	// Deleting brings back what the window had left out on the left.
	for range 15 {
		e.key(keyOf(term.KeyBackspace))
	}
	if b, u, a := e.view(10); b != "01234" || u != "" || a != "" {
		t.Errorf("after deleting: %q %q %q", b, u, a)
	}
	// Wide characters: never more than w columns, the cursor in sight.
	e = at(strings.Repeat("日", 20) + "|")
	for range 25 {
		for _, w := range []int{2, 3, 9, 10} {
			b, u, a := e.view(w)
			cw := term.Width(u)
			if u == "" {
				cw = 1
			}
			if got := term.Width(b) + cw + term.Width(a); got > w {
				t.Errorf("cursor %d, %d columns: %q %q %q is %d wide", e.cur, w, b, u, a, got)
			}
			if e.cur < 20 && u != "日" {
				t.Errorf("cursor %d not shown in %d columns: %q %q %q", e.cur, w, b, u, a)
			}
		}
		e.key(keyOf(term.KeyLeft))
	}
}
