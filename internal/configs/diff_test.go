package configs

import (
	"fmt"
	"math/rand"
	"reflect"
	"strings"
	"testing"
)

// numbered is n lines "l0" … "l<n-1>", each ended by a newline, with the
// lines in change replaced.
func numbered(n int, change map[int]string) []byte {
	var b strings.Builder
	for i := range n {
		if s, ok := change[i]; ok {
			b.WriteString(s + "\n")
		} else {
			fmt.Fprintf(&b, "l%d\n", i)
		}
	}
	return []byte(b.String())
}

func TestUnified(t *testing.T) {
	cases := map[string]struct {
		have, want     string
		context        int
		lines          []string
		removed, added int
	}{
		"identical":         {"a\nb\n", "a\nb\n", 3, []string{}, 0, 0},
		"both empty":        {"", "", 3, []string{}, 0, 0},
		"addition at end":   {"a\nb\n", "a\nb\nc\n", 3, []string{" a", " b", "+c"}, 0, 1},
		"addition at start": {"b\nc\n", "a\nb\nc\n", 3, []string{"+a", " b", " c"}, 0, 1},
		"addition inside":   {"a\nc\n", "a\nb\nc\n", 3, []string{" a", "+b", " c"}, 0, 1},
		"removal at end":    {"a\nb\nc\n", "a\nb\n", 3, []string{" a", " b", "-c"}, 1, 0},
		"removal inside":    {"a\nb\nc\n", "a\nc\n", 3, []string{" a", "-b", " c"}, 1, 0},
		"change":            {"a\nb\nc\n", "a\nX\nc\n", 3, []string{" a", "-b", "+X", " c"}, 1, 1},
		"empty have":        {"", "a\nb\n", 3, []string{"+a", "+b"}, 0, 2},
		"empty want":        {"a\nb\n", "", 3, []string{"-a", "-b"}, 2, 0},
		"no final newline":  {"a\nb", "a\nc", 3, []string{" a", "-b", "+c"}, 1, 1},
		"one side no final": {"a\nb\n", "a\nc", 3, []string{" a", "-b", "+c", "+" + NoFinalNewline}, 1, 2},
		"single lines":      {"x", "y", 3, []string{"-x", "+y"}, 1, 1},
		"no context":        {"a\nb\nc\n", "a\nX\nc\n", 0, []string{"-b", "+X"}, 1, 1},
		"an empty line":     {"a\n\nb\n", "a\nb\n", 3, []string{" a", "-", " b"}, 1, 0},
		"everything":        {"a\nb\n", "c\nd\ne\n", 3, []string{"-a", "-b", "+c", "+d", "+e"}, 2, 3},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			d := Unified([]byte(tc.have), []byte(tc.want), tc.context)
			if d.Lines == nil {
				t.Fatalf("Lines is nil: that means too long to compare")
			}
			if !reflect.DeepEqual(d.Lines, tc.lines) {
				t.Errorf("Lines = %q, want %q", d.Lines, tc.lines)
			}
			if d.Removed != tc.removed || d.Added != tc.added {
				t.Errorf("Removed, Added = %d, %d, want %d, %d", d.Removed, d.Added, tc.removed, tc.added)
			}
		})
	}
}

// A change in the middle of a long text is shown with exactly context
// lines on each side.
func TestUnifiedContext(t *testing.T) {
	have, want := numbered(21, nil), numbered(21, map[int]string{10: "X"})
	for context, lines := range map[int][]string{
		0: {"-l10", "+X"},
		1: {" l9", "-l10", "+X", " l11"},
		3: {" l7", " l8", " l9", "-l10", "+X", " l11", " l12", " l13"},
	} {
		d := Unified(have, want, context)
		if !reflect.DeepEqual(d.Lines, lines) {
			t.Errorf("context %d: Lines = %q, want %q", context, d.Lines, lines)
		}
		if d.Removed != 1 || d.Added != 1 {
			t.Errorf("context %d: Removed, Added = %d, %d", context, d.Removed, d.Added)
		}
	}
	// Near an end there are fewer lines to show, and no more is invented.
	d := Unified(numbered(5, nil), numbered(5, map[int]string{1: "X"}), 3)
	if want := []string{" l0", "-l1", "+X", " l2", " l3", " l4"}; !reflect.DeepEqual(d.Lines, want) {
		t.Errorf("near the start: Lines = %q, want %q", d.Lines, want)
	}
}

func TestUnifiedHunks(t *testing.T) {
	have := numbered(21, nil)
	want := numbered(21, map[int]string{2: "X", 18: "Y"})
	d := Unified(have, want, 1)
	lines := []string{" l1", "-l2", "+X", " l3", "@@", " l17", "-l18", "+Y", " l19"}
	if !reflect.DeepEqual(d.Lines, lines) {
		t.Errorf("Lines = %q, want %q", d.Lines, lines)
	}
	if d.Removed != 2 || d.Added != 2 {
		t.Errorf("Removed, Added = %d, %d, want 2, 2", d.Removed, d.Added)
	}

	// Two changes whose context meets are one hunk.
	d = Unified(numbered(9, nil), numbered(9, map[int]string{2: "X", 5: "Y"}), 1)
	lines = []string{" l1", "-l2", "+X", " l3", " l4", "-l5", "+Y", " l6"}
	if !reflect.DeepEqual(d.Lines, lines) {
		t.Errorf("touching hunks: Lines = %q, want %q", d.Lines, lines)
	}
	// With one line between the contexts they are two.
	d = Unified(numbered(9, nil), numbered(9, map[int]string{1: "X", 6: "Y"}), 1)
	lines = []string{" l0", "-l1", "+X", " l2", "@@", " l5", "-l6", "+Y", " l7"}
	if !reflect.DeepEqual(d.Lines, lines) {
		t.Errorf("separate hunks: Lines = %q, want %q", d.Lines, lines)
	}
}

// Texts that differ on every line and are too long for the table give the
// counts alone.
func TestUnifiedTooLong(t *testing.T) {
	const n = 2100
	if n*n <= maxDiffCells {
		t.Fatalf("%d lines a side no longer exceeds the bound of %d cells", n, maxDiffCells)
	}
	var have, want strings.Builder
	for i := range n {
		fmt.Fprintf(&have, "have %d\n", i)
		fmt.Fprintf(&want, "want %d\n", i)
	}
	d := Unified([]byte(have.String()), []byte(want.String()), 3)
	if d.Lines != nil {
		t.Errorf("Lines has %d lines, want nil", len(d.Lines))
	}
	if d.Removed != n || d.Added != n {
		t.Errorf("Removed, Added = %d, %d, want %d, %d", d.Removed, d.Added, n, n)
	}
	if got, want := d.Summary(), "2100 lines removed, 2100 lines added"; got != want {
		t.Errorf("Summary = %q, want %q", got, want)
	}

	// The bound is on what differs: a long text with one line changed is
	// compared.
	d = Unified(numbered(6000, nil), numbered(6000, map[int]string{3000: "X"}), 1)
	if want := []string{" l2999", "-l3000", "+X", " l3001"}; !reflect.DeepEqual(d.Lines, want) {
		t.Errorf("long text, one change: Lines = %q, want %q", d.Lines, want)
	}
}

func TestLineDiffSummary(t *testing.T) {
	for want, d := range map[string]LineDiff{
		"1 line removed, 1 line added":     {Removed: 1, Added: 1},
		"0 lines removed, 2 lines added":   {Removed: 0, Added: 2},
		"12 lines removed, 1 line added":   {Removed: 12, Added: 1},
		"1 line removed, 30 lines added":   {Removed: 1, Added: 30},
		"0 lines removed, 0 lines added":   {},
		"2 lines removed, 0 lines added":   {Removed: 2, Lines: []string{"-a", "-b"}},
		"12 lines removed, 30 lines added": {Removed: 12, Added: 30},
	} {
		if got := d.Summary(); got != want {
			t.Errorf("Summary(%d, %d) = %q, want %q", d.Removed, d.Added, got, want)
		}
	}
}

// lcsLen is the length of the longest common subsequence, worked out
// apart from the code under test.
func lcsLen(a, b []string) int {
	prev := make([]int, len(b)+1)
	for i := 1; i <= len(a); i++ {
		cur := make([]int, len(b)+1)
		for j := 1; j <= len(b); j++ {
			if a[i-1] == b[j-1] {
				cur[j] = prev[j-1] + 1
			} else {
				cur[j] = max(prev[j], cur[j-1])
			}
		}
		prev = cur
	}
	return prev[len(b)]
}

// With enough context to keep every line, the "-" and " " lines are have
// and the "+" and " " lines are want, and no more is removed or added
// than must be.
func TestUnifiedReconstructsBothSides(t *testing.T) {
	rng := rand.New(rand.NewSource(20261207))
	text := func() []string {
		lines := make([]string, rng.Intn(9))
		for i := range lines {
			lines[i] = string(rune('a' + rng.Intn(4)))
		}
		return lines
	}
	join := func(lines []string, final bool) []byte {
		s := strings.Join(lines, "\n")
		if final && len(lines) > 0 {
			s += "\n"
		}
		return []byte(s)
	}
	for n := range 500 {
		a, b := text(), text()
		// The same ending on both sides: a different one adds the marker line
		// (TestUnifiedFinalNewlineOnly).
		d := Unified(join(a, n%2 == 0), join(b, n%2 == 0), 100)
		if len(a) == 0 && len(b) == 0 {
			if len(d.Lines) != 0 {
				t.Fatalf("two empty texts: %q", d.Lines)
			}
			continue
		}
		var gotA, gotB []string
		removed, added := 0, 0
		for _, l := range d.Lines {
			if l == "@@" {
				t.Fatalf("%q -> %q: a hunk separator with context 100: %q", a, b, d.Lines)
			}
			switch l[0] {
			case ' ':
				gotA, gotB = append(gotA, l[1:]), append(gotB, l[1:])
			case '-':
				gotA = append(gotA, l[1:])
				removed++
			case '+':
				gotB = append(gotB, l[1:])
				added++
			default:
				t.Fatalf("%q -> %q: line %q starts with none of ' ', '-', '+'", a, b, l)
			}
		}
		if reflect.DeepEqual(a, b) {
			// Nothing differs, so nothing is kept.
			if len(d.Lines) != 0 || d.Removed != 0 || d.Added != 0 {
				t.Fatalf("%q twice: %+v", a, d)
			}
			continue
		}
		if !slicesEqual(gotA, a) || !slicesEqual(gotB, b) {
			t.Fatalf("%q -> %q: the diff %q gives back %q and %q", a, b, d.Lines, gotA, gotB)
		}
		if d.Removed != removed || d.Added != added {
			t.Fatalf("%q -> %q: Removed, Added = %d, %d; the lines say %d, %d", a, b, d.Removed, d.Added, removed, added)
		}
		common := lcsLen(a, b)
		if d.Removed != len(a)-common || d.Added != len(b)-common {
			t.Fatalf("%q -> %q: Removed, Added = %d, %d; the smallest diff has %d, %d", a, b, d.Removed, d.Added, len(a)-common, len(b)-common)
		}
	}
}

func slicesEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// Two texts that are not the same bytes are reported as differing (Diff
// compares CLAUDE.md byte for byte), so the line diff of them must show
// something.
func TestUnifiedFinalNewlineOnly(t *testing.T) {
	d := Unified([]byte("a\nb"), []byte("a\nb\n"), 3)
	if len(d.Lines) == 0 || d.Removed+d.Added == 0 {
		t.Errorf("texts that differ in their final newline give an empty diff: %+v", d)
	}
}
