package config

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// six is the built-in list of a profile and a config, for the files that
// start with stem ("settings" or "claude").
func six(config, profile, stem string) []string {
	return []string{
		"configs/" + config + "/" + stem + ".base.json",
		"configs/" + config + "/" + stem + ".host.json",
		"configs/" + config + "/" + stem + ".local.json",
		"profiles/" + profile + "/" + stem + ".base.json",
		"profiles/" + profile + "/" + stem + ".host.json",
		"profiles/" + profile + "/" + stem + ".local.json",
	}
}

func checkLists(t *testing.T, got, want Lists) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("lists:\n got %+v\nwant %+v", got, want)
	}
}

func TestListsDefault(t *testing.T) {
	f := mustLoad(t, map[string]string{LocalFile: `{"profiles": {"evampire": {"config": "wafer-space"}}, "configs": {"wafer-space": {}}}`})
	checkLists(t, f.ListsFor("evampire", ""), Lists{
		Config: "wafer-space",
		Settings: []string{
			"configs/wafer-space/settings.base.json",
			"configs/wafer-space/settings.host.json",
			"configs/wafer-space/settings.local.json",
			"profiles/evampire/settings.base.json",
			"profiles/evampire/settings.host.json",
			"profiles/evampire/settings.local.json",
		},
		Global:   six("wafer-space", "evampire", "claude"),
		ClaudeMD: "configs/wafer-space/CLAUDE.md",
	})
}

func TestListsNoConfigRecorded(t *testing.T) {
	f := mustLoad(t, nil)
	checkLists(t, f.ListsFor("x", ""), Lists{
		Settings: six("base", "x", "settings"),
		Global:   six("base", "x", "claude"),
		ClaudeMD: "configs/base/CLAUDE.md",
	})
	// With a config called base, its own keys apply too.
	f = mustLoad(t, map[string]string{LocalFile: `{"configs": {"base": {}}}`})
	if got := f.ListsFor("x", "").Config; got != DefaultConfigName {
		t.Errorf("Config = %q, want %q", got, DefaultConfigName)
	}
}

// The Remote Control profile has a config of its own without a record of it:
// it gets nothing of base's unless its entry says so.
func TestListsRemoteControl(t *testing.T) {
	own := Lists{
		Settings: six("rc", "rc", "settings"),
		Global:   six("rc", "rc", "claude"),
		ClaudeMD: "configs/rc/CLAUDE.md",
	}
	named := own
	named.Config = "rc"
	base := Lists{
		Config:   "base",
		Settings: six("base", "rc", "settings"),
		Global:   six("base", "rc", "claude"),
		ClaudeMD: "configs/base/CLAUDE.md",
	}
	for name, tc := range map[string]struct {
		config, given string
		want          Lists
	}{
		"nothing recorded":           {`{"configs": {"base": {}}}`, "", own},
		"an entry without a config":  {`{"configs": {"base": {}}, "profiles": {"rc": {"account": "a@example.com"}}}`, "", own},
		"a config called rc":         {`{"configs": {"base": {}, "rc": {}}}`, "", named},
		"base recorded":              {`{"configs": {"base": {}}, "profiles": {"rc": {"config": "base"}}}`, "", base},
		"base given":                 {`{"configs": {"base": {}}}`, "base", base},
		"default_config is not used": {`{"configs": {"base": {}}, "default_config": "base"}`, "", own},
	} {
		t.Run(name, func(t *testing.T) {
			checkLists(t, mustLoad(t, map[string]string{LocalFile: tc.config}).ListsFor("rc", tc.given), tc.want)
		})
	}
	// Another profile is as it was, a config called rc or not.
	f := mustLoad(t, map[string]string{LocalFile: `{"configs": {"rc": {}}}`})
	checkLists(t, f.ListsFor("rc2", ""), Lists{
		Settings: six("base", "rc2", "settings"),
		Global:   six("base", "rc2", "claude"),
		ClaudeMD: "configs/base/CLAUDE.md",
	})
}

func TestListsGivenConfigWins(t *testing.T) {
	f := mustLoad(t, map[string]string{LocalFile: `{"profiles": {"p": {"config": "a"}}, "configs": {"a": {}, "b": {}}}`})
	checkLists(t, f.ListsFor("p", "b"), Lists{
		Config:   "b",
		Settings: six("b", "p", "settings"),
		Global:   six("b", "p", "claude"),
		ClaudeMD: "configs/b/CLAUDE.md",
	})
}

// A config is named in its files' paths as the file spells it.
func TestListsConfigSpelling(t *testing.T) {
	f := mustLoad(t, map[string]string{LocalFile: `{"profiles": {"p": {"config": "work-example-com"}},
		"configs": {"work@example.com": {}}}`})
	checkLists(t, f.ListsFor("p", ""), Lists{
		Config:   "work@example.com",
		Settings: six("work@example.com", "p", "settings"),
		Global:   six("work@example.com", "p", "claude"),
		ClaudeMD: "configs/work@example.com/CLAUDE.md",
	})
}

// Both spellings of a profile's name give the same lists: its directory in
// the built-in paths is named as the one directory there is for it, else
// as its entry in profiles is, else as asked. What is on disk comes first:
// a file there is never skipped for how the configuration spells the name.
func TestListsSpellings(t *testing.T) {
	const address, dashed = "me@example.org", "me-example-org"
	for name, tc := range map[string]struct {
		entry string            // the key in profiles, "" for no entry
		dirs  []string          // the directories under profiles/
		want  map[string]string // asked for -> the directory in the paths
	}{
		"an entry by address":      {address, nil, map[string]string{address: address, dashed: address}},
		"an entry dashed":          {dashed, nil, map[string]string{address: dashed, dashed: dashed}},
		"the dir over an entry":    {address, []string{dashed}, map[string]string{address: dashed, dashed: dashed}},
		"and the other way round":  {dashed, []string{address}, map[string]string{address: address, dashed: address}},
		"both dirs, an entry":      {address, []string{address, dashed}, map[string]string{address: address, dashed: address}},
		"both dirs, dashed entry":  {dashed, []string{address, dashed}, map[string]string{address: dashed, dashed: dashed}},
		"only the address's dir":   {"", []string{address}, map[string]string{address: address, dashed: address}},
		"only the dashed dir":      {"", []string{dashed}, map[string]string{address: dashed, dashed: dashed}},
		"both dirs":                {"", []string{address, dashed}, map[string]string{address: address, dashed: dashed}},
		"neither":                  {"", nil, map[string]string{address: address, dashed: dashed}},
		"another profile's dir":    {"", []string{"work"}, map[string]string{address: address, dashed: dashed}},
		"two addresses' dirs":      {"", []string{"a@b.c", "a.b@c"}, map[string]string{"a-b-c": "a-b-c", "a@b.c": "a@b.c"}},
		"an entry of another name": {"work", []string{address}, map[string]string{dashed: address}},
	} {
		t.Run(name, func(t *testing.T) {
			body := `{}`
			if tc.entry != "" {
				body = `{"profiles": {"` + tc.entry + `": {}}}`
			}
			path, home := configFiles(t, map[string]string{LocalFile: body})
			for _, dir := range tc.dirs {
				if err := os.MkdirAll(filepath.Join(filepath.Dir(path), "profiles", dir), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			f, err := Load(path, home)
			if err != nil {
				t.Fatal(err)
			}
			for asked, dir := range tc.want {
				checkLists(t, f.ListsFor(asked, ""), Lists{
					Settings: six("base", dir, "settings"),
					Global:   six("base", dir, "claude"),
					ClaudeMD: "configs/base/CLAUDE.md",
				})
			}
		})
	}
}

// A profile's directory may be a link to one; a file of its name is none.
func TestListsSpellingsOfWhatIsNotAPlainDirectory(t *testing.T) {
	path, home := configFiles(t, map[string]string{LocalFile: `{}`})
	profiles := filepath.Join(filepath.Dir(path), "profiles")
	if err := os.MkdirAll(profiles, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(profiles, "a@example.org")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(profiles, "b@example.org"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	f, err := Load(path, home)
	if err != nil {
		t.Fatal(err)
	}
	for asked, dir := range map[string]string{"a-example-org": "a@example.org", "b-example-org": "b-example-org"} {
		if got := f.ListsFor(asked, "").Settings; !slices.Equal(got[3:], six("base", dir, "settings")[3:]) {
			t.Errorf("%s: %q", asked, got[3:])
		}
	}
}

func TestListsOwnListReplacesWhole(t *testing.T) {
	f := mustLoad(t, map[string]string{LocalFile: `{"profiles": {"p": {"config": "a", "settings_files": ["shared/x.json"]}}, "configs": {"a": {}}}`})
	checkLists(t, f.ListsFor("p", ""), Lists{
		Config:   "a",
		Settings: []string{"shared/x.json"},
		Global:   six("a", "p", "claude"),
		ClaudeMD: "configs/a/CLAUDE.md",
	})
	// The list is the caller's own.
	f.ListsFor("p", "").Settings[0] = "changed"
	if got := f.ListsFor("p", "").Settings[0]; got != "shared/x.json" {
		t.Errorf("after a change to what ListsFor gave: %q", got)
	}
	// An empty list is a list: nothing is loaded. null is as no key.
	f = mustLoad(t, map[string]string{LocalFile: `{"profiles": {"p": {"settings_files": [], "global_files": null}}}`})
	if l := f.ListsFor("p", ""); len(l.Settings) != 0 || !slices.Equal(l.Global, six("base", "p", "claude")) {
		t.Errorf("empty and null: %+v", l)
	}
}

// A later file's list replaces an earlier one's: the order matters, so
// they are not put together.
func TestListsOfALaterFileReplace(t *testing.T) {
	f := mustLoad(t, map[string]string{
		BaseFile:  `{"default_config": "a", "configs": {"a": {}, "b": {}}, "profiles": {"p": {"settings_files": ["1", "2"], "global_files": ["3"], "claude_md": "4"}}}`,
		LocalFile: `{"default_config": "b", "profiles": {"p": {"settings_files": ["5"], "global_files": ["6"], "claude_md": ""}}}`,
	})
	checkLists(t, f.ListsFor("p", ""), Lists{Settings: []string{"5"}, Global: []string{"6"}})
	if f.DefaultConfig != "b" {
		t.Errorf("default_config = %q", f.DefaultConfig)
	}
}

func TestListsClean(t *testing.T) {
	f := mustLoad(t, map[string]string{LocalFile: `{"profiles": {"p": {"config": "clean"}}}`})
	checkLists(t, f.ListsFor("p", ""), Lists{Config: ConfigClean})
	checkLists(t, f.ListsFor("other", "clean"), Lists{Config: ConfigClean})
	// A list on the profile's entry replaces the default whole: clean only
	// makes the built-in default empty.
	f = mustLoad(t, map[string]string{LocalFile: `{"profiles": {"p": {"config": "clean",
		"settings_files": ["s.json"], "global_files": ["g.json"], "claude_md": "c.md"}}}`})
	checkLists(t, f.ListsFor("p", ""), Lists{Config: ConfigClean, Settings: []string{"s.json"}, Global: []string{"g.json"}, ClaudeMD: "c.md"})
}

func TestListsClaudeMD(t *testing.T) {
	path, home := configFiles(t, map[string]string{LocalFile: `{"profiles": {
		"none": {"claude_md": ""}, "tilde": {"claude_md": "~/x.md"}, "rel": {"claude_md": "shared/x.md"}}}`})
	f, err := Load(path, home)
	if err != nil {
		t.Fatal(err)
	}
	for profile, want := range map[string]string{"none": "", "tilde": filepath.Join(home, "x.md"), "rel": "shared/x.md", "unset": "configs/base/CLAUDE.md"} {
		if got := f.ListsFor(profile, "").ClaudeMD; got != want {
			t.Errorf("ClaudeMD of %s = %q, want %q", profile, got, want)
		}
	}
}

// A new profile starts from the config with its name, then the config
// with its account's address (issue #68), then default_config.
func TestStartingConfig(t *testing.T) {
	f := mustLoad(t, map[string]string{LocalFile: `{"default_config": "base",
		"configs": {"base": {}, "work": {}, "me@example.org": {}, "work@example.com": {}}}`})
	for _, c := range []struct{ name, account, want string }{
		{"work", "", "work"},
		{"work", "me@example.org", "work"},           // the profile's own comes first
		{"side", "me@example.org", "me@example.org"}, // then the account's
		{"side", "work@example.com", "work@example.com"},
		{"side", "", "base"},
		{"side", "other@example.com", "base"}, // an account with no config
		{"side", "Me@Example.org", "base"},    // named exactly, as profiles are
		{"clean", "me@example.org", "clean"},  // the built-in one has the name
		{"default", "", "base"},               // no config has that name
		{"me@example.org", "me@example.org", "me@example.org"},
	} {
		if got := f.StartingConfig(c.name, c.account); got != c.want {
			t.Errorf("StartingConfig(%q, %q) = %q, want %q", c.name, c.account, got, c.want)
		}
	}
	// default_config may be clean, and is given as the file spells the config.
	for set, want := range map[string]string{"clean": "clean", "me-example-org": "me@example.org"} {
		f := mustLoad(t, map[string]string{LocalFile: `{"default_config": "` + set + `", "configs": {"me@example.org": {}}}`})
		if got := f.StartingConfig("side", ""); got != want {
			t.Errorf("default_config %q: StartingConfig = %q, want %q", set, got, want)
		}
	}
	// With no configuration at all there is none either.
	if got := (&File{}).StartingConfig("x", "me@example.org"); got != "" {
		t.Errorf("an empty configuration: %q", got)
	}
	// None of them: no config can be chosen.
	f = mustLoad(t, map[string]string{LocalFile: `{"configs": {"base": {}}}`})
	if got := f.StartingConfig("x", "me@example.org"); got != "" {
		t.Errorf("no default_config: %q", got)
	}
}

func TestValidateLists(t *testing.T) {
	const desktop = "profiles.default: ~/.claude is Claude Desktop's and is not managed"
	for name, tc := range map[string]struct{ body, want string }{
		"an empty entry":               {`{"profiles": {"p": {"settings_files": [""]}}}`, `profiles.p.settings_files: "" is not a path`},
		"a newline in an entry":        {`{"profiles": {"p": {"global_files": ["a\nb"]}}}`, `profiles.p.global_files: "a\nb" is not a path`},
		"a list not a list":            {`{"profiles": {"p": {"settings_files": "a"}}}`, "cannot unmarshal"},
		"claude_md not a string":       {`{"profiles": {"p": {"claude_md": ["a"]}}}`, "cannot unmarshal"},
		"default's config":             {`{"profiles": {"default": {"config": "clean"}}}`, desktop},
		"default's settings_files":     {`{"profiles": {"default": {"settings_files": ["a"]}}}`, desktop},
		"default's empty global_files": {`{"profiles": {"default": {"global_files": []}}}`, desktop},
		"default's claude_md":          {`{"profiles": {"default": {"claude_md": ""}}}`, desktop},
		"default_config unknown":       {`{"default_config": "nope", "configs": {"a": {}}}`, `default_config: no config named "nope" (configs: clean, a)`},
		"default_config default":       {`{"default_config": "default"}`, `default_config: no config named "default"`},
		"a profile's config default":   {`{"profiles": {"p": {"config": "default"}}}`, `profiles.p.config: no config named "default" (configs: clean)`},
		"a config named default":       {`{"configs": {"default": {}}}`, `configs: "default" names ~/.claude and cannot be a config`},
		"a config's from":              {`{"configs": {"a": {"from": "clean"}}}`, `unknown field "from"`},
		"a config's settings":          {`{"configs": {"a": {"settings": {}}}}`, `unknown field "settings"`},
		"a config's claude_md":         {`{"configs": {"a": {"claude_md": "~/x.md"}}}`, `unknown field "claude_md"`},
		"a config's settings_files":    {`{"configs": {"a": {"settings_files": []}}}`, `unknown field "settings_files"`},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Load(writeConfig(t, tc.body), "/home/u")
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want it to contain %q", err, tc.want)
			}
		})
	}
}

// A profile with a directory under profiles/ in each spelling of its name
// has no lists to check: nothing can tell which directory is meant, with an
// entry or without, in whichever spelling it is asked for. ListsFor still
// answers, for the callers that want the config's name alone.
func TestCheckedListsTwoSpellingsOfADirectory(t *testing.T) {
	const address, dashed = "u@example.com", "u-example-com"
	for name, tc := range map[string]struct {
		body string
		dirs []string
		bad  bool
	}{
		"both dirs":                     {`{}`, []string{address, dashed}, true},
		"both dirs, an entry":           {`{"profiles": {"u@example.com": {}}}`, []string{address, dashed}, true},
		"both dirs, one list written":   {`{"profiles": {"u@example.com": {"settings_files": []}}}`, []string{address, dashed}, true},
		"both dirs, both lists written": {`{"profiles": {"u@example.com": {"settings_files": [], "global_files": ["x.json"]}}}`, []string{address, dashed}, false},
		"both dirs, the config clean":   {`{"profiles": {"u@example.com": {"config": "clean"}}}`, []string{address, dashed}, false},
		"one dir":                       {`{}`, []string{dashed}, false},
		"another address's dir":         {`{}`, []string{address, "u.example@com"}, false},
		"neither":                       {`{}`, nil, false},
	} {
		t.Run(name, func(t *testing.T) {
			path, home := configFiles(t, map[string]string{LocalFile: tc.body})
			for _, dir := range tc.dirs {
				if err := os.MkdirAll(filepath.Join(filepath.Dir(path), "profiles", dir), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			f, err := Load(path, home)
			if err != nil {
				t.Fatal(err)
			}
			for _, asked := range []string{address, dashed} {
				l, err := f.CheckedListsFor(asked, "")
				if !tc.bad {
					if err != nil {
						t.Errorf("CheckedListsFor(%s): %v", asked, err)
					}
					checkLists(t, l, f.ListsFor(asked, ""))
					continue
				}
				const want = "profiles/u-example-com and profiles/u@example.com are the same profile's files under the two spellings of its name: remove or merge one"
				if err == nil || err.Error() != want {
					t.Errorf("CheckedListsFor(%s): err = %v, want %s", asked, err, want)
				}
			}
		})
	}
}
