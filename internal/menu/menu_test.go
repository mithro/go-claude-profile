package menu

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/mithro/go-claude-profile/internal/config"
	"github.com/mithro/go-claude-profile/internal/profile"
)

func fixture() ([]profile.Profile, *config.File) {
	ps := []profile.Profile{
		{Name: "default", Dir: "/h/.claude", Default: true, Account: "me@example.com"},
		{Name: "fresh", Dir: "/h/.claude-fresh"},
		{Name: "west-corp", Dir: "/h/.claude-west-corp", Account: "c@example.com", Expected: "w@example.com"},
	}
	cfg := &config.File{
		Accounts: []config.Account{{Email: "w@example.com"}, {Email: "ME@example.com"}},
		Configs: map[string]config.Config{
			"claude-ac":             {Profile: "west-corp"},
			"claude-ac-coordinator": {Profile: "west-corp"},
			"claude-gone":           {Profile: "missing"},
		},
	}
	return ps, cfg
}

func TestBuild(t *testing.T) {
	groups := Build(fixture())
	var headings []string
	var keys []string
	for _, g := range groups {
		headings = append(headings, g.Heading)
		for _, e := range g.Entries {
			keys = append(keys, e.Item.Key())
		}
	}
	wantHeadings := []string{"c@example.com", "me@example.com", "w@example.com  (no profile yet)", "not logged in"}
	if !reflect.DeepEqual(headings, wantHeadings) {
		t.Errorf("headings = %q, want %q", headings, wantHeadings)
	}
	wantKeys := []string{
		"profile:west-corp", "config:claude-ac", "config:claude-ac-coordinator", "new:c@example.com",
		"profile:default", "new:me@example.com",
		"new:w@example.com",
		"profile:fresh", "new:",
	}
	if !reflect.DeepEqual(keys, wantKeys) {
		t.Errorf("keys:\n got %q\nwant %q", keys, wantKeys)
	}
	if label := groups[0].Entries[0].Label; !strings.Contains(label, "!! expected w@example.com") {
		t.Errorf("mismatch label = %q", label)
	}
}

func TestChoose(t *testing.T) {
	groups := Build(fixture())
	cases := []struct {
		input, def string
		want       string // item key, or "cancel"
	}{
		{"2\n", "", "config:claude-ac"},
		// The default profile is reserved and has no number: 5 is the entry
		// after it, 7 is fresh, 8 the last.
		{"\n", "profile:fresh", "profile:fresh"},
		{"x\n0\n99\n7\n", "", "profile:fresh"},
		{"5\n", "", "new:me@example.com"},
		{"9\n8\n", "", "new:"},
		{"q\n", "", "cancel"},
		{"", "", "cancel"},
		{"", "profile:fresh", "cancel"}, // EOF must not pick the default
		// A remembered choice that is reserved now is not what Enter chooses.
		{"\n", "profile:default", "cancel"},
		{"\n", "", "cancel"},
	}
	for _, tc := range cases {
		var out bytes.Buffer
		item, err := Choose(groups, bufio.NewReader(strings.NewReader(tc.input)), &out, "Session x exists in several profiles.", tc.def)
		got := item.Key()
		if errors.Is(err, ErrCancelled) {
			got = "cancel"
		} else if err != nil {
			t.Fatalf("input %q: %v", tc.input, err)
		}
		if got != tc.want {
			t.Errorf("input %q def %q: got %s, want %s\n%s", tc.input, tc.def, got, tc.want, out.String())
		}
		if !strings.HasPrefix(out.String(), "Session x exists in several profiles.\n") {
			t.Errorf("note not printed first: %q", out.String())
		}
	}
}

func TestChooseShowsDefault(t *testing.T) {
	var out bytes.Buffer
	Choose(Build(fixture()), bufio.NewReader(strings.NewReader("q\n")), &out, "", "profile:fresh")
	if !strings.Contains(out.String(), "  7) fresh") || !strings.Contains(out.String(), "Choose 1-8 [7], q to quit: ") {
		t.Errorf("menu = %q", out.String())
	}
}

// The profile reserved for Claude Desktop, and a config that names it, are
// printed without a number, and no number or default chooses them.
func TestChooseReserved(t *testing.T) {
	ps, cfg := fixture()
	cfg.Configs["claude-desktop"] = config.Config{Profile: "default"}
	groups := Build(ps, cfg)
	var reserved []string
	for _, g := range groups {
		for _, e := range g.Entries {
			if e.Reserved {
				reserved = append(reserved, e.Item.Key())
			}
		}
	}
	if want := []string{"profile:default", "config:claude-desktop"}; !reflect.DeepEqual(reserved, want) {
		t.Fatalf("reserved entries = %q, want %q", reserved, want)
	}
	var out bytes.Buffer
	if _, err := Choose(groups, bufio.NewReader(strings.NewReader("q\n")), &out, "", "profile:default"); !errors.Is(err, ErrCancelled) {
		t.Fatalf("err = %v", err)
	}
	want := `c@example.com
    1) west-corp        /h/.claude-west-corp  !! expected w@example.com
    2)   claude-ac  (config)
    3)   claude-ac-coordinator  (config)
    4) + new profile for c@example.com
me@example.com
       default          /h/.claude  (reserved for Claude Desktop)
         claude-desktop  (config)
    5) + new profile for me@example.com
w@example.com  (no profile yet)
    6) + new profile for w@example.com
not logged in
    7) fresh            /h/.claude-fresh
    8) + new profile
Choose 1-8, q to quit: `
	if out.String() != want {
		t.Errorf("menu:\n got %q\nwant %q", out.String(), want)
	}
	// Every number chooses something that is not reserved.
	for n := 1; n <= 8; n++ {
		item, err := Choose(groups, bufio.NewReader(strings.NewReader(fmt.Sprintf("%d\n", n))), &bytes.Buffer{}, "", "")
		if err != nil {
			t.Fatalf("%d: %v", n, err)
		}
		if item.Profile == "default" || item.Config == "claude-desktop" {
			t.Errorf("%d chose the reserved %s", n, item.Key())
		}
	}
	for _, def := range []string{"profile:default", "config:claude-desktop"} {
		out.Reset()
		item, err := Choose(groups, bufio.NewReader(strings.NewReader("\n")), &out, "", def)
		if !errors.Is(err, ErrCancelled) {
			t.Errorf("Enter with the remembered %s chose %s (%v)", def, item.Key(), err)
		}
		if strings.Contains(out.String(), "[") {
			t.Errorf("a default is offered for %s:\n%s", def, out.String())
		}
	}
}

func TestPrompt(t *testing.T) {
	var out bytes.Buffer
	got, err := Prompt(bufio.NewReader(strings.NewReader("  newname \n")), &out, "Name: ")
	if err != nil || got != "newname" || out.String() != "Name: " {
		t.Errorf("Prompt = %q, %v (printed %q)", got, err, out.String())
	}
	if _, err := Prompt(bufio.NewReader(strings.NewReader("\n")), &out, "Name: "); !errors.Is(err, ErrCancelled) {
		t.Errorf("empty answer: err = %v", err)
	}
}

func TestLast(t *testing.T) {
	home := t.TempDir()
	path := StatePath(map[string]string{}, home)
	if path != filepath.Join(home, ".local", "state", "claude-profile", "last.json") {
		t.Errorf("StatePath = %q", path)
	}
	if got := LoadLast(path); got != "" {
		t.Errorf("LoadLast before save = %q", got)
	}
	if err := SaveLast(path, "config:claude-ac"); err != nil {
		t.Fatal(err)
	}
	if got := LoadLast(path); got != "config:claude-ac" {
		t.Errorf("LoadLast = %q", got)
	}
	if got := StatePath(map[string]string{"XDG_STATE_HOME": "/s"}, home); got != "/s/claude-profile/last.json" {
		t.Errorf("StatePath(XDG) = %q", got)
	}
}
