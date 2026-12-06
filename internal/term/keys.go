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
)

// Key is one key press.
type Key struct {
	Type KeyType
	Rune rune
}

// csiKeys are the final bytes (and the ~ codes) of the escape sequences
// terminals send for the keys the picker uses.
var csiFinal = map[byte]KeyType{'A': KeyUp, 'B': KeyDown, 'C': KeyRight, 'D': KeyLeft, 'H': KeyHome, 'F': KeyEnd, 'Z': KeyBackTab}
var csiTilde = map[string]KeyType{"1": KeyHome, "7": KeyHome, "4": KeyEnd, "8": KeyEnd, "5": KeyPgUp, "6": KeyPgDn}

// Parse decodes what one read from a raw terminal returned. A terminal
// sends a key's whole escape sequence at once, so an ESC that ends the
// input is the Escape key itself.
func Parse(buf []byte) []Key {
	var keys []Key
	for i := 0; i < len(buf); {
		b := buf[i]
		switch {
		case b == 0x1b:
			if i+1 >= len(buf) {
				keys = append(keys, Key{Type: KeyEsc})
				i++
				continue
			}
			if buf[i+1] != '[' && buf[i+1] != 'O' {
				// Alt+key, or two keys in one read: Escape, then the rest.
				keys = append(keys, Key{Type: KeyEsc})
				i++
				continue
			}
			j := i + 2
			for j < len(buf) && (buf[j] < 0x40 || buf[j] > 0x7e) {
				j++
			}
			if j >= len(buf) {
				keys = append(keys, Key{Type: KeyUnknown})
				i = len(buf)
				continue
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
	return keys
}
