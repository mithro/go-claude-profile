package term

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// RuneWidth is the number of columns r takes: 0 for combining marks,
// format characters and the vowels and final consonants that join a Hangul
// syllable, 2 for wide characters, else 1.
func RuneWidth(r rune) int {
	if r == 0 || unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Me, r) || unicode.Is(unicode.Cf, r) ||
		(r >= 0x1160 && r <= 0x11FF) || (r >= 0xD7B0 && r <= 0xD7FF) {
		return 0
	}
	if r < 0x1100 {
		return 1
	}
	if _, found := slices.BinarySearchFunc(wide, r, func(w [2]rune, r rune) int {
		switch {
		case r < w[0]:
			return 1
		case r > w[1]:
			return -1
		}
		return 0
	}); found {
		return 2
	}
	return 1
}

// Width is the number of columns s takes.
func Width(s string) int {
	n := 0
	for _, r := range s {
		n += RuneWidth(r)
	}
	return n
}

// Clean makes s safe to put in one cell of the screen: control characters
// become spaces, runs of white space one space, and the variation
// selectors that make a terminal redraw the previous character as a
// two-column emoji are dropped (terminals disagree about that width).
func Clean(s string) string {
	var b strings.Builder
	space := false
	for _, r := range s {
		switch {
		case r == 0xFE0F || r == 0xFE0E || r == 0x200D:
			continue
		case unicode.IsSpace(r) || unicode.IsControl(r):
			space = true
			continue
		}
		if space && b.Len() > 0 {
			b.WriteByte(' ')
		}
		space = false
		b.WriteRune(r)
	}
	return b.String()
}

// Line is s as one line of plain text, for output that is not the screen's
// cells: each control character and each character that is not drawn
// becomes a space, and each run of white space one space.
func Line(s string) string {
	return strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || !unicode.IsPrint(r) && !unicode.IsSpace(r) {
			return ' '
		}
		return r
	}, s)), " ")
}

// Printable is s with nothing in it that a terminal would act on rather
// than draw: each control character becomes a space, the characters that
// change the direction of the text after them are dropped, and bytes that
// are not UTF-8 (a lone 0x9B is an escape to a terminal in 8-bit mode)
// become "?". What is measured and cut is always the result, never s.
func Printable(s string) string {
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "?")
	}
	bad := func(r rune) bool { return unicode.IsControl(r) || bidi(r) }
	if strings.IndexFunc(s, bad) < 0 {
		return s
	}
	return strings.Map(func(r rune) rune {
		switch {
		case bidi(r):
			return -1
		case unicode.IsControl(r):
			return ' '
		}
		return r
	}, s)
}

func bidi(r rune) bool {
	return r == 0x061C || r == 0x200E || r == 0x200F || (r >= 0x202A && r <= 0x202E) || (r >= 0x2066 && r <= 0x2069)
}

// Truncate cuts s to at most w columns, ending it with … when it was cut.
func Truncate(s string, w int) string {
	if w <= 0 {
		return ""
	}
	if Width(s) <= w {
		return s
	}
	var b strings.Builder
	n := 0
	for _, r := range s {
		rw := RuneWidth(r)
		if n+rw > w-1 {
			break
		}
		b.WriteRune(r)
		n += rw
	}
	return b.String() + "…"
}

// TruncateLeft cuts s to at most w columns keeping its end, starting it
// with … when it was cut: the end of a path says more than its start.
func TruncateLeft(s string, w int) string {
	if w <= 0 {
		return ""
	}
	if Width(s) <= w {
		return s
	}
	rs := []rune(s)
	n, i := 0, len(rs)
	for i > 0 {
		rw := RuneWidth(rs[i-1])
		if n+rw > w-1 {
			break
		}
		n += rw
		i--
	}
	return "…" + string(rs[i:])
}

// Fit is s cut or padded with spaces to exactly w columns.
func Fit(s string, w int) string {
	s = Truncate(Printable(s), w)
	if pad := w - Width(s); pad > 0 {
		s += strings.Repeat(" ", pad)
	}
	return s
}

// FitLeft is Fit, cutting from the left.
func FitLeft(s string, w int) string {
	s = TruncateLeft(Printable(s), w)
	if pad := w - Width(s); pad > 0 {
		s += strings.Repeat(" ", pad)
	}
	return s
}

// FitRight is s cut or padded on the left to exactly w columns.
func FitRight(s string, w int) string {
	s = Truncate(Printable(s), w)
	if pad := w - Width(s); pad > 0 {
		s = strings.Repeat(" ", pad) + s
	}
	return s
}
