package configs

import (
	"fmt"
	"strings"
)

// maxDiffCells bounds the table the line diff fills: beyond it (two texts
// of several thousand lines each) only the counts are given.
const maxDiffCells = 4 << 20

// LineDiff is the difference between two texts, line by line.
type LineDiff struct {
	// Lines is the unified diff: "-" lines are have's, "+" lines are
	// want's, " " lines are context, and "@@" lines separate the hunks.
	// Nil when the texts were too long to compare line by line.
	Lines []string
	// Removed and Added count the lines only have and only want hold.
	Removed, Added int
}

// Summary is the counts, for where the diff itself is too long to show.
func (d LineDiff) Summary() string {
	return fmt.Sprintf("%s removed, %s added", plural(d.Removed, "line"), plural(d.Added, "line"))
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}

// NoFinalNewline is the line that stands, in a diff, for a text's last
// line not ending in a newline. It is there only when one text ends in a
// newline and the other does not: they are different files, and the diff
// must show it.
const NoFinalNewline = `\ no newline at the end`

func splitLines(b []byte) []string {
	if len(b) == 0 {
		return nil
	}
	return strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
}

func unended(b []byte) bool { return len(b) > 0 && b[len(b)-1] != '\n' }

// Unified compares have with want and gives the lines that differ with
// context lines of unchanged text around them.
func Unified(have, want []byte, context int) LineDiff {
	a, b := splitLines(have), splitLines(want)
	if len(have) > 0 && len(want) > 0 && unended(have) != unended(want) {
		if unended(have) {
			a = append(a, NoFinalNewline)
		} else {
			b = append(b, NoFinalNewline)
		}
	}
	// What both start and end with needs no table.
	pre := 0
	for pre < len(a) && pre < len(b) && a[pre] == b[pre] {
		pre++
	}
	suf := 0
	for suf < len(a)-pre && suf < len(b)-pre && a[len(a)-1-suf] == b[len(b)-1-suf] {
		suf++
	}
	ma, mb := a[pre:len(a)-suf], b[pre:len(b)-suf]
	if len(ma)*len(mb) > maxDiffCells {
		return LineDiff{Removed: len(ma), Added: len(mb)}
	}
	// lcs[i][j] is the length of the longest common subsequence of ma[i:]
	// and mb[j:].
	lcs := make([][]int, len(ma)+1)
	for i := range lcs {
		lcs[i] = make([]int, len(mb)+1)
	}
	for i := len(ma) - 1; i >= 0; i-- {
		for j := len(mb) - 1; j >= 0; j-- {
			if ma[i] == mb[j] {
				lcs[i][j] = lcs[i+1][j+1] + 1
			} else {
				lcs[i][j] = max(lcs[i+1][j], lcs[i][j+1])
			}
		}
	}
	type op struct {
		kind byte // ' ', '-' or '+'
		text string
	}
	var ops []op
	for _, l := range a[:pre] {
		ops = append(ops, op{' ', l})
	}
	var d LineDiff
	for i, j := 0, 0; i < len(ma) || j < len(mb); {
		switch {
		case i < len(ma) && j < len(mb) && ma[i] == mb[j]:
			ops = append(ops, op{' ', ma[i]})
			i, j = i+1, j+1
		case j >= len(mb) || (i < len(ma) && lcs[i+1][j] >= lcs[i][j+1]):
			ops = append(ops, op{'-', ma[i]})
			d.Removed++
			i++
		default:
			ops = append(ops, op{'+', mb[j]})
			d.Added++
			j++
		}
	}
	for _, l := range a[len(a)-suf:] {
		ops = append(ops, op{' ', l})
	}
	// Keep each changed line and the context around it.
	keep := make([]bool, len(ops))
	for i, o := range ops {
		if o.kind == ' ' {
			continue
		}
		for k := max(0, i-context); k <= min(len(ops)-1, i+context); k++ {
			keep[k] = true
		}
	}
	d.Lines = []string{}
	last := -1
	for i, o := range ops {
		if !keep[i] {
			continue
		}
		if last >= 0 && i != last+1 {
			d.Lines = append(d.Lines, "@@")
		}
		d.Lines = append(d.Lines, string(o.kind)+o.text)
		last = i
	}
	return d
}
