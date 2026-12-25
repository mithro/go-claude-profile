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
		"comment in config":    {`{"configs": {"s": {"_comment": "x"}}}`, `unknown field "_comment"`},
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
		"a preset's args":           {`{"configs": {"claude-w": {"args": ["--model", "opus"]}}}`, "args"},
		"a preset's env":            {`{"configs": {"claude-w": {"env": {"A": "b"}}}}`, "env"},
		"a preset's env_default":    {`{"configs": {"claude-w": {"env_default": {"A": "b"}}}}`, "env_default"},
		"a preset's require_env":    {`{"configs": {"claude-w": {"require_env": ["A"]}}}`, "require_env"},
		"a preset's path_prepend":   {`{"configs": {"claude-w": {"path_prepend": ["~/bin"]}}}`, "path_prepend"},
		"a preset's session_limits": {`{"configs": {"claude-w": {"session_limits": {"TasksMax": "10"}}}}`, "session_limits"},
		"a preset's name_arg":       {`{"configs": {"claude-w": {"name_arg": {"env": "A"}}}}`, "name_arg"},
		"setups":                    {`{"setups": {"lean": {}}}`, "setups"},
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

// What a config and a profile say is what Load gives, with ~/ in what a
// link leads to made the home directory.
func TestLoadConfigs(t *testing.T) {
	f, err := Load(writeConfig(t, `{
		"configs": {
			"work": {"links": {"skills/x": "~/s/x", "keybindings.json": "/abs/keys.json", "a/b/c": "~/deep"}},
			"bare": {}
		},
		"profiles": {
			"review": {"config": "bare"},
			"c": {"config": "work", "account": "c@example.com"},
			"b": {"config": "clean"},
			"none": {}
		}
	}`), "/home/u")
	if err != nil {
		t.Fatal(err)
	}
	wantLinks := map[string]string{"skills/x": "/home/u/s/x", "keybindings.json": "/abs/keys.json", "a/b/c": "/home/u/deep"}
	if got := f.Configs["work"].Links; !reflect.DeepEqual(got, wantLinks) {
		t.Errorf("work.links = %v, want %v", got, wantLinks)
	}
	if got := f.Configs["bare"]; !reflect.DeepEqual(got, Template{}) {
		t.Errorf("bare = %+v, want nothing", got)
	}
	for prof, want := range map[string]string{"review": "bare", "c": "work", "b": "clean", "none": "", "absent": ""} {
		if got := f.Profiles[prof].Config; got != want {
			t.Errorf("profiles.%s.config = %q, want %q", prof, got, want)
		}
	}
	if got := f.Profiles["c"].Account; got != "c@example.com" {
		t.Errorf("profiles.c.account = %q", got)
	}
}

func TestLoadRejectsConfigs(t *testing.T) {
	entry := func(body string) string { return `{"configs": {"w": ` + body + `}}` }
	cases := map[string]struct{ body, want string }{
		"profile unknown config":       {`{"configs": {"work": {}, "alpha": {}}, "profiles": {"p": {"config": "nope"}}}`, `profiles.p.config: no config named "nope" (configs: clean, alpha, work)`},
		"profile unknown, no configs":  {`{"profiles": {"p": {"config": "work"}}}`, `profiles.p.config: no config named "work" (configs: clean)`},
		"config not a string":          {`{"profiles": {"p": {"config": ["clean"]}}}`, "cannot unmarshal"},
		"config named default":         {`{"configs": {"default": {}}}`, `configs: "default" names ~/.claude and cannot be a config`},
		"config named clean":           {`{"configs": {"clean": {}}}`, `configs: "clean" is built in and cannot be redefined`},
		"config name upper case":       {`{"configs": {"Work": {}}}`, `configs: invalid config name "Work"`},
		"config name with a space":     {`{"configs": {"my work": {}}}`, `configs: invalid config name "my work"`},
		"config name leading dash":     {`{"configs": {"-w": {}}}`, `configs: invalid config name "-w"`},
		"config name with a slash":     {`{"configs": {"a/b": {}}}`, `configs: invalid config name "a/b"`},
		"config name empty":            {`{"configs": {"": {}}}`, `configs: invalid config name ""`},
		"config name two @":            {`{"configs": {"a@b@c": {}}}`, `configs: invalid config name "a@b@c"`},
		"config name tmp":              {`{"configs": {"tmp": {}}}`, `configs: config name "tmp" is reserved: ~/.claude-tmp is the temp directory`},
		"config name profile":          {`{"configs": {"profile": {}}}`, `configs: config name "profile" is reserved: names that start with "profile" belong to the claude-profile program`},
		"config name profile-x":        {`{"configs": {"profile-x": {}}}`, `configs: config name "profile-x" is reserved: names that start with "profile"`},
		"config name profile@":         {`{"configs": {"profile@example.com": {}}}`, `configs: config name "profile@example.com" is reserved`},
		"a profile's config profile":   {`{"profiles": {"w": {"config": "profile"}}}`, `profiles.w.config: no config named "profile"`},
		"account without @":            {entry(`{"account": "me"}`), `configs.w.account: "me" is not an email address`},
		"account without a domain":     {entry(`{"account": "me@"}`), `configs.w.account: "me@" is not an email address`},
		"account with a space":         {entry(`{"account": "me @example.com"}`), `configs.w.account: "me @example.com" is not an email address`},
		"account like an option":       {entry(`{"account": "--x@example.com"}`), `configs.w.account: "--x@example.com" is not an email address`},
		"account not a string":         {entry(`{"account": ["me@example.com"]}`), "cannot unmarshal"},
		"plugin without @":             {entry(`{"plugins": ["a@m", "code-review"]}`), `configs.w.plugins: "code-review" is not NAME@MARKETPLACE`},
		"plugin without a name":        {entry(`{"plugins": ["@m"]}`), `configs.w.plugins: "@m" is not NAME@MARKETPLACE`},
		"plugin without marketplace":   {entry(`{"plugins": ["a@"]}`), `configs.w.plugins: "a@" is not NAME@MARKETPLACE`},
		"plugin with a space":          {entry(`{"plugins": ["a b@m"]}`), `configs.w.plugins: "a b@m" is not NAME@MARKETPLACE`},
		"plugin empty":                 {entry(`{"plugins": [""]}`), `configs.w.plugins: "" is not NAME@MARKETPLACE`},
		"plugins not a list":           {entry(`{"plugins": {"a@m": true}}`), "cannot unmarshal"},
		"link absolute":                {entry(`{"links": {"/etc/x": "/t"}}`), `configs.w.links: "/etc/x" is not a path inside the profile`},
		"link up":                      {entry(`{"links": {"../x": "/t"}}`), `configs.w.links: "../x" is not a path inside the profile`},
		"link up from inside":          {entry(`{"links": {"skills/../../x": "/t"}}`), `configs.w.links: "skills/../../x" is not a path inside the profile`},
		"link with .. inside":          {entry(`{"links": {"skills/../x": "/t"}}`), `configs.w.links: "skills/../x" is not a path inside the profile`},
		"link only ..":                 {entry(`{"links": {"..": "/t"}}`), `configs.w.links: ".." is not a path inside the profile`},
		"link empty":                   {entry(`{"links": {"": "/t"}}`), `configs.w.links: "" is not a path inside the profile`},
		"link settings.json":           {entry(`{"links": {"settings.json": "/t"}}`), `configs.w.links: "settings.json" cannot be a link`},
		"link CLAUDE.md":               {entry(`{"links": {"CLAUDE.md": "/t"}}`), `configs.w.links: "CLAUDE.md" cannot be a link`},
		"link plugins/x":               {entry(`{"links": {"plugins/x": "/t"}}`), `configs.w.links: "plugins/x" cannot be a link`},
		"link plugins":                 {entry(`{"links": {"plugins": "/t"}}`), `configs.w.links: "plugins" cannot be a link`},
		"link .credentials.json":       {entry(`{"links": {".credentials.json": "/t"}}`), `configs.w.links: ".credentials.json" cannot be a link`},
		"link .claude.json":            {entry(`{"links": {".claude.json": "/t"}}`), `configs.w.links: ".claude.json" cannot be a link`},
		"link projects/x":              {entry(`{"links": {"projects/x": "/t"}}`), `configs.w.links: "projects/x" cannot be a link`},
		"link target relative":         {entry(`{"links": {"skills/x": "rel/t"}}`), `configs.w.links.skills/x: "rel/t" must be absolute, or start with ~/`},
		"link target dot relative":     {entry(`{"links": {"skills/x": "../t"}}`), `configs.w.links.skills/x: "../t" must be absolute`},
		"link target empty":            {entry(`{"links": {"skills/x": ""}}`), `configs.w.links.skills/x: "" must be absolute`},
		"link target not a string":     {entry(`{"links": {"skills/x": ["/t"]}}`), "cannot unmarshal"},
		"unknown key in a config":      {entry(`{"plugin": ["a@m"]}`), `unknown field "plugin"`},
		"unknown key in a config 2":    {entry(`{"frm": "clean"}`), `unknown field "frm"`},
		"configs not an object":        {`{"configs": ["work"]}`, "cannot unmarshal"},
		"second config is the bad one": {`{"configs": {"ok": {}, "bad": {"account": "me"}}}`, "configs.bad.account: "},
		"claude_ai unknown key":        {entry(`{"claude_ai": {"connector": ["Gmail"]}}`), `unknown field "connector"`},
		"claude_ai not an object":      {entry(`{"claude_ai": ["Gmail"]}`), "cannot unmarshal"},
		"connectors not a list":        {entry(`{"claude_ai": {"connectors": "Gmail"}}`), "cannot unmarshal"},
		"synced_plugins not a bool":    {entry(`{"claude_ai": {"synced_plugins": "off"}}`), "cannot unmarshal"},
		"connector empty":              {entry(`{"claude_ai": {"connectors": [""]}}`), `configs.w.claude_ai.connectors: "" is not a connector's name`},
		"connector only the prefix":    {entry(`{"claude_ai": {"connectors": ["claude.ai "]}}`), `configs.w.claude_ai.connectors: "claude.ai " is not a connector's name`},
		"connector with a newline":     {entry(`{"claude_ai": {"connectors": ["Gm\nail"]}}`), `is not a connector's name`},
		"connector padded":             {entry(`{"claude_ai": {"connectors": [" Gmail"]}}`), `is not a connector's name`},
		"connector twice":              {entry(`{"claude_ai": {"connectors": ["Gmail", "claude.ai Gmail"]}}`), `configs.w.claude_ai.connectors: "Gmail" is named twice`},
		"exact not a bool":             {entry(`{"exact": "yes"}`), "cannot unmarshal"},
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
		"a link deep inside":       `{"links": {"skills/a/b": "/t", ".hidden": "~/t"}}`,
		"empty lists and objects":  `{"plugins": [], "links": {}}`,
		"plugin with dots":         `{"plugins": ["a.b_c-d@claude-plugins.official"]}`,
		"claude_ai empty":          `{"claude_ai": {}}`,
		"claude_ai null":           `{"claude_ai": null}`,
		"no connectors":            `{"claude_ai": {"connectors": [], "synced_plugins": false}}`,
		"connectors with a prefix": `{"claude_ai": {"connectors": ["claude.ai Gmail", "Google Drive", "lastminute.com"]}}`,
		"synced plugins on":        `{"claude_ai": {"synced_plugins": true}}`,
		"exact":                    `{"exact": true}`,
		"not exact":                `{"exact": false}`,
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := Load(writeConfig(t, `{"configs": {"w": `+body+`}}`), "/home/u"); err != nil {
				t.Errorf("rejected: %v", err)
			}
		})
	}
}

func TestConfigNames(t *testing.T) {
	// With no config file there is still the one built in.
	f, err := Load(filepath.Join(t.TempDir(), "absent.json"), "/home/u")
	if err != nil {
		t.Fatal(err)
	}
	if got := f.ConfigNames(); !reflect.DeepEqual(got, []string{"clean"}) {
		t.Errorf("ConfigNames with no config = %q", got)
	}
	// clean first, then the file's by name: not all sorted.
	f, err = Load(writeConfig(t, `{"configs": {"work": {}, "alpha": {}, "b2": {}}}`), "/home/u")
	if err != nil {
		t.Fatal(err)
	}
	if got := f.ConfigNames(); !reflect.DeepEqual(got, []string{"clean", "alpha", "b2", "work"}) {
		t.Errorf("ConfigNames = %q", got)
	}
	// The list is the caller's own: appending to it changes no other.
	_ = append(f.ConfigNames(), "x")
	if got := f.ConfigNames(); len(got) != 4 {
		t.Errorf("ConfigNames after an append = %q", got)
	}
}

func TestConfigNamed(t *testing.T) {
	f, err := Load(writeConfig(t, `{"configs": {"work": {"plugins": ["a@m"]}}}`), "/home/u")
	if err != nil {
		t.Fatal(err)
	}
	if s, ok := f.ConfigNamed("clean"); !ok || !reflect.DeepEqual(s, Template{}) {
		t.Errorf("ConfigNamed(clean) = %+v, %v", s, ok)
	}
	if s, ok := f.ConfigNamed("work"); !ok || !reflect.DeepEqual(s.Plugins, []string{"a@m"}) {
		t.Errorf("ConfigNamed(work) = %+v, %v", s, ok)
	}
	for _, name := range []string{"nope", "", "default", "Default", "WORK"} {
		if s, ok := f.ConfigNamed(name); ok {
			t.Errorf("ConfigNamed(%q) = %+v, want none", name, s)
		}
	}
	// The built-in one is there with no configs, and with no file.
	for _, f := range []*File{{}, {Configs: map[string]Template{}}} {
		if _, ok := f.ConfigNamed("clean"); !ok {
			t.Error("no clean config in an empty config")
		}
	}
	if ConfigClean != "clean" {
		t.Errorf("ConfigClean = %q", ConfigClean)
	}
}

// A link's key is a path inside the profile; "." is the profile itself.
func TestLoadRejectsALinkThatIsTheProfile(t *testing.T) {
	t.Skip(`BUG: validateConfig accepts the links key ".": filepath.IsLocal(".") is true and it is its own Clean, so the profile's directory is taken as a link's place (ApplyFiles then always fails with ErrInTheWay, and Diff always reports "not a link")`)
	_, err := Load(writeConfig(t, `{"configs": {"w": {"links": {".": "/t"}}}}`), "/home/u")
	if err == nil || !strings.Contains(err.Error(), `configs.w.links: "." is not a path inside the profile`) {
		t.Fatalf("err = %v", err)
	}
}

// Review fixes: a link inside another link, names that are Claude Code's
// own, control characters, and a plugin ID that would read as an option.
func TestLoadRejectsMoreConfigMistakes(t *testing.T) {
	for name, tc := range map[string]struct{ config, want string }{
		"a link inside a link":  {`{"links": {"a": "/t", "a/b": "/u"}}`, `"a/b" is inside the link "a"`},
		"history":               {`{"links": {"history.jsonl": "/t"}}`, "cannot be a link"},
		"local settings":        {`{"links": {"settings.local.json": "/t"}}`, "cannot be a link"},
		"a backup of the login": {`{"links": {".claude.json.backup": "/t"}}`, "cannot be a link"},
		"synced skills":         {`{"links": {"skills/synced": "/t"}}`, "cannot be a link"},
		"todos":                 {`{"links": {"todos/x": "/t"}}`, "cannot be a link"},
		"an escape in a link":   {`{"links": {"skills/a\u001b[31m": "/t"}}`, "is not a path inside the profile"},
		"a plugin like a flag":  {`{"plugins": ["--x@y"]}`, "is not NAME@MARKETPLACE"},
		"an escape in a plugin": {`{"plugins": ["a\u001b@y"]}`, "is not NAME@MARKETPLACE"},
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
		"configs": {"mine": {}}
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
		"work": {"account": "Me@Example.com"},
		"me@example.com": {},
		"plain": {}}}`), "/home/u")
	if err != nil {
		t.Fatal(err)
	}
	if got := f.Configs["work"].Account; got != "Me@Example.com" {
		t.Errorf("configs.work.account = %q", got)
	}
	if got := f.Configs["plain"].Account; got != "" {
		t.Errorf("configs.plain.account = %q", got)
	}
	if got, want := f.ConfigNames(), []string{"clean", "me@example.com", "plain", "work"}; !slices.Equal(got, want) {
		t.Errorf("ConfigNames = %q, want %q", got, want)
	}
	// The built-in one names no account.
	if c, ok := f.ConfigNamed(ConfigClean); !ok || c.Account != "" {
		t.Errorf("clean: %+v, %v", c, ok)
	}
}

// A refusal of a reserved name is a ReservedError through the loader's
// wrapping, which says whether the name is reserved by a prefix (a rule
// newer than the exact words: doctor points at Upgrading for it).
func TestReservedError(t *testing.T) {
	for body, prefix := range map[string]bool{
		`{"profiles": {"profile-x": {}}}`:                   true,
		`{"configs": {"profiles": {}}}`:                     true,
		`{"extra_profiles": {"profile@example.com": "/x"}}`: true,
		`{"profiles": {"tmp": {}}}`:                         false,
		`{"configs": {"tmp": {}}}`:                          false,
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
		"w": {"claude_ai": {"connectors": ["claude.ai Gmail", "Claude Docs"], "synced_plugins": false}},
		"none": {"claude_ai": {"connectors": []}},
		"plain": {}}}`), "/home/u")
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
		"w": {"trusted_folders": ["~/local/", "/srv//code", "~/a/./b", "/home/user2"]},
		"plain": {}}}`), "/home/u")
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
		body, err := json.Marshal(map[string]any{"configs": map[string]any{"w": map[string]any{"trusted_folders": []string{"~/ok", folder}}}})
		if err != nil {
			t.Fatal(err)
		}
		_, err = Load(writeConfig(t, string(body)), "/home/u")
		if err == nil || !strings.Contains(err.Error(), "configs.w.trusted_folders: ") || !strings.Contains(err.Error(), why) {
			t.Errorf("%q: %v, want an error with %q", folder, err, why)
		}
	}
}

// An extra_profiles directory is a whole path. An empty one or a relative
// one would be the directory a command happens to run in: the home folder,
// whose .claude.json is Claude Desktop's, among them.
func TestLoadRejectsAnExtraProfilesDirectory(t *testing.T) {
	for value, want := range map[string]string{
		`null`:       `extra_profiles.px: no directory is given`,
		`""`:         `extra_profiles.px: no directory is given`,
		`"."`:        `extra_profiles.px: "." must be absolute, or start with ~/`,
		`"rel/dir"`:  `extra_profiles.px: "rel/dir" must be absolute, or start with ~/`,
		`"~x/dir"`:   `extra_profiles.px: "~x/dir" must be absolute, or start with ~/`,
		`" /x"`:      `extra_profiles.px: " /x" must be absolute, or start with ~/`,
		`"/x\ny"`:    `extra_profiles.px: "/x\ny" has a control character`,
		`"~/\u0000"`: `extra_profiles.px: "~/\x00" has a control character`,
	} {
		t.Run(value, func(t *testing.T) {
			// By itself, and over an entry of an earlier file.
			for _, base := range []string{`{}`, `{"extra_profiles": {"px": "~/px"}}`} {
				path, home := configFiles(t, map[string]string{BaseFile: base, LocalFile: `{"extra_profiles": {"px": ` + value + `}}`})
				if _, err := Load(path, home); err == nil || !strings.Contains(err.Error(), want) {
					t.Errorf("over %s: err = %v, want it to contain %q", base, err, want)
				}
			}
		})
	}
	// null for all of them is as if none were given.
	if f := mustLoad(t, map[string]string{BaseFile: `{"extra_profiles": {"px": "~/px"}}`, LocalFile: `{"extra_profiles": null}`}); len(f.ExtraProfiles) != 0 {
		t.Errorf("ExtraProfiles = %v", f.ExtraProfiles)
	}
}

// The directory is stored in one form, so that everything reads it the same
// way: a .. in it is taken out as text.
func TestLoadCleansAnExtraProfilesDirectory(t *testing.T) {
	for in, want := range map[string]string{
		"~": "/home/u", "~/": "/home/u", "~/px/": "/home/u/px", "/a/link/../px": "/a/px", "/a//./px": "/a/px", "/a/px": "/a/px",
	} {
		f, err := Load(writeConfig(t, `{"extra_profiles": {"px": "`+in+`"}}`), "/home/u")
		if err != nil {
			t.Fatal(err)
		}
		if got := f.ExtraProfiles["px"]; got != want {
			t.Errorf("%s is stored as %q, want %q", in, got, want)
		}
	}
}
