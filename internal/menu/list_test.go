package menu

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func TestOnlyProfiles(t *testing.T) {
	groups := OnlyProfiles(Build(fixture()), "default", func(name string) string { return "  [" + name + "]" })
	var got []string
	for _, g := range groups {
		got = append(got, g.Heading)
		for _, e := range g.Entries {
			got = append(got, e.Item.Key()+" "+e.Label)
		}
	}
	// No configs, no "+ new profile", no account left without a profile, and
	// not the skipped profile.
	want := []string{
		"c@example.com", "profile:west-corp west-corp        /h/.claude-west-corp  !! expected w@example.com  [west-corp]",
		"not logged in", "profile:fresh fresh            /h/.claude-fresh  [fresh]",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("OnlyProfiles:\n got %q\nwant %q", got, want)
	}
}

// fruit is a list of 7 rows, "row 1 apple" …, of which row 3 cannot be chosen.
func fruit() List {
	names := []string{"apple", "banana", "cherry", "date", "elderberry", "fig", "Grape 2026"}
	return List{
		Heading:  "Fruit",
		Count:    len(names),
		PageSize: 3,
		Label:    func(i int) string { return fmt.Sprintf("row %d %s", i+1, names[i]) },
		Disabled: func(i int) string {
			if i == 2 {
				return "cherry is being eaten"
			}
			return ""
		},
	}
}

func TestListChoose(t *testing.T) {
	cases := []struct {
		name, input string
		want        int // row index, or -1 for cancelled
		shows       []string
		lacks       []string
	}{
		{"from the first page", "2\n", 1, []string{"Fruit (7)", "  1) row 1 apple", "  3) row 3 cherry", "Number, Enter for more, text to filter, q to quit: "}, []string{"row 4"}},
		{"Enter shows more", "\n5\n", 4, []string{"  4) row 4 date", "  6) row 6 fig"}, []string{"row 7"}},
		{"an earlier page's number still works", "\n\n1\n", 0, []string{"  7) row 7 Grape 2026", "Number, text to filter, q to quit: "}, nil},
		{"a number not shown yet", "5\n2\n", 1, []string{`"5" is not a choice.`}, nil},
		{"Enter with nothing more", "\n\n\n4\n", 3, []string{"That is all 7."}, nil},
		{"a row that cannot be chosen", "3\n1\n", 0, []string{"cherry is being eaten"}, nil},
		{"filter, any case", "GRAPE\n1\n", 6, []string{`Fruit matching "GRAPE" (1)`, "  1) row 7 Grape 2026", "/ to clear"}, nil},
		{"filter numbers after it", "an\n1\n", 1, []string{`Fruit matching "an" (1)`, "  1) row 2 banana"}, nil},
		{"filter for a number", "/2026\n1\n", 6, []string{`Fruit matching "2026" (1)`}, nil},
		{"clear the filter", "fig\n/\n2\n", 1, []string{`Fruit matching "fig" (1)`, "  1) row 6 fig", "  1) row 1 apple"}, nil},
		{"nothing matches", "kiwi\n2\n", 1, []string{`Nothing matches "kiwi".`}, nil},
		{"quit", "q\n", -1, nil, nil},
		{"end of input", "", -1, nil, nil},
		{"end of input after a page", "\n", -1, nil, nil},
	}
	for _, tc := range cases {
		var out bytes.Buffer
		got, err := fruit().Choose(bufio.NewReader(strings.NewReader(tc.input)), &out)
		if errors.Is(err, ErrCancelled) {
			got = -1
		} else if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if got != tc.want {
			t.Errorf("%s: chose %d, want %d\n%s", tc.name, got, tc.want, out.String())
		}
		for _, s := range tc.shows {
			if !strings.Contains(out.String(), s) {
				t.Errorf("%s: output lacks %q:\n%s", tc.name, s, out.String())
			}
		}
		for _, s := range tc.lacks {
			if strings.Contains(out.String(), s) {
				t.Errorf("%s: output has %q:\n%s", tc.name, s, out.String())
			}
		}
	}
}

func TestListChooseEmpty(t *testing.T) {
	var out bytes.Buffer
	l := List{Heading: "Fruit", Label: func(int) string { return "" }}
	if _, err := l.Choose(bufio.NewReader(strings.NewReader("1\n")), &out); !errors.Is(err, ErrCancelled) {
		t.Errorf("err = %v", err)
	}
}
