package term

import "unicode/utf8"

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
)

// Key is one key press.
type Key struct {
	Type KeyType
	Rune rune
}

// csiKeys are the final bytes (and the ~ codes) of the escape sequences
// terminals send for the keys the picker uses.
var csiFinal = map[byte]KeyType{'A': KeyUp, 'B': KeyDown, 'C': KeyRight, 'D': KeyLeft, 'H': KeyHome, 'F': KeyEnd, 'Z': KeyBackTab, 'I': KeyFocusIn, 'O': KeyFocusOut}
var csiTilde = map[string]KeyType{"1": KeyHome, "7": KeyHome, "4": KeyEnd, "8": KeyEnd, "5": KeyPgUp, "6": KeyPgDn}

// Parse decodes input that is known to be whole: an ESC that ends it is
// the Escape key itself.
func Parse(buf []byte) []Key {
	keys, rest := parse(buf)
	return append(keys, flush(rest)...)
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
type Decoder struct{ pending []byte }

// Feed adds what one read returned and returns the keys that are whole.
func (d *Decoder) Feed(b []byte) []Key {
	keys, rest := parse(append(d.pending, b...))
	d.pending = append([]byte(nil), rest...)
	return keys
}

// Pending reports whether the start of a sequence is being kept back.
func (d *Decoder) Pending() bool { return len(d.pending) > 0 }

// Flush returns what the kept-back bytes stand for now that no more came.
func (d *Decoder) Flush() []Key {
	keys := flush(d.pending)
	d.pending = nil
	return keys
}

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
				// once: not a key the picker has, and never Escape
				// followed by that key.
				_, n := utf8.DecodeRune(buf[i+1:])
				if !utf8.FullRune(buf[i+1:]) {
					return keys, buf[i:]
				}
				keys = append(keys, Key{Type: KeyUnknown})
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
			keys = append(keys, Key{Type: t})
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
		case b == 0x03:
			keys = append(keys, Key{Type: KeyCtrlC})
			i++
		case b == 0x04:
			keys = append(keys, Key{Type: KeyCtrlD})
			i++
		case b == 0x0c:
			keys = append(keys, Key{Type: KeyCtrlL})
			i++
		case b == 0x12:
			keys = append(keys, Key{Type: KeyCtrlR})
			i++
		case b == 0x15:
			keys = append(keys, Key{Type: KeyCtrlU})
			i++
		case b < 0x20:
			keys = append(keys, Key{Type: KeyUnknown})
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
