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
}

func (e *lineEditor) String() string { return string(e.text) }

// set replaces the line, with the cursor at its end.
func (e *lineEditor) set(s string) {
	e.text = []rune(s)
	if len(e.text) > maxLine {
		e.text = e.text[:maxLine]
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
		if unicode.IsPrint(k.Rune) && len(e.text) < maxLine {
			e.text = append(e.text[:e.cur], append([]rune{k.Rune}, e.text[e.cur:]...)...)
			e.cur++
		}
	case term.KeyLeft:
		if k.Ctrl {
			e.cur = e.wordBack()
		} else if e.cur > 0 {
			e.cur--
		}
	case term.KeyRight:
		if k.Ctrl {
			e.cur = e.wordForward()
		} else if e.cur < len(e.text) {
			e.cur++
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
		e.cut(max(0, e.cur-1), e.cur)
	case term.KeyDelete:
		e.cut(e.cur, min(len(e.text), e.cur+1))
	case term.KeyCtrlU:
		e.cut(0, e.cur)
	case term.KeyCtrlK:
		e.cut(e.cur, len(e.text))
	case term.KeyCtrlW:
		// Back to the space before the cursor, as a shell's Ctrl-W.
		i := e.cur
		for i > 0 && unicode.IsSpace(e.text[i-1]) {
			i--
		}
		for i > 0 && !unicode.IsSpace(e.text[i-1]) {
			i--
		}
		e.cut(i, e.cur)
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

// inWord: a word is letters and digits, in any script.
func inWord(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

// wordBack is the start of the word before the cursor.
func (e *lineEditor) wordBack() int {
	i := e.cur
	for i > 0 && !inWord(e.text[i-1]) {
		i--
	}
	for i > 0 && inWord(e.text[i-1]) {
		i--
	}
	return i
}

// wordForward is the end of the word after the cursor.
func (e *lineEditor) wordForward() int {
	i := e.cur
	for i < len(e.text) && !inWord(e.text[i]) {
		i++
	}
	for i < len(e.text) && inWord(e.text[i]) {
		i++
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
// character under it ("" at the end, where the caller draws a block one
// column wide), and after it. They take at most w columns, and the cursor
// is always in them: the window follows the cursor when it would leave it,
// and comes back left as far as the line's end lets it.
func (e *lineEditor) view(w int) (before, under, after string) {
	e.cur = max(0, min(e.cur, len(e.text)))
	cw := 1 // the block at the end
	if e.cur < len(e.text) {
		cw = max(1, term.RuneWidth(e.text[e.cur]))
	}
	e.off = max(0, min(e.off, e.cur))
	for e.off < e.cur && runesWidth(e.text[e.off:e.cur])+cw > w {
		e.off++
	}
	for e.off > 0 && runesWidth(e.text[e.off-1:])+1 <= w {
		e.off--
	}
	before = string(e.text[e.off:e.cur])
	if e.cur == len(e.text) {
		return before, "", ""
	}
	under = string(e.text[e.cur])
	room := w - runesWidth(e.text[e.off:e.cur]) - cw
	end := e.cur + 1
	for end < len(e.text) && runesWidth(e.text[e.cur+1:end+1]) <= room {
		end++
	}
	return before, under, string(e.text[e.cur+1 : end])
}
