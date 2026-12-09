package tui

import (
	"unicode"

	"github.com/mithro/go-claude-profile/internal/term"
)

// maxLine is how many characters a line being typed holds.
const maxLine = 200

// lineEditor is a line being typed: the new profile's name and the
// filters of the picker and of migrate. It has a cursor, which is before
// text[cur] (at the end when cur is len(text)), and the keys of editing a
// line as a shell has them: Left, Right, Home, End, Ctrl-A, Ctrl-E,
// Alt-B, Alt-F, Ctrl-Left and Ctrl-Right move; Backspace, Delete, Ctrl-U,
// Ctrl-K, Ctrl-W and Alt-Backspace delete; a character, typed or pasted,
// goes in at the cursor.
//
// off is the first character shown when the line is wider than its room
// (view): the window moves only as far as the cursor makes it.
type lineEditor struct {
	text     []rune
	cur, off int
	// limit is how many characters it holds; 0 is maxLine.
	limit int
}

// max is how many characters the line holds.
func (e *lineEditor) max() int {
	if e.limit > 0 {
		return e.limit
	}
	return maxLine
}

func (e *lineEditor) String() string { return string(e.text) }

// set replaces the line, with the cursor at its end.
func (e *lineEditor) set(s string) {
	e.text = []rune(s)
	if len(e.text) > e.max() {
		e.text = e.text[:e.max()]
	}
	e.cur, e.off = len(e.text), 0
}

// key applies a key; done is true for Enter, cancelled for Esc. Any other
// key that does not edit is ignored.
func (e *lineEditor) key(k term.Key) (done, cancelled bool) {
	switch k.Type {
	case term.KeyEnter:
		return true, false
	case term.KeyEsc:
		return false, true
	case term.KeyRune:
		if unicode.IsPrint(k.Rune) && len(e.text) < e.max() {
			e.text = append(e.text[:e.cur], append([]rune{k.Rune}, e.text[e.cur:]...)...)
			e.cur++
		}
	case term.KeyLeft:
		if k.Ctrl {
			e.cur = e.wordBack()
		} else {
			e.cur = e.prev(e.cur)
		}
	case term.KeyRight:
		if k.Ctrl {
			e.cur = e.wordForward()
		} else {
			e.cur = e.next(e.cur)
		}
	case term.KeyHome, term.KeyCtrlA:
		e.cur = 0
	case term.KeyEnd, term.KeyCtrlE:
		e.cur = len(e.text)
	case term.KeyAltB:
		e.cur = e.wordBack()
	case term.KeyAltF:
		e.cur = e.wordForward()
	case term.KeyBackspace:
		e.cut(e.prev(e.cur), e.cur)
	case term.KeyDelete:
		e.cut(e.cur, e.next(e.cur))
	case term.KeyCtrlU:
		e.cut(0, e.cur)
	case term.KeyCtrlK:
		e.cut(e.cur, len(e.text))
	case term.KeyCtrlW:
		// Back to the space before the cursor, as a shell's Ctrl-W.
		e.cut(e.back(unicode.IsSpace), e.cur)
	case term.KeyAltBackspace:
		e.cut(e.wordBack(), e.cur)
	}
	return false, false
}

// cut removes text[from:to], leaving the cursor at from.
func (e *lineEditor) cut(from, to int) {
	e.text = append(e.text[:from], e.text[to:]...)
	e.cur = from
}

// The cursor moves, and Backspace and Delete delete, by a character as it
// is drawn: a rune with the zero-width runes after it (combining marks,
// the jamo that join a Hangul syllable). The cursor is only ever at the
// start of one.

// next is where the character that starts at i ends.
func (e *lineEditor) next(i int) int {
	if i >= len(e.text) {
		return len(e.text)
	}
	for i++; i < len(e.text) && term.RuneWidth(e.text[i]) == 0; i++ {
	}
	return i
}

// prev is where the character that ends at i starts.
func (e *lineEditor) prev(i int) int {
	if i <= 0 {
		return 0
	}
	for i--; i > 0 && term.RuneWidth(e.text[i]) == 0; i-- {
	}
	return i
}

// inWord: a word is letters and digits, in any script (a character's
// marks go with it).
func inWord(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

// back is how far back from the cursor the characters stop is true of go,
// and then those it is not true of: for Ctrl-W the spaces and then the
// rest, for a word what is not a word and then the word.
func (e *lineEditor) back(stop func(rune) bool) int {
	i := e.cur
	for i > 0 && stop(e.text[e.prev(i)]) {
		i = e.prev(i)
	}
	for i > 0 && !stop(e.text[e.prev(i)]) {
		i = e.prev(i)
	}
	return i
}

// wordBack is the start of the word before the cursor.
func (e *lineEditor) wordBack() int {
	return e.back(func(r rune) bool { return !inWord(r) })
}

// wordForward is the end of the word after the cursor.
func (e *lineEditor) wordForward() int {
	i := e.cur
	for i < len(e.text) && !inWord(e.text[i]) {
		i = e.next(i)
	}
	for i < len(e.text) && inWord(e.text[i]) {
		i = e.next(i)
	}
	return i
}

// runesWidth is how many columns rs take.
func runesWidth(rs []rune) int {
	n := 0
	for _, r := range rs {
		n += term.RuneWidth(r)
	}
	return n
}

// view is what is shown of the line in w columns: before the cursor, the
// character under it with its marks ("" at the end, where the caller
// draws a block one column wide), and after it. They take at most w
// columns, and the cursor is always in them: the window follows the
// cursor when it would leave it, and comes back left as far as the line's
// end lets it. A character under the cursor is at least one column wide:
// marks with nothing before them to go on are drawn on a space.
func (e *lineEditor) view(w int) (before, under, after string) {
	e.cur = max(0, min(e.cur, len(e.text)))
	at := e.next(e.cur) // the end of the character under the cursor
	cw := 1             // the block at the end
	if e.cur < len(e.text) {
		cw = max(1, runesWidth(e.text[e.cur:at]))
	}
	e.off = max(0, min(e.off, e.cur))
	if e.off < len(e.text) {
		// A mark typed at the window's start goes with the character
		// before it: the window starts with that character.
		e.off = e.prev(e.next(e.off))
	}
	for e.off < e.cur && runesWidth(e.text[e.off:e.cur])+cw > w {
		e.off = e.next(e.off)
	}
	for e.off > 0 && runesWidth(e.text[e.prev(e.off):])+1 <= w {
		e.off = e.prev(e.off)
	}
	before = string(e.text[e.off:e.cur])
	if e.cur == len(e.text) {
		return before, "", ""
	}
	under = string(e.text[e.cur:at])
	if runesWidth(e.text[e.cur:at]) == 0 {
		under = " " + under
	}
	room := w - runesWidth(e.text[e.off:e.cur]) - cw
	end := at
	for end < len(e.text) && runesWidth(e.text[at:e.next(end)]) <= room {
		end = e.next(end)
	}
	return before, under, string(e.text[at:end])
}
