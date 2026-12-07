package menu

import (
	"bufio"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// OnlyProfiles keeps the profile entries of groups: no configs, no "+ new
// profile", not the profile named skip, and no group left empty. suffix, if
// not nil, is appended to each label. A reserved profile is left out
// unless reserved is true, and then it can be chosen: a session may be
// taken out of it, and nothing else.
func OnlyProfiles(groups []Group, skip string, reserved bool, suffix func(profile string) string) []Group {
	var out []Group
	for _, g := range groups {
		kept := Group{Heading: g.Heading}
		for _, e := range g.Entries {
			if e.Item.Kind != KindProfile || e.Item.Profile == skip || (e.Reserved && !reserved) {
				continue
			}
			e.Reserved = false
			if suffix != nil {
				e.Label += suffix(e.Item.Profile)
			}
			kept.Entries = append(kept.Entries, e)
		}
		if len(kept.Entries) > 0 {
			out = append(out, kept)
		}
	}
	return out
}

// List is a long list to choose one row from. It is shown a page at a time,
// and typing text narrows it to the rows whose label contains the text.
type List struct {
	Heading  string
	Count    int
	Label    func(i int) string // row i's line
	Disabled func(i int) string // why row i cannot be chosen, "" if it can; may be nil
	PageSize int                // 20 if zero
}

// Choose prints the list to w and reads a choice from br: a row's number,
// Enter for the next page, text (or /text) to filter, / to clear the filter,
// q to quit. It returns the chosen row's index.
func (l List) Choose(br *bufio.Reader, w io.Writer) (int, error) {
	page := l.PageSize
	if page <= 0 {
		page = 20
	}
	all := make([]int, l.Count)
	for i := range all {
		all[i] = i
	}
	rows, filter, shown := all, "", 0
	for {
		if shown == 0 {
			if filter != "" {
				fmt.Fprintf(w, "%s matching %q (%d)\n", l.Heading, filter, len(rows))
			} else {
				fmt.Fprintf(w, "%s (%d)\n", l.Heading, len(rows))
			}
		}
		for end := min(shown+page, len(rows)); shown < end; shown++ {
			fmt.Fprintf(w, "  %3d) %s\n", shown+1, l.Label(rows[shown]))
		}
	prompt:
		parts := []string{"Number"}
		if shown < len(rows) {
			parts = append(parts, "Enter for more")
		}
		parts = append(parts, "text to filter")
		if filter != "" {
			parts = append(parts, "/ to clear")
		}
		fmt.Fprintf(w, "%s, q to quit: ", strings.Join(parts, ", "))
		line, err := br.ReadString('\n')
		ans := strings.TrimSpace(line)
		if err != nil && ans == "" {
			return 0, ErrCancelled
		}
		switch {
		case ans == "q":
			return 0, ErrCancelled
		case ans == "":
			if shown < len(rows) {
				continue
			}
			fmt.Fprintf(w, "That is all %d.\n", len(rows))
			goto prompt
		}
		if n, convErr := strconv.Atoi(ans); convErr == nil {
			if n < 1 || n > shown {
				fmt.Fprintf(w, "%q is not a choice.\n", ans)
				goto prompt
			}
			if l.Disabled != nil {
				if why := l.Disabled(rows[n-1]); why != "" {
					fmt.Fprintln(w, why)
					goto prompt
				}
			}
			return rows[n-1], nil
		}
		text := strings.TrimPrefix(ans, "/")
		matching := all
		if text != "" {
			matching = nil
			for _, i := range all {
				if strings.Contains(strings.ToLower(l.Label(i)), strings.ToLower(text)) {
					matching = append(matching, i)
				}
			}
			if len(matching) == 0 {
				fmt.Fprintf(w, "Nothing matches %q.\n", text)
				goto prompt
			}
		}
		rows, filter, shown = matching, text, 0
	}
}
