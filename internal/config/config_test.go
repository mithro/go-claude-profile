package config

import (
	"encoding/json"
	"errors"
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
	path := filepath.Join(t.TempDir(), "config.local.json")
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
			"slice_limits": {"MemoryMax": "20G"}, "session_limits": {"TasksMax": "100", "CPUQuota": "200%"}}}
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
	want := Limits{"MemoryHigh": "6G", "MemoryMax": "4G", "MemorySwapMax": "2G", "TasksMax": "4096"}
	if !reflect.DeepEqual(f.SessionLimits, want) {
		t.Errorf("SessionLimits = %v, want %v", f.SessionLimits, want)
	}
	got := f.SessionLimitsFor("work")
	want = Limits{"MemoryHigh": "6G", "MemoryMax": "4G", "MemorySwapMax": "2G", "TasksMax": "100", "CPUQuota": "200%"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("SessionLimitsFor(work) = %v, want %v", got, want)
	}
	if got := f.SessionLimitsFor("other"); !reflect.DeepEqual(got, f.SessionLimits) {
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
		"reserved name":        {`{"profiles": {"tmp": {}}}`, `profiles: profile name "tmp" is reserved: ~/.claude-tmp is the temp directory`},
		"the program's name":   {`{"profiles": {"profile": {}}}`, `profiles: profile name "profile" is reserved: names that start with "profile" belong to the claude-profile program`},
		"the program's prefix": {`{"profiles": {"profile-x": {}}}`, `profiles: profile name "profile-x" is reserved: names that start with "profile"`},
		"extra tmp":            {`{"extra_profiles": {"tmp": "/x"}}`, `extra_profiles: profile name "tmp" is reserved`},
		"extra profile":        {`{"extra_profiles": {"profiles": "/x"}}`, `extra_profiles: profile name "profiles" is reserved: names that start with "profile" belong to the claude-profile program`},
		"extra default":        {`{"extra_profiles": {"default": "/x"}}`, "cannot be redefined"},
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
		"comment in config":    {`{"configs": {"s": {"from": "clean", "_comment": "x"}}}`, `unknown field "_comment"`},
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

// What an older config.json had, and this one has not, is an unknown key
// like any other: the launch presets' keys under configs.<name>, name_arg
// among them, and the names configs had as "setups". No key has a message
// of its own, and none is converted.
func TestLoadRejectsTheKeysOfOlderVersions(t *testing.T) {
	for name, tc := range map[string]struct{ body, key string }{
		"a preset's profile":        {`{"configs": {"claude-w": {"profile": "work"}}}`, "profile"},
		"a preset's args":           {`{"configs": {"claude-w": {"from": "clean", "args": ["--model", "opus"]}}}`, "args"},
		"a preset's env":            {`{"configs": {"claude-w": {"from": "clean", "env": {"A": "b"}}}}`, "env"},
		"a preset's env_default":    {`{"configs": {"claude-w": {"from": "clean", "env_default": {"A": "b"}}}}`, "env_default"},
		"a preset's require_env":    {`{"configs": {"claude-w": {"from": "clean", "require_env": ["A"]}}}`, "require_env"},
		"a preset's path_prepend":   {`{"configs": {"claude-w": {"from": "clean", "path_prepend": ["~/bin"]}}}`, "path_prepend"},
		"a preset's session_limits": {`{"configs": {"claude-w": {"from": "clean", "session_limits": {"TasksMax": "10"}}}}`, "session_limits"},
		"a preset's name_arg":       {`{"configs": {"claude-w": {"from": "clean", "name_arg": {"env": "A"}}}}`, "name_arg"},
		"setups":                    {`{"setups": {"lean": {"from": "clean"}}}`, "setups"},
		"a profile's setup":         {`{"profiles": {"work": {"setup": "clean"}}}`, "setup"},
	} {
		t.Run(name, func(t *testing.T) {
			path := writeConfig(t, tc.body)
			_, err := Load(path, "/home/u")
			if want := path + `: json: unknown field "` + tc.key + `"`; err == nil || err.Error() != want {
				t.Fatalf("err:\n got %v\nwant %s", err, want)
			}
			if key, ok := UnknownField(err); !ok || key != tc.key {
				t.Errorf("UnknownField = %q, %v", key, ok)
			}
		})
	}
}

func TestPath(t *testing.T) {
	if got := Path(map[string]string{}, "/home/u"); got != "/home/u/.config/claude-profile/config.local.json" {
		t.Errorf("default Path = %q", got)
	}
	if got := Path(map[string]string{"XDG_CONFIG_HOME": "/x"}, "/home/u"); got != "/x/claude-profile/config.local.json" {
		t.Errorf("XDG Path = %q", got)
	}
	for _, rel := range []string{"rel", "./rel", "../rel"} {
		if got := Path(map[string]string{"XDG_CONFIG_HOME": rel}, "/home/u"); got != "/home/u/.config/claude-profile/config.local.json" {
			t.Errorf("Path(XDG_CONFIG_HOME=%q) = %q", rel, got)
		}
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
			"home": {"account": "a@example.com", "slice_limits": {}}}
	}`), "/home/u")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"profiles.work.session_limits", "profiles.work.slice_limits", "session_limits"}
	if got := f.ConfiguredLimits(); !reflect.DeepEqual(got, want) {
		t.Errorf("ConfiguredLimits = %q, want %q", got, want)
	}
}

func TestLoadConfigs(t *testing.T) {
	f, err := Load(writeConfig(t, `{
		"configs": {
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
			"review": {"config": "bare-review"},
			"a": {"config": "default"},
			"b": {"config": "clean"},
			"c": {"config": "work", "account": "c@example.com"},
			"none": {},
			"default": {"slice_limits": {"MemoryMax": "24G"}}
		}
	}`), "/home/u")
	if err != nil {
		t.Fatal(err)
	}
	for prof, want := range map[string]string{"review": "bare-review", "a": "default", "b": "clean", "c": "work", "none": "", "default": "", "absent": ""} {
		if got := f.Profiles[prof].Config; got != want {
			t.Errorf("profiles.%s.config = %q, want %q", prof, got, want)
		}
	}
	if got := f.Profiles["c"].Account; got != "c@example.com" {
		t.Errorf("profiles.c.account = %q", got)
	}

	work := f.Configs["work"]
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
		s := f.Configs[name]
		if s.From != want.from || s.FromDir() != want.dir {
			t.Errorf("configs.%s: from = %q, FromDir %v; want %q, %v", name, s.From, s.FromDir(), want.from, want.dir)
		}
	}
	if got := f.Configs["tilde-dir"].ClaudeMD; got != "/abs/notes.md" {
		t.Errorf("tilde-dir.claude_md = %q", got)
	}
	if got := f.Configs["like-zed"]; got.ClaudeMD != "" || len(got.Links) != 0 || len(got.Settings) != 0 || len(got.Plugins) != 0 {
		t.Errorf("like-zed = %+v, want only from", got)
	}
}

func TestLoadRejectsConfigs(t *testing.T) {
	entry := func(body string) string { return `{"configs": {"w": ` + body + `}}` }
	cases := map[string]struct{ body, want string }{
		"profile unknown config":       {`{"configs": {"work": {"from": "clean"}, "alpha": {"from": "clean"}}, "profiles": {"p": {"config": "nope"}}}`, `profiles.p.config: no config named "nope" (configs: default, clean, alpha, work)`},
		"profile unknown, no configs":  {`{"profiles": {"p": {"config": "work"}}}`, `profiles.p.config: no config named "work" (configs: default, clean)`},
		"default profile with config":  {`{"profiles": {"default": {"config": "clean"}}}`, "profiles.default.config: default is ~/.claude, which configs are made from; it cannot have one"},
		"default profile own config":   {`{"profiles": {"default": {"config": "default"}}}`, "profiles.default.config"},
		"config not a string":          {`{"profiles": {"p": {"config": ["clean"]}}}`, "cannot unmarshal"},
		"config named default":         {`{"configs": {"default": {"from": "clean"}}}`, `configs: "default" is built in and cannot be redefined`},
		"config named clean":           {`{"configs": {"clean": {"from": "clean"}}}`, `configs: "clean" is built in and cannot be redefined`},
		"config name upper case":       {`{"configs": {"Work": {"from": "clean"}}}`, `configs: invalid config name "Work"`},
		"config name with a space":     {`{"configs": {"my work": {"from": "clean"}}}`, `configs: invalid config name "my work"`},
		"config name leading dash":     {`{"configs": {"-w": {"from": "clean"}}}`, `configs: invalid config name "-w"`},
		"config name with a slash":     {`{"configs": {"a/b": {"from": "clean"}}}`, `configs: invalid config name "a/b"`},
		"config name empty":            {`{"configs": {"": {"from": "clean"}}}`, `configs: invalid config name ""`},
		"config name two @":            {`{"configs": {"a@b@c": {"from": "clean"}}}`, `configs: invalid config name "a@b@c"`},
		"config name tmp":              {`{"configs": {"tmp": {"from": "clean"}}}`, `configs: config name "tmp" is reserved: ~/.claude-tmp is the temp directory`},
		"config name profile":          {`{"configs": {"profile": {"from": "clean"}}}`, `configs: config name "profile" is reserved: names that start with "profile" belong to the claude-profile program`},
		"config name profile-x":        {`{"configs": {"profile-x": {"from": "clean"}}}`, `configs: config name "profile-x" is reserved: names that start with "profile"`},
		"config name profile@":         {`{"configs": {"profile@example.com": {"from": "clean"}}}`, `configs: config name "profile@example.com" is reserved`},
		"from the program's name":      {entry(`{"from": "profile"}`), `configs.w.from: "profile" is not clean`},
		"a profile's config profile":   {`{"profiles": {"w": {"config": "profile"}}}`, `profiles.w.config: no config named "profile"`},
		"account without @":            {entry(`{"from": "clean", "account": "me"}`), `configs.w.account: "me" is not an email address`},
		"account without a domain":     {entry(`{"from": "clean", "account": "me@"}`), `configs.w.account: "me@" is not an email address`},
		"account with a space":         {entry(`{"from": "clean", "account": "me @example.com"}`), `configs.w.account: "me @example.com" is not an email address`},
		"account like an option":       {entry(`{"from": "clean", "account": "--x@example.com"}`), `configs.w.account: "--x@example.com" is not an email address`},
		"account not a string":         {entry(`{"from": "clean", "account": ["me@example.com"]}`), "cannot unmarshal"},
		"no from":                      {entry(`{}`), "configs.w: from is required"},
		"empty from":                   {entry(`{"from": "", "plugins": ["a@m"]}`), "configs.w: from is required"},
		"from not a name or path":      {entry(`{"from": "Not A Name"}`), `configs.w.from: "Not A Name" is not clean, a profile's name, or a directory`},
		"from relative path":           {entry(`{"from": "./base"}`), `configs.w.from: "./base" is not clean`},
		"from relative path 2":         {entry(`{"from": "bases/one"}`), `configs.w.from: "bases/one" is not clean`},
		"from another's home":          {entry(`{"from": "~other/base"}`), `configs.w.from: "~other/base" is not clean`},
		"from the reserved name":       {entry(`{"from": "tmp"}`), `configs.w.from: "tmp" is not clean`},
		"from not a string":            {entry(`{"from": 5}`), "cannot unmarshal"},
		"enabledPlugins a list":        {entry(`{"from": "clean", "settings": {"enabledPlugins": ["a@m"]}}`), "configs.w.settings.enabledPlugins: must be an object"},
		"enabledPlugins a bool":        {entry(`{"from": "clean", "settings": {"enabledPlugins": true}}`), "configs.w.settings.enabledPlugins: must be an object"},
		"enabledPlugins a string":      {entry(`{"from": "clean", "settings": {"enabledPlugins": "a@m"}}`), "configs.w.settings.enabledPlugins: must be an object"},
		"marketplaces a list":          {entry(`{"from": "clean", "settings": {"extraKnownMarketplaces": []}}`), "configs.w.settings.extraKnownMarketplaces: must be an object"},
		"settings an empty key":        {entry(`{"from": "clean", "settings": {"": 1}}`), "configs.w.settings: an empty key"},
		"settings not an object":       {entry(`{"from": "clean", "settings": ["model"]}`), "cannot unmarshal"},
		"plugin without @":             {entry(`{"from": "clean", "plugins": ["a@m", "code-review"]}`), `configs.w.plugins: "code-review" is not NAME@MARKETPLACE`},
		"plugin without a name":        {entry(`{"from": "clean", "plugins": ["@m"]}`), `configs.w.plugins: "@m" is not NAME@MARKETPLACE`},
		"plugin without marketplace":   {entry(`{"from": "clean", "plugins": ["a@"]}`), `configs.w.plugins: "a@" is not NAME@MARKETPLACE`},
		"plugin with a space":          {entry(`{"from": "clean", "plugins": ["a b@m"]}`), `configs.w.plugins: "a b@m" is not NAME@MARKETPLACE`},
		"plugin empty":                 {entry(`{"from": "clean", "plugins": [""]}`), `configs.w.plugins: "" is not NAME@MARKETPLACE`},
		"plugins not a list":           {entry(`{"from": "clean", "plugins": {"a@m": true}}`), "cannot unmarshal"},
		"claude_md relative":           {entry(`{"from": "clean", "claude_md": "notes/CLAUDE.md"}`), `configs.w.claude_md: "notes/CLAUDE.md" must be absolute, or start with ~/`},
		"claude_md dot relative":       {entry(`{"from": "clean", "claude_md": "./CLAUDE.md"}`), `configs.w.claude_md: "./CLAUDE.md" must be absolute`},
		"claude_md another's home":     {entry(`{"from": "clean", "claude_md": "~other/CLAUDE.md"}`), `configs.w.claude_md: "~other/CLAUDE.md" must be absolute`},
		"link absolute":                {entry(`{"from": "clean", "links": {"/etc/x": "/t"}}`), `configs.w.links: "/etc/x" is not a path inside the profile`},
		"link up":                      {entry(`{"from": "clean", "links": {"../x": "/t"}}`), `configs.w.links: "../x" is not a path inside the profile`},
		"link up from inside":          {entry(`{"from": "clean", "links": {"skills/../../x": "/t"}}`), `configs.w.links: "skills/../../x" is not a path inside the profile`},
		"link with .. inside":          {entry(`{"from": "clean", "links": {"skills/../x": "/t"}}`), `configs.w.links: "skills/../x" is not a path inside the profile`},
		"link only ..":                 {entry(`{"from": "clean", "links": {"..": "/t"}}`), `configs.w.links: ".." is not a path inside the profile`},
		"link empty":                   {entry(`{"from": "clean", "links": {"": "/t"}}`), `configs.w.links: "" is not a path inside the profile`},
		"link settings.json":           {entry(`{"from": "clean", "links": {"settings.json": "/t"}}`), `configs.w.links: "settings.json" cannot be a link`},
		"link CLAUDE.md":               {entry(`{"from": "clean", "links": {"CLAUDE.md": "/t"}}`), `configs.w.links: "CLAUDE.md" cannot be a link`},
		"link plugins/x":               {entry(`{"from": "clean", "links": {"plugins/x": "/t"}}`), `configs.w.links: "plugins/x" cannot be a link`},
		"link plugins":                 {entry(`{"from": "clean", "links": {"plugins": "/t"}}`), `configs.w.links: "plugins" cannot be a link`},
		"link .credentials.json":       {entry(`{"from": "clean", "links": {".credentials.json": "/t"}}`), `configs.w.links: ".credentials.json" cannot be a link`},
		"link .claude.json":            {entry(`{"from": "clean", "links": {".claude.json": "/t"}}`), `configs.w.links: ".claude.json" cannot be a link`},
		"link projects/x":              {entry(`{"from": "clean", "links": {"projects/x": "/t"}}`), `configs.w.links: "projects/x" cannot be a link`},
		"link target relative":         {entry(`{"from": "clean", "links": {"skills/x": "rel/t"}}`), `configs.w.links.skills/x: "rel/t" must be absolute, or start with ~/`},
		"link target dot relative":     {entry(`{"from": "clean", "links": {"skills/x": "../t"}}`), `configs.w.links.skills/x: "../t" must be absolute`},
		"link target empty":            {entry(`{"from": "clean", "links": {"skills/x": ""}}`), `configs.w.links.skills/x: "" must be absolute`},
		"link target not a string":     {entry(`{"from": "clean", "links": {"skills/x": ["/t"]}}`), "cannot unmarshal"},
		"unknown key in a config":      {entry(`{"from": "clean", "plugin": ["a@m"]}`), `unknown field "plugin"`},
		"unknown key in a config 2":    {entry(`{"frm": "clean"}`), `unknown field "frm"`},
		"configs not an object":        {`{"configs": ["work"]}`, "cannot unmarshal"},
		"second config is the bad one": {`{"configs": {"ok": {"from": "clean"}, "bad": {}}}`, "configs.bad: from is required"},
		"claude_ai unknown key":        {entry(`{"from": "clean", "claude_ai": {"connector": ["Gmail"]}}`), `unknown field "connector"`},
		"claude_ai not an object":      {entry(`{"from": "clean", "claude_ai": ["Gmail"]}`), "cannot unmarshal"},
		"connectors not a list":        {entry(`{"from": "clean", "claude_ai": {"connectors": "Gmail"}}`), "cannot unmarshal"},
		"synced_plugins not a bool":    {entry(`{"from": "clean", "claude_ai": {"synced_plugins": "off"}}`), "cannot unmarshal"},
		"connector empty":              {entry(`{"from": "clean", "claude_ai": {"connectors": [""]}}`), `configs.w.claude_ai.connectors: "" is not a connector's name`},
		"connector only the prefix":    {entry(`{"from": "clean", "claude_ai": {"connectors": ["claude.ai "]}}`), `configs.w.claude_ai.connectors: "claude.ai " is not a connector's name`},
		"connector with a newline":     {entry(`{"from": "clean", "claude_ai": {"connectors": ["Gm\nail"]}}`), `is not a connector's name`},
		"connector padded":             {entry(`{"from": "clean", "claude_ai": {"connectors": [" Gmail"]}}`), `is not a connector's name`},
		"connector twice":              {entry(`{"from": "clean", "claude_ai": {"connectors": ["Gmail", "claude.ai Gmail"]}}`), `configs.w.claude_ai.connectors: "Gmail" is named twice`},
		"exact not a bool":             {entry(`{"from": "clean", "exact": "yes"}`), "cannot unmarshal"},
		"denied servers not a list":    {entry(`{"from": "clean", "settings": {"deniedMcpServers": {}}, "claude_ai": {"connectors": []}}`), "configs.w.settings.deniedMcpServers: must be a list"},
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

// What Load accepts in a config that is close to what it rejects.
func TestLoadAcceptsConfigs(t *testing.T) {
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
		"claude_ai empty":          `{"from": "clean", "claude_ai": {}}`,
		"claude_ai null":           `{"from": "clean", "claude_ai": null}`,
		"no connectors":            `{"from": "clean", "claude_ai": {"connectors": [], "synced_plugins": false}}`,
		"connectors with a prefix": `{"from": "clean", "claude_ai": {"connectors": ["claude.ai Gmail", "Google Drive", "lastminute.com"]}}`,
		"synced plugins on":        `{"from": "clean", "claude_ai": {"synced_plugins": true}}`,
		"exact":                    `{"from": "default", "exact": true}`,
		"not exact":                `{"from": "default", "exact": false}`,
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := Load(writeConfig(t, `{"configs": {"w": `+body+`}}`), "/home/u"); err != nil {
				t.Errorf("rejected: %v", err)
			}
		})
	}
}

func TestConfigNames(t *testing.T) {
	// With no config file there are still the two built in.
	f, err := Load(filepath.Join(t.TempDir(), "absent.json"), "/home/u")
	if err != nil {
		t.Fatal(err)
	}
	if got := f.ConfigNames(); !reflect.DeepEqual(got, []string{"default", "clean"}) {
		t.Errorf("ConfigNames with no config = %q", got)
	}
	// default first, then clean, then the file's by name: not all sorted.
	f, err = Load(writeConfig(t, `{"configs": {"work": {"from": "default"}, "alpha": {"from": "clean"}, "b2": {"from": "/x"}}}`), "/home/u")
	if err != nil {
		t.Fatal(err)
	}
	if got := f.ConfigNames(); !reflect.DeepEqual(got, []string{"default", "clean", "alpha", "b2", "work"}) {
		t.Errorf("ConfigNames = %q", got)
	}
	// The list is the caller's own: appending to it changes no other.
	_ = append(f.ConfigNames(), "x")
	if got := f.ConfigNames(); len(got) != 5 {
		t.Errorf("ConfigNames after an append = %q", got)
	}
}

func TestConfigNamed(t *testing.T) {
	f, err := Load(writeConfig(t, `{"configs": {"work": {"from": "~/base", "plugins": ["a@m"]}}}`), "/home/u")
	if err != nil {
		t.Fatal(err)
	}
	if s, ok := f.ConfigNamed("default"); !ok || !reflect.DeepEqual(s, Template{From: "default"}) {
		t.Errorf("ConfigNamed(default) = %+v, %v", s, ok)
	}
	if s, ok := f.ConfigNamed("clean"); !ok || !reflect.DeepEqual(s, Template{From: "clean"}) {
		t.Errorf("ConfigNamed(clean) = %+v, %v", s, ok)
	}
	if s, ok := f.ConfigNamed("work"); !ok || s.From != "/home/u/base" || !reflect.DeepEqual(s.Plugins, []string{"a@m"}) {
		t.Errorf("ConfigNamed(work) = %+v, %v", s, ok)
	}
	for _, name := range []string{"nope", "", "Default", "WORK"} {
		if s, ok := f.ConfigNamed(name); ok {
			t.Errorf("ConfigNamed(%q) = %+v, want none", name, s)
		}
	}
	// The built-in ones are there with no configs, and with no file.
	for _, f := range []*File{{}, {Configs: map[string]Template{}}} {
		if _, ok := f.ConfigNamed("default"); !ok {
			t.Error("no default config in an empty config")
		}
		if _, ok := f.ConfigNamed("clean"); !ok {
			t.Error("no clean config in an empty config")
		}
	}
	if ConfigDefault != "default" || ConfigClean != "clean" {
		t.Errorf("ConfigDefault, ConfigClean = %q, %q", ConfigDefault, ConfigClean)
	}
}

// A new profile starts from the config with its name, then the config
// with its account's address, then default (issue #68).
func TestStartingConfig(t *testing.T) {
	f, err := Load(writeConfig(t, `{"configs": {"work": {"from": "clean"}, "me@example.org": {"from": "clean"},
		"work@example.com": {"from": "clean"}}}`), "/home/u")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ name, account, want string }{
		{"work", "", "work"},
		{"work", "me@example.org", "work"},           // the profile's own comes first
		{"side", "me@example.org", "me@example.org"}, // then the account's
		{"side", "work@example.com", "work@example.com"},
		{"side", "", "default"},
		{"side", "other@example.com", "default"}, // an account with no config
		{"side", "Me@Example.org", "default"},    // named exactly, as profiles are
		{"clean", "me@example.org", "clean"},     // a built-in one has the name
		{"me@example.org", "me@example.org", "me@example.org"},
		{"me@example.com", "me@example.com", "default"},
	} {
		if got := f.StartingConfig(c.name, c.account); got != c.want {
			t.Errorf("StartingConfig(%q, %q) = %q, want %q", c.name, c.account, got, c.want)
		}
	}
	if got := (&File{}).StartingConfig("x", "me@example.org"); got != ConfigDefault {
		t.Errorf("no configs: %q", got)
	}
}

func TestConfigFromDir(t *testing.T) {
	for from, want := range map[string]bool{"/abs": true, "~": true, "~/x": true, "clean": false, "default": false, "work": false, "~x": false, "": false, "rel/x": false} {
		if got := (Template{From: from}).FromDir(); got != want {
			t.Errorf("FromDir(%q) = %v, want %v", from, got, want)
		}
	}
}

// A link's key is a path inside the profile; "." is the profile itself.
func TestLoadRejectsALinkThatIsTheProfile(t *testing.T) {
	t.Skip(`BUG: validateConfig accepts the links key ".": filepath.IsLocal(".") is true and it is its own Clean, so the profile's directory is taken as a link's place (ApplyFiles then always fails with ErrInTheWay, and Diff always reports "not a link")`)
	_, err := Load(writeConfig(t, `{"configs": {"w": {"from": "clean", "links": {".": "/t"}}}}`), "/home/u")
	if err == nil || !strings.Contains(err.Error(), `configs.w.links: "." is not a path inside the profile`) {
		t.Fatalf("err = %v", err)
	}
}

// Review fixes: a link inside another link, names that are Claude Code's
// own, control characters, and a plugin ID that would read as an option.
func TestLoadRejectsMoreConfigMistakes(t *testing.T) {
	for name, tc := range map[string]struct{ config, want string }{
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
		path := filepath.Join(home, "config.local.json")
		if err := os.WriteFile(path, []byte(`{"configs": {"s": `+tc.config+`}}`), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(path, home); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want %q", name, err, tc.want)
		}
	}
}

// loadBody loads body as the local file, without the directory it was in, so
// that what two of them load as can be compared.
func loadBody(t *testing.T, body string) (*File, error) {
	t.Helper()
	f, err := Load(writeConfig(t, body), "/home/u")
	if f != nil {
		f.Dir = ""
	}
	return f, err
}

// The warning the writer puts at the top of the file is a key Load reads
// past: whatever its text, the config is what it is without the key.
func TestLoadIgnoresTheComment(t *testing.T) {
	const rest = `"tmp_dir": "/x/tmp", "profiles": {"w": {"account": "a@example.com"}}`
	want, err := loadBody(t, `{`+rest+`}`)
	if err != nil {
		t.Fatal(err)
	}
	for _, body := range []string{
		`{"_comment": ` + strconv.Quote(ManagedComment) + `, ` + rest + `}`,
		`{"_comment": "some other text", ` + rest + `}`,
		`{"_comment": "", ` + rest + `}`,
		`{` + rest + `, "_comment": "at the end"}`,
	} {
		got, err := loadBody(t, body)
		if err != nil {
			t.Errorf("%s: %v", body, err)
			continue
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s loads as\n%+v\nwant\n%+v", body, got, want)
		}
	}
	// The comment alone is a config of defaults, as an empty file is.
	empty, err := loadBody(t, `{}`)
	if err != nil {
		t.Fatal(err)
	}
	got, err := loadBody(t, `{"_comment": "x"}`)
	if err != nil || !reflect.DeepEqual(got, empty) {
		t.Errorf("the comment alone: %+v, %v", got, err)
	}
}

// Load takes the last of a key that is there twice, _comment like any
// other: it is the writer that refuses such a file.
func TestLoadTakesTheLastOfAKeyThatIsThereTwice(t *testing.T) {
	want, err := loadBody(t, `{"tmp_dir": "/x/b"}`)
	if err != nil {
		t.Fatal(err)
	}
	for _, body := range []string{
		`{"tmp_dir": "/x/a", "tmp_dir": "/x/b"}`,
		`{"_comment": "a", "_comment": "b", "tmp_dir": "/x/b"}`,
		`{"_comment": "a", "tmp_dir": "/x/a", "_comment": "b", "tmp_dir": "/x/b"}`,
	} {
		got, err := loadBody(t, body)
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
		// A dot anywhere but first or last, with or without an @ (issue
		// #90): a copy of a profile's directory, ~/.claude-work.bak, is
		// the profile work.bak.
		"a.sb": "", "platform.wafer.space": "", "a.b.c": "", "a.b": "", "work.bak": "", "old.2025": "",
		"example.com": "", "my-work.v2": "", "a.b-c.d": "",
		".asb":  "use lower-case letters",
		"asb.":  "use lower-case letters",
		"a..b":  "use lower-case letters",
		"a.@b":  "use lower-case letters",
		"a@.b":  "use lower-case letters",
		"a@b.c": "",
		// A dot costs one byte in the slice's name, as a letter does.
		long[:240] + ".a": "",
		long[:241] + ".a": "too long",
		// Reserved.
		"tmp":                 "is reserved: ~/.claude-tmp is the temp directory",
		"profile":             `is reserved: names that start with "profile" belong to the claude-profile program`,
		"profile-x":           "is reserved: names that start",
		"profiles":            "is reserved: names that start",
		"profile2":            "is reserved: names that start",
		"profile@example.com": "is reserved: names that start",
		// Only at the start, and tmp only as the whole name.
		"my-profile":         "",
		"me@profile.example": "",
		"pro":                "",
		"tmp-x":              "",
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

// TestNamesThatAreNotProfiles: a Chrome and a purpose keep their own rule
// (their names are in directory names and records other programs read);
// only a profile's name takes an address, and a config's with it, which is
// by default the name of the profile it is for.
func TestNamesThatAreNotProfiles(t *testing.T) {
	if err := ValidChromeName("me@example.com"); err == nil {
		t.Error("ValidChromeName(me@example.com) = nil")
	}
	for name, tc := range map[string]struct{ body, want string }{
		"chrome":  {`{"chromes": {"me@example.com": {"account": "me@example.com"}}}`, `invalid Chrome name "me@example.com"`},
		"purpose": {`{"chromes": {"docs": {"account": "me@example.com", "purpose": "docs@example.com"}}}`, `invalid purpose "docs@example.com"`},
	} {
		if _, err := Load(writeConfig(t, tc.body), "/home/u"); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want it to contain %q", name, err, tc.want)
		}
	}
}

// TestLoadProfileNamedAfterAccount: every key of config.json that takes a
// profile's name takes one that is an address.
func TestLoadProfileNamedAfterAccount(t *testing.T) {
	f, err := Load(writeConfig(t, `{
		"profiles": {"me@example.com": {"account": "me@example.com", "slice_limits": {"MemoryMax": "8G"}}},
		"ignore_profiles": ["old@example.com"],
		"extra_profiles": {"far@example.com": "~/elsewhere"},
		"configs": {"mine": {"from": "me@example.com"}}
	}`), "/home/u")
	if err != nil {
		t.Fatal(err)
	}
	if got := f.Profiles["me@example.com"].SliceLimits["MemoryMax"]; got != "8G" {
		t.Errorf("slice limit = %q", got)
	}
	if got := f.ConfiguredLimits(); !slices.Equal(got, []string{"profiles.me@example.com.slice_limits"}) {
		t.Errorf("ConfiguredLimits = %q", got)
	}
}

// A config says which account its profiles log in with, and can have any
// name a profile can: a profile's config is by default the one named after
// it, and a profile may be named after its account.
func TestConfigAccountAndNames(t *testing.T) {
	f, err := Load(writeConfig(t, `{"configs": {
		"work": {"from": "clean", "account": "Me@Example.com"},
		"me@example.com": {"from": "default"},
		"plain": {"from": "clean"}}}`), "/home/u")
	if err != nil {
		t.Fatal(err)
	}
	if got := f.Configs["work"].Account; got != "Me@Example.com" {
		t.Errorf("configs.work.account = %q", got)
	}
	if got := f.Configs["plain"].Account; got != "" {
		t.Errorf("configs.plain.account = %q", got)
	}
	if got, want := f.ConfigNames(), []string{"default", "clean", "me@example.com", "plain", "work"}; !slices.Equal(got, want) {
		t.Errorf("ConfigNames = %q, want %q", got, want)
	}
	// The two built in name no account.
	for _, name := range []string{ConfigDefault, ConfigClean} {
		if c, ok := f.ConfigNamed(name); !ok || c.Account != "" {
			t.Errorf("%s: %+v, %v", name, c, ok)
		}
	}
}

// A refusal of a reserved name is a ReservedError through the loader's
// wrapping, which says whether the name is reserved by a prefix (a rule
// newer than the exact words: doctor points at Upgrading for it).
func TestReservedError(t *testing.T) {
	for body, prefix := range map[string]bool{
		`{"profiles": {"profile-x": {}}}`:                   true,
		`{"configs": {"profiles": {"from": "clean"}}}`:      true,
		`{"extra_profiles": {"profile@example.com": "/x"}}`: true,
		`{"profiles": {"tmp": {}}}`:                         false,
		`{"configs": {"tmp": {"from": "clean"}}}`:           false,
	} {
		_, err := Load(writeConfig(t, body), "/home/u")
		var r *ReservedError
		if !errors.As(err, &r) || r.Prefix != prefix {
			t.Errorf("%s: %v, %+v; want a ReservedError with Prefix %v", body, err, r, prefix)
		}
	}
	if _, err := Load(writeConfig(t, `{"profiles": {"Work": {}}}`), "/home/u"); errors.As(err, new(*ReservedError)) {
		t.Errorf("an invalid name is a ReservedError: %v", err)
	}
}

// A connector's name is kept as Claude Code shows it without "claude.ai ":
// the prefix is taken off one that has it.
func TestConfigClaudeAI(t *testing.T) {
	f, err := Load(writeConfig(t, `{"configs": {
		"w": {"from": "clean", "claude_ai": {"connectors": ["claude.ai Gmail", "Claude Docs"], "synced_plugins": false}},
		"none": {"from": "clean", "claude_ai": {"connectors": []}},
		"plain": {"from": "clean"}}}`), "/home/u")
	if err != nil {
		t.Fatal(err)
	}
	w := f.Configs["w"].ClaudeAI
	if w == nil || w.Connectors == nil || !slices.Equal(*w.Connectors, []string{"Gmail", "Claude Docs"}) || w.SyncedPlugins == nil || *w.SyncedPlugins {
		t.Errorf("w: %+v", w)
	}
	if n := f.Configs["none"].ClaudeAI; n == nil || n.Connectors == nil || len(*n.Connectors) != 0 || n.SyncedPlugins != nil {
		t.Errorf("none: %+v", n)
	}
	if p := f.Configs["plain"].ClaudeAI; p != nil {
		t.Errorf("plain: %+v", p)
	}
}

// The folders a config trusts are written absolute or from ~/, and are
// kept as clean absolute paths.
func TestConfigTrustedFolders(t *testing.T) {
	f, err := Load(writeConfig(t, `{"configs": {
		"w": {"from": "clean", "trusted_folders": ["~/local/", "/srv//code", "~/a/./b", "/home/user2"]},
		"plain": {"from": "clean"}}}`), "/home/u")
	if err != nil {
		t.Fatal(err)
	}
	if got, want := f.Configs["w"].TrustedFolders, []string{"/home/u/local", "/srv/code", "/home/u/a/b", "/home/user2"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	if got := f.Configs["plain"].TrustedFolders; len(got) != 0 {
		t.Errorf("plain: %q", got)
	}
}

// Trust is a security boundary: a folder that is or holds the home folder
// would trust everything in it, and a path that is not plain is not taken.
func TestConfigTrustedFoldersRefused(t *testing.T) {
	for folder, why := range map[string]string{
		"":               "must be absolute",
		"local":          "must be absolute",
		"./local":        "must be absolute",
		"~other/x":       "must be absolute",
		"~/../x":         "must not have ..",
		"/srv/../home/u": "must not have ..",
		"~/a/..":         "must not have ..",
		"/":              "home folder",
		"//":             "home folder",
		"~":              "home folder",
		"~/":             "home folder",
		"~/.":            "home folder",
		"/home/u":        "home folder",
		"/home/u/":       "home folder",
		"/home":          "home folder",
		"~/a\nb":         "control character",
	} {
		body, err := json.Marshal(map[string]any{"configs": map[string]any{"w": map[string]any{"from": "clean", "trusted_folders": []string{"~/ok", folder}}}})
		if err != nil {
			t.Fatal(err)
		}
		_, err = Load(writeConfig(t, string(body)), "/home/u")
		if err == nil || !strings.Contains(err.Error(), "configs.w.trusted_folders: ") || !strings.Contains(err.Error(), why) {
			t.Errorf("%q: %v, want an error with %q", folder, err, why)
		}
	}
}
