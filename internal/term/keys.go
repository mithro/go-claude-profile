package term

import (
	"bytes"
	"unicode"
	"unicode/utf8"
)

// KeyType says which key was pressed.
type KeyType int

const (
	KeyRune KeyType = iota // a printable character, in Key.Rune
	KeyEnter
	KeyEsc
	KeyTab
	KeyBackTab
	KeyBackspace
	KeyUp
	KeyDown
	KeyLeft
	KeyRight
	KeyHome
	KeyEnd
	KeyPgUp
	KeyPgDn
	KeyCtrlC
	KeyCtrlD
	KeyCtrlL
	KeyCtrlR
	KeyCtrlU
	KeyUnknown // a sequence this decoder does not know; ignored
	// What a terminal sends when it gains and loses the focus, once it
	// has been asked to say (ESC [ ? 1004 h). They are not key presses.
	KeyFocusIn
	KeyFocusOut
	// The keys of editing a line, which nothing else uses: Delete, Ctrl-A,
	// Ctrl-E, Ctrl-K, Ctrl-W, and the only Alt keys that are keys
	// (Alt-B, Alt-F, Alt-Backspace; every other is KeyUnknown).
	KeyDelete
	KeyCtrlA
	KeyCtrlE
	KeyCtrlK
	KeyCtrlW
	KeyAltB
	KeyAltF
	KeyAltBackspace
)

// Key is one key press.
type Key struct {
	Type KeyType
	Rune rune
	// Paste: the character was not typed. The terminal sent it between the
	// marks of a bracketed paste (see Decoder), and it is always a KeyRune:
	// nothing pasted is Enter, Escape or any other key.
	Paste bool
	// Ctrl: Ctrl was held with Left or Right (ESC [ 1 ; 5 D and C). A line
	// being typed moves by a word for it; everywhere else the key is the
	// arrow it is. No other key is marked.
	Ctrl bool
}

// What a terminal in bracketed paste mode sends before and after what is
// pasted into it. PasteOn asks for that mode and PasteOff ends it.
const (
	PasteOn  = "\x1b[?2004h"
	PasteOff = "\x1b[?2004l"
)

var pasteStart, pasteEnd = []byte("\x1b[200~"), []byte("\x1b[201~")

// csiKeys are the final bytes (and the ~ codes) of the escape sequences
// terminals send for the keys the picker uses.
var csiFinal = map[byte]KeyType{'A': KeyUp, 'B': KeyDown, 'C': KeyRight, 'D': KeyLeft, 'H': KeyHome, 'F': KeyEnd, 'Z': KeyBackTab, 'I': KeyFocusIn, 'O': KeyFocusOut}
var csiTilde = map[string]KeyType{"1": KeyHome, "7": KeyHome, "4": KeyEnd, "8": KeyEnd, "5": KeyPgUp, "6": KeyPgDn, "3": KeyDelete}

// altKeys are the Alt keys that are keys: those of editing a line.
var altKeys = map[byte]KeyType{'b': KeyAltB, 'f': KeyAltF, 0x7f: KeyAltBackspace, 0x08: KeyAltBackspace}

// ctrlKeys are the control characters that are keys, other than Enter,
// Tab and Backspace.
var ctrlKeys = map[byte]KeyType{0x01: KeyCtrlA, 0x03: KeyCtrlC, 0x04: KeyCtrlD, 0x05: KeyCtrlE, 0x0b: KeyCtrlK,
	0x0c: KeyCtrlL, 0x12: KeyCtrlR, 0x15: KeyCtrlU, 0x17: KeyCtrlW}

// Parse decodes input that is known to be whole: an ESC that ends it is
// the Escape key itself.
func Parse(buf []byte) []Key {
	var d Decoder
	keys := d.Feed(buf)
	return append(keys, d.Flush()...)
}

// flush is what the start of a sequence that was never finished stands
// for: a lone ESC is the Escape key, anything else is not a key.
func flush(rest []byte) []Key {
	switch {
	case len(rest) == 0:
		return nil
	case len(rest) == 1 && rest[0] == 0x1b:
		return []Key{{Type: KeyEsc}}
	}
	return []Key{{Type: KeyUnknown}}
}

// Decoder turns what is read from a raw terminal into keys. A key's escape
// sequence, or the bytes of one character, may arrive in two reads (a slow
// link does that): Feed keeps an unfinished end back, and the reader calls
// Flush when nothing more has come for a moment.
//
// What a terminal in bracketed paste mode sends between its two marks was
// pasted, not typed, and none of it is a key: its printing characters come
// out as runes marked Paste, and everything else in it (a line's end, an
// escape sequence) comes out as nothing.
type Decoder struct {
	pending []byte
	paste   bool // between the two marks of a paste
}

// Feed adds what one read returned and returns the keys that are whole.
func (d *Decoder) Feed(b []byte) []Key {
	buf := append(d.pending, b...)
	d.pending = nil
	var keys []Key
	for {
		if d.paste {
			end := bytes.Index(buf, pasteEnd)
			if end < 0 {
				keep := unfinishedPaste(buf)
				keys = append(keys, pasted(buf[:len(buf)-keep])...)
				d.pending = append([]byte(nil), buf[len(buf)-keep:]...)
				return keys
			}
			keys = append(keys, pasted(buf[:end])...)
			buf, d.paste = buf[end+len(pasteEnd):], false
			continue
		}
		start := bytes.Index(buf, pasteStart)
		if start < 0 {
			typed, rest := parse(buf)
			d.pending = append([]byte(nil), rest...)
			return append(keys, typed...)
		}
		// What is before the mark is whole: the mark is not its rest.
		typed, rest := parse(buf[:start])
		keys = append(append(keys, typed...), flush(rest)...)
		buf, d.paste = buf[start+len(pasteStart):], true
	}
}

// unfinishedPaste is how many bytes at the end of buf, which is inside a
// paste, cannot be judged yet: the start of the mark that ends the paste,
// or the first bytes of a character.
func unfinishedPaste(buf []byte) int {
	for n := min(len(pasteEnd)-1, len(buf)); n > 0; n-- {
		if bytes.HasPrefix(pasteEnd, buf[len(buf)-n:]) {
			return n
		}
	}
	for n := 1; n < utf8.UTFMax && n <= len(buf); n++ {
		if tail := buf[len(buf)-n:]; utf8.RuneStart(tail[0]) {
			if !utf8.FullRune(tail) {
				return n
			}
			break
		}
	}
	return 0
}

// pasted is the printing characters of buf, each marked as pasted.
func pasted(buf []byte) []Key {
	var keys []Key
	for _, r := range string(buf) {
		if r != utf8.RuneError && unicode.IsPrint(r) {
			keys = append(keys, Key{Type: KeyRune, Rune: r, Paste: true})
		}
	}
	return keys
}

// Pending reports whether the start of a sequence is being kept back.
func (d *Decoder) Pending() bool { return len(d.pending) > 0 }

// Flush returns what the kept-back bytes stand for now that no more came.
// Inside a paste nothing is a key, and a pause is only a pause: the bytes
// are kept for their rest (the other half of the mark that ends the
// paste, or of a character), however long it takes. EndPaste drops them.
func (d *Decoder) Flush() []Key {
	if d.paste {
		return nil
	}
	keys := flush(d.pending)
	d.pending = nil
	return keys
}

// Pasting reports whether the mark that starts a paste was read and the
// one that ends it was not yet.
func (d *Decoder) Pasting() bool { return d.paste }

// EndPaste ends a paste whose end never came: what is read from here on
// is typed again. A terminal that stopped in the middle of a paste would
// otherwise leave no key working, the ones that leave included.
func (d *Decoder) EndPaste() { d.paste, d.pending = false, nil }

// parse decodes buf and returns as rest an end that may be the start of a
// longer sequence: a lone ESC, an escape sequence without its final byte,
// or the first bytes of a character.
func parse(buf []byte) (keys []Key, rest []byte) {
	for i := 0; i < len(buf); {
		b := buf[i]
		switch {
		case b == 0x1b:
			if i+1 >= len(buf) {
				return keys, buf[i:]
			}
			if buf[i+1] == 0x1b {
				keys = append(keys, Key{Type: KeyEsc})
				i++
				continue
			}
			if buf[i+1] != '[' && buf[i+1] != 'O' {
				// Alt+key, which a terminal sends as ESC and the key at
				// once: one of the line editor's (altKeys) or not a key
				// the picker has, and never Escape followed by that key.
				_, n := utf8.DecodeRune(buf[i+1:])
				if !utf8.FullRune(buf[i+1:]) {
					return keys, buf[i:]
				}
				t, ok := altKeys[buf[i+1]]
				if !ok {
					t = KeyUnknown
				}
				keys = append(keys, Key{Type: t})
				i += 1 + n
				continue
			}
			j := i + 2
			for j < len(buf) && (buf[j] < 0x40 || buf[j] > 0x7e) {
				j++
			}
			if j >= len(buf) {
				return keys, buf[i:]
			}
			params, final := string(buf[i+2:j]), buf[j]
			t := KeyUnknown
			if final == '~' {
				if k, ok := csiTilde[params]; ok {
					t = k
				}
			} else if k, ok := csiFinal[final]; ok {
				t = k
			}
			ctrl := params == "1;5" && (t == KeyLeft || t == KeyRight)
			keys = append(keys, Key{Type: t, Ctrl: ctrl})
			i = j + 1
		case b == '\r' || b == '\n':
			keys = append(keys, Key{Type: KeyEnter})
			i++
		case b == '\t':
			keys = append(keys, Key{Type: KeyTab})
			i++
		case b == 0x7f || b == 0x08:
			keys = append(keys, Key{Type: KeyBackspace})
			i++
		case b < 0x20:
			t, ok := ctrlKeys[b]
			if !ok {
				t = KeyUnknown
			}
			keys = append(keys, Key{Type: t})
			i++
		default:
			if !utf8.FullRune(buf[i:]) {
				return keys, buf[i:]
			}
			r, n := utf8.DecodeRune(buf[i:])
			if r == utf8.RuneError && n <= 1 {
				keys = append(keys, Key{Type: KeyUnknown})
				i++
				continue
			}
			keys = append(keys, Key{Type: KeyRune, Rune: r})
			i += n
		}
	}
	return keys, nil
}
