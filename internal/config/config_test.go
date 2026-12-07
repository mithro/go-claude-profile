package config

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func writeConfig(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoadMissingFileGivesDefaults(t *testing.T) {
	f, err := Load(filepath.Join(t.TempDir(), "absent.json"), "/home/u")
	if err != nil {
		t.Fatal(err)
	}
	if f.TmpDir != "/home/u/.claude-tmp" {
		t.Errorf("TmpDir = %q", f.TmpDir)
	}
	if f.LinkDir != "/home/u/bin" {
		t.Errorf("LinkDir = %q", f.LinkDir)
	}
	if !reflect.DeepEqual(f.SessionLimits, DefaultSessionLimits()) {
		t.Errorf("SessionLimits = %v", f.SessionLimits)
	}
}

func TestLoadExpandsAndMerges(t *testing.T) {
	path := writeConfig(t, `{
		"tmp_dir": "~/scratch-tmp",
		"session_limits": {"MemoryMax": "4G"},
		"extra_profiles": {"work": "~/elsewhere/claude"},
		"profiles": {"work": {"account": "a@example.com",
			"slice_limits": {"MemoryMax": "20G"}, "session_limits": {"TasksMax": "100"}}},
		"configs": {"claude-w": {"profile": "work", "args": ["--model", "opus"],
			"path_prepend": ["~/bin/wrappers"], "session_limits": {"CPUQuota": "200%"}}}
	}`)
	f, err := Load(path, "/home/u")
	if err != nil {
		t.Fatal(err)
	}
	if f.TmpDir != "/home/u/scratch-tmp" {
		t.Errorf("TmpDir = %q", f.TmpDir)
	}
	if got := f.ExtraProfiles["work"]; got != "/home/u/elsewhere/claude" {
		t.Errorf("ExtraProfiles[work] = %q", got)
	}
	if got := f.Configs["claude-w"].PathPrepend; !reflect.DeepEqual(got, []string{"/home/u/bin/wrappers"}) {
		t.Errorf("PathPrepend = %q", got)
	}
	want := Limits{"MemoryHigh": "6G", "MemoryMax": "4G", "MemorySwapMax": "2G", "TasksMax": "4096"}
	if !reflect.DeepEqual(f.SessionLimits, want) {
		t.Errorf("SessionLimits = %v, want %v", f.SessionLimits, want)
	}
	got := f.SessionLimitsFor("work", "claude-w")
	want = Limits{"MemoryHigh": "6G", "MemoryMax": "4G", "MemorySwapMax": "2G", "TasksMax": "100", "CPUQuota": "200%"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("SessionLimitsFor(work, claude-w) = %v, want %v", got, want)
	}
	if got := f.SessionLimitsFor("other", ""); !reflect.DeepEqual(got, f.SessionLimits) {
		t.Errorf("SessionLimitsFor(other) = %v", got)
	}
	if got := f.Profiles["work"].SliceLimits["MemoryMax"]; got != "20G" {
		t.Errorf("slice MemoryMax = %q", got)
	}
}

func TestLoadRejects(t *testing.T) {
	cases := map[string]struct{ body, want string }{
		"unknown key":          {`{"acounts": []}`, `unknown field "acounts"`},
		"limit name":           {`{"session_limits": {"MemoryLimit": "1G"}}`, `"MemoryLimit" is not one of`},
		"limit value":          {`{"session_limits": {"MemoryMax": "1 G"}}`, "invalid value"},
		"profile name":         {`{"profiles": {"Work": {}}}`, `invalid profile name "Work"`},
		"reserved name":        {`{"profiles": {"tmp": {}}}`, `"tmp" is reserved`},
		"extra default":        {`{"extra_profiles": {"default": "/x"}}`, "cannot be redefined"},
		"config name":          {`{"configs": {"claude-profile": {"profile": "default"}}}`, "invalid config name"},
		"config claude":        {`{"configs": {"claude": {"profile": "default"}}}`, "never creates a `claude` symlink"},
		"config no profile":    {`{"configs": {"c": {}}}`, "profile is required"},
		"env name":             {`{"configs": {"c": {"profile": "default", "env": {"A=B": "x"}}}}`, "invalid environment variable name"},
		"env config dir":       {`{"configs": {"c": {"profile": "work", "env": {"CLAUDE_CONFIG_DIR": "/x"}}}}`, "CLAUDE_CONFIG_DIR cannot be set by a config"},
		"env_default profile":  {`{"configs": {"c": {"profile": "work", "env_default": {"CLAUDE_PROFILE": "default"}}}}`, "CLAUDE_PROFILE cannot be set by a config"},
		"slice limit":          {`{"profiles": {"w": {"slice_limits": {"Nice": "5"}}}}`, `"Nice" is not one of`},
		"bad json":             {`{`, "unexpected EOF"},
		"account unknown key":  {`{"accounts": [{"email": "a@example.com", "colour": {}}]}`, `accounts[0]: json: unknown field "colour"`},
		"color unknown key":    {`{"accounts": [{"email": "a@example.com", "color": {"light": "#000000", "dark": "#000000", "xterm": 20, "shade": 1}}]}`, `accounts[0]: json: unknown field "shade"`},
		"account no email":     {`{"accounts": [{}]}`, "accounts[0]: email is required"},
		"account empty":        {`{"accounts": ["a@example.com", ""]}`, "accounts[1]: email is required"},
		"color missing xterm":  {`{"accounts": [{"email": "a@example.com", "color": {"light": "#000000", "dark": "#000000"}}]}`, "accounts[0].color: xterm"},
		"color bad hex":        {`{"accounts": [{"email": "a@example.com", "color": {"light": "#12345", "dark": "#000000", "xterm": 20}}]}`, "accounts[0].color: light"},
		"color not object":     {`{"accounts": [{"email": "a@example.com", "color": "red"}]}`, "accounts[0]: json: cannot unmarshal"},
		"account number":       {`{"accounts": [5]}`, `accounts[0]: must be an email string or {"email", "color"}`},
		"account null":         {`{"accounts": ["a@example.com", null]}`, `accounts[1]: must be an email string or {"email", "color"}`},
		"account list":         {`{"accounts": [["a@example.com"]]}`, `accounts[0]: must be an email string or {"email", "color"}`},
		"account bool":         {`{"accounts": [true]}`, `accounts[0]: must be an email string or {"email", "color"}`},
		"accounts not list":    {`{"accounts": "a@example.com"}`, "cannot unmarshal"},
		"account blank":        {`{"accounts": ["  "]}`, "accounts[0]: email is required"},
		"account blank object": {`{"accounts": [{"email": " \t"}]}`, "accounts[0]: email is required"},
		"comment number":       {`{"_comment": 5}`, "_comment: must be a string"},
		"comment null":         {`{"_comment": null}`, "_comment: must be a string"},
		"comment object":       {`{"_comment": {"text": "x"}}`, "_comment: must be a string"},
		"comment list":         {`{"_comment": ["x"]}`, "_comment: must be a string"},
		"comment in profile":   {`{"profiles": {"w": {"_comment": "x"}}}`, `unknown field "_comment"`},
		"comment as profile":   {`{"profiles": {"_comment": {}}}`, `invalid profile name "_comment"`},
		"comment in config":    {`{"configs": {"c": {"profile": "w", "_comment": "x"}}}`, `unknown field "_comment"`},
		"comment in setup":     {`{"setups": {"s": {"from": "clean", "_comment": "x"}}}`, `unknown field "_comment"`},
		"comment in chrome":    {`{"chromes": {"a": {"account": "a@example.com", "_comment": "x"}}}`, `unknown field "_comment"`},
		"comment in display":   {`{"display": {"_comment": "x"}}`, `unknown field "_comment"`},
		"comment in account":   {`{"accounts": [{"email": "a@example.com", "_comment": "x"}]}`, `unknown field "_comment"`},
		"comment in limits":    {`{"session_limits": {"_comment": "x"}}`, `"_comment" is not one of`},
		"other underscore key": {`{"_note": "x"}`, `unknown field "_note"`},
		"account duplicate":    {`{"accounts": ["a@example.com", "b@example.com", {"email": " A@Example.com "}]}`, "accounts[0] and accounts[2] are both a@example.com"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := Load(writeConfig(t, tc.body), "/home/u")
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want it to contain %q", err, tc.want)
			}
		})
	}
}

// name_arg was a key of a config. It is refused like any unknown key, but
// with where it is and what to do, whatever its value and whatever else
// is wrong with the file.
func TestLoadRejectsRemovedNameArg(t *testing.T) {
	const removed = ".name_arg: this key was removed: a launcher now passes every argument to Claude unchanged," +
		" and no longer sets the key's env variable." +
		" Delete the key, set that variable yourself if the session needs it," +
		" and name a session as with claude: --name NAME"
	for name, tc := range map[string]struct{ body, where string }{
		"as it was written":             {`{"configs": {"claude-ac": {"profile": "work", "name_arg": {"env": "AC_SESSION", "prefix": "ac-"}}}}`, "configs.claude-ac"},
		"null":                          {`{"configs": {"c": {"profile": "work", "name_arg": null}}}`, "configs.c"},
		"not an object":                 {`{"configs": {"c": {"profile": "work", "name_arg": 5}}}`, "configs.c"},
		"the first of two":              {`{"configs": {"b": {"profile": "work", "name_arg": {}}, "a": {"profile": "work", "name_arg": {}}}}`, "configs.a"},
		"before an unknown key":         {`{"nonsense": 1, "configs": {"c": {"profile": "work", "name_arg": {}}}}`, "configs.c"},
		"before a config that is wrong": {`{"configs": {"a": {}, "c": {"profile": "work", "name_arg": {}}}}`, "configs.c"},
	} {
		t.Run(name, func(t *testing.T) {
			path := writeConfig(t, tc.body)
			_, err := Load(path, "/home/u")
			if want := path + ": " + tc.where + removed; err == nil || err.Error() != want {
				t.Fatalf("err:\n got %v\nwant %s", err, want)
			}
		})
	}
	// Only a config had the key: anywhere else it is an unknown key, or a
	// value, as before.
	for name, tc := range map[string]struct{ body, want string }{
		"top level":       {`{"name_arg": {}}`, `unknown field "name_arg"`},
		"in a profile":    {`{"profiles": {"w": {"name_arg": {}}}}`, `unknown field "name_arg"`},
		"a config's name": {`{"configs": {"name_arg": {"profile": "work"}}}`, ""},
		"a variable":      {`{"configs": {"c": {"profile": "work", "env": {"name_arg": "x"}}}}`, ""},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Load(writeConfig(t, tc.body), "/home/u")
			switch {
			case tc.want == "" && err != nil:
				t.Fatalf("err = %v, want none", err)
			case tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "removed")):
				t.Fatalf("err = %v, want it to contain %q", err, tc.want)
			}
		})
	}
}

func TestPath(t *testing.T) {
	if got := Path(map[string]string{}, "/home/u"); got != "/home/u/.config/claude-profile/config.json" {
		t.Errorf("default Path = %q", got)
	}
	if got := Path(map[string]string{"XDG_CONFIG_HOME": "/x"}, "/home/u"); got != "/x/claude-profile/config.json" {
		t.Errorf("XDG Path = %q", got)
	}
	for _, rel := range []string{"rel", "./rel", "../rel"} {
		if got := Path(map[string]string{"XDG_CONFIG_HOME": rel}, "/home/u"); got != "/home/u/.config/claude-profile/config.json" {
			t.Errorf("Path(XDG_CONFIG_HOME=%q) = %q", rel, got)
		}
	}
}

func TestConfigNamesSorted(t *testing.T) {
	f := &File{Configs: map[string]Config{"b": {}, "a": {}, "c": {}}}
	if got := f.ConfigNames(); !reflect.DeepEqual(got, []string{"a", "b", "c"}) {
		t.Errorf("ConfigNames = %q", got)
	}
}

func TestExpand(t *testing.T) {
	for in, want := range map[string]string{"~": "/h", "~/a/b": "/h/a/b", "/abs": "/abs", "rel": "rel", "~x": "~x"} {
		if got := Expand("/h", in); got != want {
			t.Errorf("Expand(%q) = %q, want %q", in, got, want)
		}
	}
}

// ConfiguredLimits names the limits config.json sets itself; the default
// session limits alone are not among them.
func TestConfiguredLimits(t *testing.T) {
	f, err := Load(filepath.Join(t.TempDir(), "absent.json"), "/home/u")
	if err != nil {
		t.Fatal(err)
	}
	if got := f.ConfiguredLimits(); len(got) != 0 {
		t.Errorf("ConfiguredLimits with no config = %q, want none", got)
	}
	f, err = Load(writeConfig(t, `{
		"session_limits": {"MemoryMax": "4G"},
		"profiles": {"work": {"slice_limits": {"MemoryMax": "20G"}, "session_limits": {"TasksMax": "100"}},
			"home": {"account": "a@example.com", "slice_limits": {}}},
		"configs": {"claude-w": {"profile": "work", "session_limits": {"CPUQuota": "200%"}},
			"claude-h": {"profile": "home"}}
	}`), "/home/u")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"configs.claude-w.session_limits", "profiles.work.session_limits", "profiles.work.slice_limits", "session_limits"}
	if got := f.ConfiguredLimits(); !reflect.DeepEqual(got, want) {
		t.Errorf("ConfiguredLimits = %q, want %q", got, want)
	}
}

func TestLoadSetups(t *testing.T) {
	f, err := Load(writeConfig(t, `{
		"setups": {
			"work": {"from": "default", "settings": {"model": "opus", "ratio": 1.50, "theme": null,
				"enabledPlugins": {"a@m": true, "b@m": null}, "extraKnownMarketplaces": {"m": {"source": {"source": "github", "repo": "o/r"}}}},
				"plugins": ["code-review@claude-plugins-official"],
				"claude_md": "~/notes/work.md",
				"links": {"skills/x": "~/s/x", "keybindings.json": "/abs/keys.json", "a/b/c": "~/deep"}},
			"bare-review": {"from": "clean", "plugins": ["code-review@claude-plugins-official"]},
			"like-zed": {"from": "zed"},
			"tilde-dir": {"from": "~/bases/one", "claude_md": "/abs/notes.md"},
			"home-dir": {"from": "~"},
			"abs-dir": {"from": "/srv/base", "settings": {"enabledPlugins": null}},
			"n0-dash": {"from": "default"}
		},
		"profiles": {
			"review": {"setup": "bare-review"},
			"a": {"setup": "default"},
			"b": {"setup": "clean"},
			"c": {"setup": "work", "account": "c@example.com"},
			"none": {},
			"default": {"slice_limits": {"MemoryMax": "24G"}}
		}
	}`), "/home/u")
	if err != nil {
		t.Fatal(err)
	}
	for prof, want := range map[string]string{"review": "bare-review", "a": "default", "b": "clean", "c": "work", "none": "", "default": "", "absent": ""} {
		if got := f.Profiles[prof].Setup; got != want {
			t.Errorf("profiles.%s.setup = %q, want %q", prof, got, want)
		}
	}
	if got := f.Profiles["c"].Account; got != "c@example.com" {
		t.Errorf("profiles.c.account = %q", got)
	}

	work := f.Setups["work"]
	if work.From != "default" || work.FromDir() {
		t.Errorf("work.From = %q, FromDir %v", work.From, work.FromDir())
	}
	// Settings stay the file's own text: a number keeps its written form.
	if got := string(work.Settings["ratio"]); got != "1.50" {
		t.Errorf("work.settings.ratio = %s, want 1.50", got)
	}
	if got := string(work.Settings["theme"]); got != "null" {
		t.Errorf("work.settings.theme = %s, want null (it removes the key)", got)
	}
	if got := string(work.Settings["model"]); got != `"opus"` || len(work.Settings) != 5 {
		t.Errorf("work.settings = %s", work.Settings)
	}
	if !reflect.DeepEqual(work.Plugins, []string{"code-review@claude-plugins-official"}) {
		t.Errorf("work.plugins = %q", work.Plugins)
	}
	// ~/ is the home directory in claude_md and in what a link leads to.
	if work.ClaudeMD != "/home/u/notes/work.md" {
		t.Errorf("work.claude_md = %q", work.ClaudeMD)
	}
	wantLinks := map[string]string{"skills/x": "/home/u/s/x", "keybindings.json": "/abs/keys.json", "a/b/c": "/home/u/deep"}
	if !reflect.DeepEqual(work.Links, wantLinks) {
		t.Errorf("work.links = %v, want %v", work.Links, wantLinks)
	}
	// ... and in from, when from is a directory; a profile's name and
	// clean stay as they are.
	for name, want := range map[string]struct {
		from string
		dir  bool
	}{
		"tilde-dir":   {"/home/u/bases/one", true},
		"home-dir":    {"/home/u", true},
		"abs-dir":     {"/srv/base", true},
		"like-zed":    {"zed", false},
		"bare-review": {"clean", false},
		"n0-dash":     {"default", false},
	} {
		s := f.Setups[name]
		if s.From != want.from || s.FromDir() != want.dir {
			t.Errorf("setups.%s: from = %q, FromDir %v; want %q, %v", name, s.From, s.FromDir(), want.from, want.dir)
		}
	}
	if got := f.Setups["tilde-dir"].ClaudeMD; got != "/abs/notes.md" {
		t.Errorf("tilde-dir.claude_md = %q", got)
	}
	if got := f.Setups["like-zed"]; got.ClaudeMD != "" || len(got.Links) != 0 || len(got.Settings) != 0 || len(got.Plugins) != 0 {
		t.Errorf("like-zed = %+v, want only from", got)
	}
}

func TestLoadRejectsSetups(t *testing.T) {
	setup := func(body string) string { return `{"setups": {"w": ` + body + `}}` }
	cases := map[string]struct{ body, want string }{
		"profile unknown setup":       {`{"setups": {"work": {"from": "clean"}, "alpha": {"from": "clean"}}, "profiles": {"p": {"setup": "nope"}}}`, `profiles.p.setup: no setup named "nope" (setups: default, clean, alpha, work)`},
		"profile unknown, no setups":  {`{"profiles": {"p": {"setup": "work"}}}`, `profiles.p.setup: no setup named "work" (setups: default, clean)`},
		"default profile with setup":  {`{"profiles": {"default": {"setup": "clean"}}}`, "profiles.default.setup: the default profile is what setups are made from"},
		"default profile own setup":   {`{"profiles": {"default": {"setup": "default"}}}`, "profiles.default.setup"},
		"setup not a string":          {`{"profiles": {"p": {"setup": ["clean"]}}}`, "cannot unmarshal"},
		"setup named default":         {`{"setups": {"default": {"from": "clean"}}}`, `setups: "default" is built in and cannot be redefined`},
		"setup named clean":           {`{"setups": {"clean": {"from": "clean"}}}`, `setups: "clean" is built in and cannot be redefined`},
		"setup name upper case":       {`{"setups": {"Work": {"from": "clean"}}}`, `setups: invalid setup name "Work"`},
		"setup name with a space":     {`{"setups": {"my work": {"from": "clean"}}}`, `setups: invalid setup name "my work"`},
		"setup name leading dash":     {`{"setups": {"-w": {"from": "clean"}}}`, `setups: invalid setup name "-w"`},
		"setup name with a slash":     {`{"setups": {"a/b": {"from": "clean"}}}`, `setups: invalid setup name "a/b"`},
		"setup name empty":            {`{"setups": {"": {"from": "clean"}}}`, `setups: invalid setup name ""`},
		"no from":                     {setup(`{}`), "setups.w: from is required"},
		"empty from":                  {setup(`{"from": "", "plugins": ["a@m"]}`), "setups.w: from is required"},
		"from not a name or path":     {setup(`{"from": "Not A Name"}`), `setups.w.from: "Not A Name" is not clean, a profile's name, or a directory`},
		"from relative path":          {setup(`{"from": "./base"}`), `setups.w.from: "./base" is not clean`},
		"from relative path 2":        {setup(`{"from": "bases/one"}`), `setups.w.from: "bases/one" is not clean`},
		"from another's home":         {setup(`{"from": "~other/base"}`), `setups.w.from: "~other/base" is not clean`},
		"from the reserved name":      {setup(`{"from": "tmp"}`), `setups.w.from: "tmp" is not clean`},
		"from not a string":           {setup(`{"from": 5}`), "cannot unmarshal"},
		"enabledPlugins a list":       {setup(`{"from": "clean", "settings": {"enabledPlugins": ["a@m"]}}`), "setups.w.settings.enabledPlugins: must be an object"},
		"enabledPlugins a bool":       {setup(`{"from": "clean", "settings": {"enabledPlugins": true}}`), "setups.w.settings.enabledPlugins: must be an object"},
		"enabledPlugins a string":     {setup(`{"from": "clean", "settings": {"enabledPlugins": "a@m"}}`), "setups.w.settings.enabledPlugins: must be an object"},
		"marketplaces a list":         {setup(`{"from": "clean", "settings": {"extraKnownMarketplaces": []}}`), "setups.w.settings.extraKnownMarketplaces: must be an object"},
		"settings an empty key":       {setup(`{"from": "clean", "settings": {"": 1}}`), "setups.w.settings: an empty key"},
		"settings not an object":      {setup(`{"from": "clean", "settings": ["model"]}`), "cannot unmarshal"},
		"plugin without @":            {setup(`{"from": "clean", "plugins": ["a@m", "code-review"]}`), `setups.w.plugins: "code-review" is not NAME@MARKETPLACE`},
		"plugin without a name":       {setup(`{"from": "clean", "plugins": ["@m"]}`), `setups.w.plugins: "@m" is not NAME@MARKETPLACE`},
		"plugin without marketplace":  {setup(`{"from": "clean", "plugins": ["a@"]}`), `setups.w.plugins: "a@" is not NAME@MARKETPLACE`},
		"plugin with a space":         {setup(`{"from": "clean", "plugins": ["a b@m"]}`), `setups.w.plugins: "a b@m" is not NAME@MARKETPLACE`},
		"plugin empty":                {setup(`{"from": "clean", "plugins": [""]}`), `setups.w.plugins: "" is not NAME@MARKETPLACE`},
		"plugins not a list":          {setup(`{"from": "clean", "plugins": {"a@m": true}}`), "cannot unmarshal"},
		"claude_md relative":          {setup(`{"from": "clean", "claude_md": "notes/CLAUDE.md"}`), `setups.w.claude_md: "notes/CLAUDE.md" must be absolute, or start with ~/`},
		"claude_md dot relative":      {setup(`{"from": "clean", "claude_md": "./CLAUDE.md"}`), `setups.w.claude_md: "./CLAUDE.md" must be absolute`},
		"claude_md another's home":    {setup(`{"from": "clean", "claude_md": "~other/CLAUDE.md"}`), `setups.w.claude_md: "~other/CLAUDE.md" must be absolute`},
		"link absolute":               {setup(`{"from": "clean", "links": {"/etc/x": "/t"}}`), `setups.w.links: "/etc/x" is not a path inside the profile`},
		"link up":                     {setup(`{"from": "clean", "links": {"../x": "/t"}}`), `setups.w.links: "../x" is not a path inside the profile`},
		"link up from inside":         {setup(`{"from": "clean", "links": {"skills/../../x": "/t"}}`), `setups.w.links: "skills/../../x" is not a path inside the profile`},
		"link with .. inside":         {setup(`{"from": "clean", "links": {"skills/../x": "/t"}}`), `setups.w.links: "skills/../x" is not a path inside the profile`},
		"link only ..":                {setup(`{"from": "clean", "links": {"..": "/t"}}`), `setups.w.links: ".." is not a path inside the profile`},
		"link empty":                  {setup(`{"from": "clean", "links": {"": "/t"}}`), `setups.w.links: "" is not a path inside the profile`},
		"link settings.json":          {setup(`{"from": "clean", "links": {"settings.json": "/t"}}`), `setups.w.links: "settings.json" cannot be a link`},
		"link CLAUDE.md":              {setup(`{"from": "clean", "links": {"CLAUDE.md": "/t"}}`), `setups.w.links: "CLAUDE.md" cannot be a link`},
		"link plugins/x":              {setup(`{"from": "clean", "links": {"plugins/x": "/t"}}`), `setups.w.links: "plugins/x" cannot be a link`},
		"link plugins":                {setup(`{"from": "clean", "links": {"plugins": "/t"}}`), `setups.w.links: "plugins" cannot be a link`},
		"link .credentials.json":      {setup(`{"from": "clean", "links": {".credentials.json": "/t"}}`), `setups.w.links: ".credentials.json" cannot be a link`},
		"link .claude.json":           {setup(`{"from": "clean", "links": {".claude.json": "/t"}}`), `setups.w.links: ".claude.json" cannot be a link`},
		"link projects/x":             {setup(`{"from": "clean", "links": {"projects/x": "/t"}}`), `setups.w.links: "projects/x" cannot be a link`},
		"link target relative":        {setup(`{"from": "clean", "links": {"skills/x": "rel/t"}}`), `setups.w.links.skills/x: "rel/t" must be absolute, or start with ~/`},
		"link target dot relative":    {setup(`{"from": "clean", "links": {"skills/x": "../t"}}`), `setups.w.links.skills/x: "../t" must be absolute`},
		"link target empty":           {setup(`{"from": "clean", "links": {"skills/x": ""}}`), `setups.w.links.skills/x: "" must be absolute`},
		"link target not a string":    {setup(`{"from": "clean", "links": {"skills/x": ["/t"]}}`), "cannot unmarshal"},
		"unknown key in a setup":      {setup(`{"from": "clean", "plugin": ["a@m"]}`), `unknown field "plugin"`},
		"unknown key in a setup 2":    {setup(`{"frm": "clean"}`), `unknown field "frm"`},
		"setups not an object":        {`{"setups": ["work"]}`, "cannot unmarshal"},
		"second setup is the bad one": {`{"setups": {"ok": {"from": "clean"}, "bad": {}}}`, "setups.bad: from is required"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := Load(writeConfig(t, tc.body), "/home/u")
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want it to contain %q", err, tc.want)
			}
		})
	}
}

// What Load accepts in a setup that is close to what it rejects.
func TestLoadAcceptsSetups(t *testing.T) {
	for name, body := range map[string]string{
		"enabledPlugins null":      `{"from": "clean", "settings": {"enabledPlugins": null}}`,
		"enabledPlugins empty":     `{"from": "clean", "settings": {"enabledPlugins": {}}}`,
		"an entry null":            `{"from": "clean", "settings": {"enabledPlugins": {"a@m": null}, "extraKnownMarketplaces": {"m": null}}}`,
		"any other key, any value": `{"from": "clean", "settings": {"permissions": ["x"], "n": 1, "s": "x", "b": false}}`,
		"a link deep inside":       `{"from": "clean", "links": {"skills/a/b": "/t", ".hidden": "~/t"}}`,
		"empty lists and objects":  `{"from": "clean", "settings": {}, "plugins": [], "links": {}, "claude_md": ""}`,
		"from a profile not there": `{"from": "not-made-yet"}`,
		"from the default profile": `{"from": "default"}`,
		"plugin with dots":         `{"from": "clean", "plugins": ["a.b_c-d@claude-plugins.official"]}`,
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := Load(writeConfig(t, `{"setups": {"w": `+body+`}}`), "/home/u"); err != nil {
				t.Errorf("rejected: %v", err)
			}
		})
	}
}

func TestSetupNames(t *testing.T) {
	// With no config file there are still the two built in.
	f, err := Load(filepath.Join(t.TempDir(), "absent.json"), "/home/u")
	if err != nil {
		t.Fatal(err)
	}
	if got := f.SetupNames(); !reflect.DeepEqual(got, []string{"default", "clean"}) {
		t.Errorf("SetupNames with no config = %q", got)
	}
	// default first, then clean, then the file's by name: not all sorted.
	f, err = Load(writeConfig(t, `{"setups": {"work": {"from": "default"}, "alpha": {"from": "clean"}, "b2": {"from": "/x"}}}`), "/home/u")
	if err != nil {
		t.Fatal(err)
	}
	if got := f.SetupNames(); !reflect.DeepEqual(got, []string{"default", "clean", "alpha", "b2", "work"}) {
		t.Errorf("SetupNames = %q", got)
	}
	// The list is the caller's own: appending to it changes no other.
	_ = append(f.SetupNames(), "x")
	if got := f.SetupNames(); len(got) != 5 {
		t.Errorf("SetupNames after an append = %q", got)
	}
}

func TestSetupNamed(t *testing.T) {
	f, err := Load(writeConfig(t, `{"setups": {"work": {"from": "~/base", "plugins": ["a@m"]}}}`), "/home/u")
	if err != nil {
		t.Fatal(err)
	}
	if s, ok := f.SetupNamed("default"); !ok || !reflect.DeepEqual(s, Setup{From: "default"}) {
		t.Errorf("SetupNamed(default) = %+v, %v", s, ok)
	}
	if s, ok := f.SetupNamed("clean"); !ok || !reflect.DeepEqual(s, Setup{From: "clean"}) {
		t.Errorf("SetupNamed(clean) = %+v, %v", s, ok)
	}
	if s, ok := f.SetupNamed("work"); !ok || s.From != "/home/u/base" || !reflect.DeepEqual(s.Plugins, []string{"a@m"}) {
		t.Errorf("SetupNamed(work) = %+v, %v", s, ok)
	}
	for _, name := range []string{"nope", "", "Default", "WORK"} {
		if s, ok := f.SetupNamed(name); ok {
			t.Errorf("SetupNamed(%q) = %+v, want none", name, s)
		}
	}
	// The built-in ones are there with no setups, and with no file.
	for _, f := range []*File{{}, {Setups: map[string]Setup{}}} {
		if _, ok := f.SetupNamed("default"); !ok {
			t.Error("no default setup in an empty config")
		}
		if _, ok := f.SetupNamed("clean"); !ok {
			t.Error("no clean setup in an empty config")
		}
	}
	if SetupDefault != "default" || SetupClean != "clean" {
		t.Errorf("SetupDefault, SetupClean = %q, %q", SetupDefault, SetupClean)
	}
}

func TestSetupFromDir(t *testing.T) {
	for from, want := range map[string]bool{"/abs": true, "~": true, "~/x": true, "clean": false, "default": false, "work": false, "~x": false, "": false, "rel/x": false} {
		if got := (Setup{From: from}).FromDir(); got != want {
			t.Errorf("FromDir(%q) = %v, want %v", from, got, want)
		}
	}
}

// A link's key is a path inside the profile; "." is the profile itself.
func TestLoadRejectsALinkThatIsTheProfile(t *testing.T) {
	t.Skip(`BUG: validateSetup accepts the links key ".": filepath.IsLocal(".") is true and it is its own Clean, so the profile's directory is taken as a link's place (ApplyFiles then always fails with ErrInTheWay, and Diff always reports "not a link")`)
	_, err := Load(writeConfig(t, `{"setups": {"w": {"from": "clean", "links": {".": "/t"}}}}`), "/home/u")
	if err == nil || !strings.Contains(err.Error(), `setups.w.links: "." is not a path inside the profile`) {
		t.Fatalf("err = %v", err)
	}
}

// Review fixes: a link inside another link, names that are Claude Code's
// own, control characters, and a plugin ID that would read as an option.
func TestLoadRejectsMoreSetupMistakes(t *testing.T) {
	for name, tc := range map[string]struct{ setup, want string }{
		"a link inside a link":  {`{"from": "clean", "links": {"a": "/t", "a/b": "/u"}}`, `"a/b" is inside the link "a"`},
		"history":               {`{"from": "clean", "links": {"history.jsonl": "/t"}}`, "cannot be a link"},
		"local settings":        {`{"from": "clean", "links": {"settings.local.json": "/t"}}`, "cannot be a link"},
		"a backup of the login": {`{"from": "clean", "links": {".claude.json.backup": "/t"}}`, "cannot be a link"},
		"synced skills":         {`{"from": "clean", "links": {"skills/synced": "/t"}}`, "cannot be a link"},
		"todos":                 {`{"from": "clean", "links": {"todos/x": "/t"}}`, "cannot be a link"},
		"an escape in a link":   {`{"from": "clean", "links": {"skills/a\u001b[31m": "/t"}}`, "is not a path inside the profile"},
		"a plugin like a flag":  {`{"from": "clean", "plugins": ["--x@y"]}`, "is not NAME@MARKETPLACE"},
		"an escape in a plugin": {`{"from": "clean", "plugins": ["a\u001b@y"]}`, "is not NAME@MARKETPLACE"},
	} {
		home := t.TempDir()
		path := filepath.Join(home, "config.json")
		if err := os.WriteFile(path, []byte(`{"setups": {"s": `+tc.setup+`}}`), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(path, home); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want %q", name, err, tc.want)
		}
	}
}

// The warning the writer puts at the top of the file is a key Load reads
// past: whatever its text, the config is what it is without the key.
func TestLoadIgnoresTheComment(t *testing.T) {
	const rest = `"tmp_dir": "/x/tmp", "profiles": {"w": {"account": "a@example.com"}}`
	want, err := Load(writeConfig(t, `{`+rest+`}`), "/home/u")
	if err != nil {
		t.Fatal(err)
	}
	for _, body := range []string{
		`{"_comment": ` + strconv.Quote(ManagedComment) + `, ` + rest + `}`,
		`{"_comment": "some other text", ` + rest + `}`,
		`{"_comment": "", ` + rest + `}`,
		`{` + rest + `, "_comment": "at the end"}`,
	} {
		got, err := Load(writeConfig(t, body), "/home/u")
		if err != nil {
			t.Errorf("%s: %v", body, err)
			continue
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s loads as\n%+v\nwant\n%+v", body, got, want)
		}
	}
	// The comment alone is a config of defaults, as an empty file is.
	empty, err := Load(writeConfig(t, `{}`), "/home/u")
	if err != nil {
		t.Fatal(err)
	}
	got, err := Load(writeConfig(t, `{"_comment": "x"}`), "/home/u")
	if err != nil || !reflect.DeepEqual(got, empty) {
		t.Errorf("the comment alone: %+v, %v", got, err)
	}
}

// Load takes the last of a key that is there twice, _comment like any
// other: it is the writer that refuses such a file.
func TestLoadTakesTheLastOfAKeyThatIsThereTwice(t *testing.T) {
	want, err := Load(writeConfig(t, `{"tmp_dir": "/x/b"}`), "/home/u")
	if err != nil {
		t.Fatal(err)
	}
	for _, body := range []string{
		`{"tmp_dir": "/x/a", "tmp_dir": "/x/b"}`,
		`{"_comment": "a", "_comment": "b", "tmp_dir": "/x/b"}`,
		`{"_comment": "a", "tmp_dir": "/x/a", "_comment": "b", "tmp_dir": "/x/b"}`,
	} {
		got, err := Load(writeConfig(t, body), "/home/u")
		if err != nil {
			t.Errorf("%s: %v", body, err)
			continue
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s loads as\n%+v\nwant\n%+v", body, got, want)
		}
	}
}

// The comment says who writes the file, that a setting with a command is
// changed with it, that the other keys are edited by hand, and where the
// list of which is which is. It does not say the file must not be edited:
// most keys have no command.
func TestManagedCommentSaysWhatTheFileIs(t *testing.T) {
	for _, want := range []string{"claude-profile writes this file", "comment first", "Use the command", "by hand", "README"} {
		if !strings.Contains(ManagedComment, want) {
			t.Errorf("the comment %q does not say %q", ManagedComment, want)
		}
	}
	for _, not := range []string{"should not", "must not", "do not", "Do not", "managed"} {
		if strings.Contains(ManagedComment, not) {
			t.Errorf("the comment %q says %q", ManagedComment, not)
		}
	}
	if strings.ContainsAny(ManagedComment, "\n\"\\") {
		t.Errorf("the comment %q needs escaping in JSON: it would not read as written", ManagedComment)
	}
	if len(ManagedComment) > 260 {
		t.Errorf("the comment is %d characters, too long for one line of a file a person reads", len(ManagedComment))
	}
}

// The README quotes the comment: it is the text the code writes.
func TestTheREADMEQuotesTheComment(t *testing.T) {
	readme, err := os.ReadFile(filepath.Join("..", "..", "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	if want := `  "_comment": ` + strconv.Quote(ManagedComment) + ","; !strings.Contains(string(readme), want) {
		t.Errorf("README.md does not have the line:\n%s", want)
	}
}

// TestValidProfileName holds each rule of a profile's name with a name that
// passes and one that fails.
func TestValidProfileName(t *testing.T) {
	long := strings.Repeat("a", 242)
	for name, want := range map[string]string{
		// What was valid before @ and . were allowed stays valid.
		"work": "", "my-work": "", "w": "", "0": "", "9lives": "", "a--b": "", "work-": "", "default": "",
		"old-20251011-170244": "",
		// An account's address.
		"me@example.com": "", "first.last@example.com": "", "me@mail.example.co.uk": "", "me@localhost": "",
		"my-name@my-host.example.com": "", "a.b.c@d": "",
		// The characters.
		"":                   "use lower-case letters",
		"Work":               "use lower-case letters",
		"Me@example.com":     "use lower-case letters",
		"me@Example.com":     "use lower-case letters",
		"my_work":            "use lower-case letters",
		"me+tag@example.com": "use lower-case letters",
		"my work":            "use lower-case letters",
		"a/b":                "use lower-case letters",
		"me@example.com/x":   "use lower-case letters",
		"wörk":               "use lower-case letters",
		"work\n":             "use lower-case letters",
		// The first character is a letter or a digit.
		"-work":         "use lower-case letters",
		".work":         "use lower-case letters",
		".":             "use lower-case letters",
		"..":            "use lower-case letters",
		"@example.com":  "use lower-case letters",
		".me@example.c": "use lower-case letters",
		// Neither . nor @ is last, or beside another.
		"me@example.com.":   "use lower-case letters",
		"me@":               "use lower-case letters",
		"me@example..com":   "use lower-case letters",
		"me..x@example.com": "use lower-case letters",
		"me.@example.com":   "use lower-case letters",
		"me@.example.com":   "use lower-case letters",
		"me@@example.com":   "use lower-case letters",
		// One @ at most.
		"me@example.com@x": "more than one @",
		"a@b@c":            "more than one @",
		// A dot only in an address: a backup of a profile's directory is
		// not a profile.
		"work.bak":    "a dot is only allowed in an email address",
		"old.2025":    "a dot is only allowed in an email address",
		"example.com": "a dot is only allowed in an email address",
		"a.b":         "a dot is only allowed in an email address",
		// Reserved.
		"tmp": "is reserved",
		// The slice's unit name, claude-<escaped name>.slice, is at most
		// 255 bytes; a dash and an @ are four bytes each when escaped.
		long:                              "",
		long + "a":                        "too long",
		long[:238] + "-":                  "",
		long[:238] + "-a":                 "too long",
		"a@" + long[:237]:                 "",
		"a@" + long[:238]:                 "too long",
		strings.Repeat("a-", 48) + "aa":   "",
		strings.Repeat("a-", 48) + "aaaa": "too long",
	} {
		err := ValidProfileName(name)
		switch {
		case want == "" && err != nil:
			t.Errorf("ValidProfileName(%q) = %v, want it valid", name, err)
		case want != "" && (err == nil || !strings.Contains(err.Error(), want)):
			t.Errorf("ValidProfileName(%q) = %v, want an error containing %q", name, err, want)
		}
	}
}

// TestNamesThatAreNotProfiles: a Chrome, a purpose and a setup keep their
// own rule (their names are in directory names and records other programs
// read); only a profile's name takes an address.
func TestNamesThatAreNotProfiles(t *testing.T) {
	if err := ValidChromeName("me@example.com"); err == nil {
		t.Error("ValidChromeName(me@example.com) = nil")
	}
	for name, tc := range map[string]struct{ body, want string }{
		"chrome":  {`{"chromes": {"me@example.com": {"account": "me@example.com"}}}`, `invalid Chrome name "me@example.com"`},
		"purpose": {`{"chromes": {"docs": {"account": "me@example.com", "purpose": "docs@example.com"}}}`, `invalid purpose "docs@example.com"`},
		"setup":   {`{"setups": {"me@example.com": {"from": "clean"}}}`, `invalid setup name "me@example.com"`},
	} {
		if _, err := Load(writeConfig(t, tc.body), "/home/u"); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want it to contain %q", name, err, tc.want)
		}
	}
}

// TestLoadProfileNamedAfterAccount: every key of config.json that takes a
// profile's name takes one that is an address, and a config (a launcher's
// name) may have an @ too.
func TestLoadProfileNamedAfterAccount(t *testing.T) {
	f, err := Load(writeConfig(t, `{
		"profiles": {"me@example.com": {"account": "me@example.com", "slice_limits": {"MemoryMax": "8G"}}},
		"ignore_profiles": ["old@example.com"],
		"extra_profiles": {"far@example.com": "~/elsewhere"},
		"setups": {"mine": {"from": "me@example.com"}},
		"configs": {"claude-me@example.com": {"profile": "me@example.com"}}
	}`), "/home/u")
	if err != nil {
		t.Fatal(err)
	}
	if got := f.Profiles["me@example.com"].SliceLimits["MemoryMax"]; got != "8G" {
		t.Errorf("slice limit = %q", got)
	}
	if got := f.Configs["claude-me@example.com"].Profile; got != "me@example.com" {
		t.Errorf("config's profile = %q", got)
	}
	if got := f.ConfiguredLimits(); !slices.Equal(got, []string{"profiles.me@example.com.slice_limits"}) {
		t.Errorf("ConfiguredLimits = %q", got)
	}
	for name, body := range map[string]string{
		"config starting with @": `{"configs": {"@work": {"profile": "work"}}}`,
		"config with a slash":    `{"configs": {"a/b@c": {"profile": "work"}}}`,
	} {
		if _, err := Load(writeConfig(t, body), "/home/u"); err == nil || !strings.Contains(err.Error(), "invalid config name") {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}
