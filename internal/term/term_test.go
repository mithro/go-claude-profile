package term

import (
	"os"
	"reflect"
	"strings"
	"testing"
)

func types(keys []Key) []KeyType {
	out := make([]KeyType, len(keys))
	for i, k := range keys {
		out[i] = k.Type
	}
	return out
}

func TestParseKeys(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want []KeyType
	}{
		{"arrows", "\x1b[A\x1b[B\x1b[C\x1b[D", []KeyType{KeyUp, KeyDown, KeyRight, KeyLeft}},
		{"application arrows", "\x1bOA\x1bOB", []KeyType{KeyUp, KeyDown}},
		{"enter both ways", "\r\n", []KeyType{KeyEnter, KeyEnter}},
		{"escape alone", "\x1b", []KeyType{KeyEsc}},
		{"alt and a letter is one ignored key", "\x1bq", []KeyType{KeyUnknown}},
		{"tab and back-tab", "\t\x1b[Z", []KeyType{KeyTab, KeyBackTab}},
		{"paging", "\x1b[5~\x1b[6~\x1b[H\x1b[F\x1b[1~\x1b[4~", []KeyType{KeyPgUp, KeyPgDn, KeyHome, KeyEnd, KeyHome, KeyEnd}},
		{"backspace both ways", "\x7f\x08", []KeyType{KeyBackspace, KeyBackspace}},
		{"control keys", "\x03\x04\x0c\x12\x15", []KeyType{KeyCtrlC, KeyCtrlD, KeyCtrlL, KeyCtrlR, KeyCtrlU}},
		{"an unknown sequence is one ignored key", "\x1b[99~x", []KeyType{KeyUnknown, KeyRune}},
		{"a sequence cut short", "\x1b[1;", []KeyType{KeyUnknown}},
		{"modified arrow still an arrow", "\x1b[1;5A", []KeyType{KeyUp}},
		{"delete", "\x1b[3~", []KeyType{KeyDelete}},
		{"home and end every way", "\x1b[H\x1b[F\x1b[1~\x1b[4~\x1b[7~\x1b[8~\x1bOH\x1bOF", []KeyType{KeyHome, KeyEnd, KeyHome, KeyEnd, KeyHome, KeyEnd, KeyHome, KeyEnd}},
		{"line-editing control keys", "\x01\x05\x0b\x17", []KeyType{KeyCtrlA, KeyCtrlE, KeyCtrlK, KeyCtrlW}},
		{"alt keys of line editing", "\x1bb\x1bf\x1b\x7f\x1b\x08", []KeyType{KeyAltB, KeyAltF, KeyAltBackspace, KeyAltBackspace}},
		{"ctrl arrows are still arrows", "\x1b[1;5D\x1b[1;5C", []KeyType{KeyLeft, KeyRight}},
	}
	for _, c := range cases {
		if got := types(Parse([]byte(c.in))); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: Parse(%q) = %v, want %v", c.name, c.in, got, c.want)
		}
	}
	got := Parse([]byte("aé日"))
	want := []Key{{Type: KeyRune, Rune: 'a'}, {Type: KeyRune, Rune: 'é'}, {Type: KeyRune, Rune: '日'}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("runes: %v, want %v", got, want)
	}
}

func TestWidth(t *testing.T) {
	cases := map[string]int{
		"":          0,
		"abc":       3,
		"●◐○‖▲▸⇄·…": 9, // the picker's own symbols are all one column
		"日本":        4,
		"é":        1, // a combining accent takes no column
		"🚀x":        3,
	}
	for s, want := range cases {
		if got := Width(s); got != want {
			t.Errorf("Width(%q) = %d, want %d", s, got, want)
		}
	}
}

func TestFitIsExact(t *testing.T) {
	for _, s := range []string{"", "short", "exactly-10", "much longer than ten columns", "日本語のテキスト", "a🚀b🚀c🚀d🚀"} {
		for _, f := range []func(string, int) string{Fit, FitLeft, FitRight} {
			for w := 0; w <= 12; w++ {
				if got := Width(f(s, w)); got != w {
					t.Errorf("fitting %q to %d gave %d columns: %q", s, w, got, f(s, w))
				}
			}
		}
	}
}

func TestTruncate(t *testing.T) {
	if got := Truncate("hello world", 8); got != "hello w…" {
		t.Errorf("Truncate = %q", got)
	}
	if got := TruncateLeft("/home/tim/src/project", 10); got != "…c/project" {
		t.Errorf("TruncateLeft = %q", got)
	}
	// A wide character that would straddle the cut is left out whole.
	if got := Truncate("日本語", 4); got != "日…" {
		t.Errorf("Truncate wide = %q", got)
	}
}

func TestClean(t *testing.T) {
	if got := Clean("  a\tb\n\x1b[31mc ✳️  d "); got != "a b [31mc ✳ d" {
		t.Errorf("Clean = %q", got)
	}
}

func TestLine(t *testing.T) {
	// A control character and a character that is not drawn are each a
	// space, and so one space with the white space around them; a
	// variation selector is a mark, and stays.
	if got := Line("  a\tb\x1b[2J\nc\u200bd \u202e e\u2764\ufe0f "); got != "a b [2J c d e\u2764\ufe0f" {
		t.Errorf("%q", got)
	}
}

func TestNotATerminal(t *testing.T) {
	f, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if IsTerminal(int(f.Fd())) {
		t.Error("/dev/null is not a terminal")
	}
	if _, err := MakeRaw(int(f.Fd())); err == nil {
		t.Error("MakeRaw on /dev/null should fail")
	}
	if _, err := MakeKeys(int(f.Fd())); err == nil {
		t.Error("MakeKeys on /dev/null should fail")
	}
}

func TestPrintableLeavesNothingATerminalActsOn(t *testing.T) {
	in := "a\x1b]0;title\x07b‮c\u009bd"
	got := Printable(in)
	if strings.ContainsFunc(got, func(r rune) bool { return r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0) || r == 0x202e }) {
		t.Errorf("Printable(%q) = %q", in, got)
	}
	if Width(got) != Width(in) {
		t.Errorf("Printable changed the width: %d, was %d", Width(got), Width(in))
	}
	if Printable("plain ✓ text") != "plain ✓ text" {
		t.Error("Printable changed text with nothing to remove")
	}
	if fit := Fit("\x1b[31mred", 12); strings.Contains(fit, "\x1b") || Width(fit) != 12 {
		t.Errorf("Fit = %q", fit)
	}
}

// A slow link delivers a key's bytes in two reads: they are one key, and
// never an Escape (which quits the picker) followed by letters.
func TestDecoderJoinsAKeySplitAcrossReads(t *testing.T) {
	feed := func(parts ...string) (got []Key, pending bool) {
		var d Decoder
		for _, p := range parts {
			got = append(got, d.Feed([]byte(p))...)
		}
		return got, d.Pending()
	}
	for _, c := range []struct {
		name  string
		parts []string
		want  []Key
	}{
		{"an arrow cut after ESC", []string{"\x1b", "[A"}, []Key{{Type: KeyUp}}},
		{"an arrow cut after ESC [", []string{"\x1b[", "A"}, []Key{{Type: KeyUp}}},
		{"page down cut in its number", []string{"x\x1b[", "6", "~y"}, []Key{{Type: KeyRune, Rune: 'x'}, {Type: KeyPgDn}, {Type: KeyRune, Rune: 'y'}}},
		{"a character cut in two", []string{"a\xe6\x97", "\xa5b"}, []Key{{Type: KeyRune, Rune: 'a'}, {Type: KeyRune, Rune: '日'}, {Type: KeyRune, Rune: 'b'}}},
		{"whole keys are not kept back", []string{"a\r"}, []Key{{Type: KeyRune, Rune: 'a'}, {Type: KeyEnter}}},
	} {
		got, pending := feed(c.parts...)
		if !reflect.DeepEqual(got, c.want) || pending {
			t.Errorf("%s: got %v (pending %v), want %v", c.name, got, pending, c.want)
		}
	}

	var d Decoder
	if got := d.Feed([]byte("\x1b")); len(got) != 0 || !d.Pending() {
		t.Fatalf("a lone ESC was not kept back: %v", got)
	}
	if got := d.Flush(); !reflect.DeepEqual(got, []Key{{Type: KeyEsc}}) || d.Pending() {
		t.Errorf("a lone ESC that nothing followed = %v, want Escape", got)
	}
	d.Feed([]byte("\x1b["))
	if got := d.Flush(); !reflect.DeepEqual(got, []Key{{Type: KeyUnknown}}) {
		t.Errorf("an unfinished sequence = %v, want no key", got)
	}
	if got := d.Flush(); got != nil {
		t.Errorf("Flush with nothing kept back = %v", got)
	}
}

// Ctrl-Left and Ctrl-Right are Left and Right marked Ctrl: a line being
// typed moves by a word with them, and everywhere else they are the
// arrows they always were. No other key is marked.
func TestCtrlArrowsAreMarked(t *testing.T) {
	got := Parse([]byte("\x1b[1;5D\x1b[1;5C\x1b[D\x1b[C\x1b[1;2D\x1b[1;5A"))
	want := []Key{{Type: KeyLeft, Ctrl: true}, {Type: KeyRight, Ctrl: true}, {Type: KeyLeft}, {Type: KeyRight}, {Type: KeyLeft}, {Type: KeyUp}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Parse = %+v, want %+v", got, want)
	}
}

// Only the Alt keys a line editor uses are keys; every other Alt key is
// still one ignored key, and never Escape followed by the key.
func TestOtherAltKeysStayUnknown(t *testing.T) {
	if got := types(Parse([]byte("\x1bB\x1bF\x1bd\x1b\x01"))); !reflect.DeepEqual(got, []KeyType{KeyUnknown, KeyUnknown, KeyUnknown, KeyUnknown}) {
		t.Errorf("other Alt keys = %v", got)
	}
}

// Alt+n is ESC and n at once: not Escape and then n, which in the picker
// would go back and start a session.
func TestAltKeyIsNotEscapeThenTheKey(t *testing.T) {
	if got := types(Parse([]byte("\x1bn"))); !reflect.DeepEqual(got, []KeyType{KeyUnknown}) {
		t.Errorf("Alt+n = %v", got)
	}
	if got := types(Parse([]byte("\x1b\x1b"))); !reflect.DeepEqual(got, []KeyType{KeyEsc, KeyEsc}) {
		t.Errorf("Escape twice = %v", got)
	}
	if got := types(Parse([]byte("\x1b"))); !reflect.DeepEqual(got, []KeyType{KeyEsc}) {
		t.Errorf("Escape = %v", got)
	}
}

func TestWideTableIsInOrderAndCoversTheEmojiDrawnAsPictures(t *testing.T) {
	for i, w := range wide {
		if w[0] > w[1] || (i > 0 && wide[i-1][1] >= w[0]) {
			t.Fatalf("wide[%d] = %X is out of order", i, w)
		}
	}
	for _, r := range "🟢🟡🟠🟥🟫🀄🆎🆑🆚😀🚀🤖🫠⌚✅日本한ｆ" {
		if RuneWidth(r) != 2 {
			t.Errorf("RuneWidth(%q U+%X) = %d, want 2", r, r, RuneWidth(r))
		}
	}
	// One column: Latin, the picker's own symbols, and signs that are text
	// unless a variation selector asks for the picture.
	for _, r := range "aé●◐○‖▲▸⇄·…↑↓─│✓✔☀❤" {
		if RuneWidth(r) != 1 {
			t.Errorf("RuneWidth(%q U+%X) = %d, want 1", r, r, RuneWidth(r))
		}
	}
	// A Hangul syllable written as its three parts is one two-column cell.
	if got := Width("한"); got != 2 {
		t.Errorf("a decomposed Hangul syllable = %d columns, want 2", got)
	}
}

func TestPrintableReplacesBytesThatAreNotUTF8(t *testing.T) {
	if got := Printable("a\x9b2Jb"); got != "a?2Jb" {
		t.Errorf("a lone 0x9B: %q", got)
	}
	if got := Fit("a\xffb", 5); got != "a?b  " {
		t.Errorf("Fit: %q", got)
	}
}

// What a terminal sends between the marks of a bracketed paste is not
// typed: its printing characters are runes marked as pasted, and nothing
// else in it is a key, however the reads cut it.
func TestDecoderTakesAPasteForNoKey(t *testing.T) {
	const paste = "\x1b[200~fly away\r\x1b[B\ny\x03q日\x1b[201~"
	want := []Key{{Type: KeyRune, Rune: 'a'}}
	for _, r := range "fly away[Byq日" {
		want = append(want, Key{Type: KeyRune, Rune: r, Paste: true})
	}
	want = append(want, Key{Type: KeyEnter}, Key{Type: KeyRune, Rune: 'y'})
	whole := "a" + paste + "\ry"
	if got := Parse([]byte(whole)); !reflect.DeepEqual(got, want) {
		t.Errorf("in one read:\n got %v\nwant %v", got, want)
	}
	for cut := 1; cut < len(whole); cut++ {
		var d Decoder
		got := append(d.Feed([]byte(whole[:cut])), d.Feed([]byte(whole[cut:]))...)
		if !reflect.DeepEqual(got, want) || d.Pending() || d.Pasting() {
			t.Errorf("cut at %d:\n got %v\nwant %v", cut, got, want)
		}
	}
	var d Decoder
	var got []Key
	for i := range len(whole) {
		got = append(got, d.Feed([]byte{whole[i]})...)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("a byte at a time:\n got %v\nwant %v", got, want)
	}

	// A pause inside a paste does not end it, and makes nothing a key.
	d = Decoder{}
	d.Feed([]byte("\x1b[200~x\x1b"))
	if got := d.Flush(); got != nil || !d.Pasting() {
		t.Errorf("a pause inside a paste: %v, pasting %v", got, d.Pasting())
	}
	if got := d.Feed([]byte("\ry")); !reflect.DeepEqual(got, []Key{{Type: KeyRune, Rune: 'y', Paste: true}}) {
		t.Errorf("after the pause: %v", got)
	}
	// A paste whose end never comes can be ended: the keys work again.
	d.EndPaste()
	if got := d.Feed([]byte("q")); !reflect.DeepEqual(got, []Key{{Type: KeyRune, Rune: 'q'}}) || d.Pasting() {
		t.Errorf("after EndPaste: %v", got)
	}
	// The mark that ends a paste, with none begun, is no key.
	if got := Parse([]byte("\x1b[201~y")); !reflect.DeepEqual(got, []Key{{Type: KeyUnknown}, {Type: KeyRune, Rune: 'y'}}) {
		t.Errorf("an end without a start: %v", got)
	}
	// Escape typed just before a paste is still Escape.
	if got := Parse([]byte("\x1b\x1b[200~y\x1b[201~")); !reflect.DeepEqual(got, []Key{{Type: KeyEsc}, {Type: KeyRune, Rune: 'y', Paste: true}}) {
		t.Errorf("Escape, then a paste: %v", got)
	}
}

// Inside a paste a pause of any length is only a pause (the terminal, or
// a slow link, sends a long paste in pieces): what was kept back for its
// rest is still there when the rest comes. Thrown away, the first half of
// the mark that ends the paste would leave the paste without an end, and
// the first bytes of a character would lose the character.
func TestDecoderKeepsWhatAPasteWasCutInAcrossAPause(t *testing.T) {
	pastedKeys := func(s string) []Key {
		var keys []Key
		for _, r := range s {
			keys = append(keys, Key{Type: KeyRune, Rune: r, Paste: true})
		}
		return keys
	}
	const end = "\x1b[201~"
	for cut := 1; cut < len(end); cut++ {
		var d Decoder
		got := d.Feed([]byte("\x1b[200~no\r" + end[:cut]))
		if !d.Pending() {
			t.Errorf("end mark cut at %d: nothing is kept back", cut)
		}
		// More than one pause: the reader flushes every partWait.
		got = append(got, d.Flush()...)
		got = append(got, d.Flush()...)
		if !d.Pasting() || !d.Pending() {
			t.Errorf("end mark cut at %d: after the pause pasting %v, pending %v", cut, d.Pasting(), d.Pending())
		}
		got = append(got, d.Feed([]byte(end[cut:]+"\r"))...)
		if want := append(pastedKeys("no"), Key{Type: KeyEnter}); !reflect.DeepEqual(got, want) || d.Pasting() || d.Pending() {
			t.Errorf("end mark cut at %d:\n got %v\nwant %v (pasting %v, pending %v)", cut, got, want, d.Pasting(), d.Pending())
		}
	}
	const char = "日"
	for cut := 1; cut < len(char); cut++ {
		var d Decoder
		got := d.Feed([]byte("\x1b[200~a" + char[:cut]))
		got = append(got, d.Flush()...)
		got = append(got, d.Feed([]byte(char[cut:]+"b"+end))...)
		if want := pastedKeys("a日b"); !reflect.DeepEqual(got, want) || d.Pasting() || d.Pending() {
			t.Errorf("character cut at %d:\n got %v\nwant %v", cut, got, want)
		}
	}
	// What looked like the start of the end mark and was not is pasted
	// text like the rest, and no key.
	var d Decoder
	got := d.Feed([]byte("\x1b[200~a\x1b[20"))
	got = append(got, d.Flush()...)
	got = append(got, d.Feed([]byte("0~\rb"+end))...)
	if want := pastedKeys("a[200~b"); !reflect.DeepEqual(got, want) || d.Pasting() {
		t.Errorf("not the end mark after all:\n got %v\nwant %v", got, want)
	}
	// Ending a paste that never ended still drops what was kept back.
	d = Decoder{}
	d.Feed([]byte("\x1b[200~a\x1b[20"))
	d.Flush()
	d.EndPaste()
	if got := d.Feed([]byte("q")); !reflect.DeepEqual(got, []Key{{Type: KeyRune, Rune: 'q'}}) || d.Pending() {
		t.Errorf("after EndPaste: %v", got)
	}
}
