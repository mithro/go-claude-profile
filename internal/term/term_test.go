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
		{"escape then a letter", "\x1bq", []KeyType{KeyEsc, KeyRune}},
		{"tab and back-tab", "\t\x1b[Z", []KeyType{KeyTab, KeyBackTab}},
		{"paging", "\x1b[5~\x1b[6~\x1b[H\x1b[F\x1b[1~\x1b[4~", []KeyType{KeyPgUp, KeyPgDn, KeyHome, KeyEnd, KeyHome, KeyEnd}},
		{"backspace both ways", "\x7f\x08", []KeyType{KeyBackspace, KeyBackspace}},
		{"control keys", "\x03\x04\x0c\x12\x15", []KeyType{KeyCtrlC, KeyCtrlD, KeyCtrlL, KeyCtrlR, KeyCtrlU}},
		{"an unknown sequence is one ignored key", "\x1b[200~x", []KeyType{KeyUnknown, KeyRune}},
		{"a sequence cut short", "\x1b[1;", []KeyType{KeyUnknown}},
		{"modified arrow still an arrow", "\x1b[1;5A", []KeyType{KeyUp}},
	}
	for _, c := range cases {
		if got := types(Parse([]byte(c.in))); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: Parse(%q) = %v, want %v", c.name, c.in, got, c.want)
		}
	}
	got := Parse([]byte("aé日"))
	want := []Key{{KeyRune, 'a'}, {KeyRune, 'é'}, {KeyRune, '日'}}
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
