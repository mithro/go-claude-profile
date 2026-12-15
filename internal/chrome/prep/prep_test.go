package prep

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"
)

const (
	me     = "me@example.invalid"
	secret = "SECRET-TOKEN-VALUE"
)

func writeJSONT(t *testing.T, path string, v any) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(v)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func readJSONT(t *testing.T, path string) Obj {
	t.Helper()
	o, ok, err := readJSON(path)
	if err != nil || !ok {
		t.Fatalf("%s: %v %v", path, ok, err)
	}
	return o
}

// userChrome writes a fake user Chrome with profiles dir -> (name, Local
// State user_name, primary email in Preferences).
func userChrome(t *testing.T, root string, profiles map[string][3]string) string {
	t.Helper()
	dir := filepath.Join(root, "chrome")
	cache := Obj{}
	for d, p := range profiles {
		cache[d] = Obj{"name": p[0], "user_name": p[1]}
		path := filepath.Join(dir, d)
		os.MkdirAll(filepath.Join(path, "Extensions", ClaudeExt), 0o755)
		prefs := Obj{"account_info": []any{Obj{"account_id": "9", "gaia": "9", "email": "other@example.invalid"}}}
		if p[2] != "" {
			prefs["account_info"] = append(prefs["account_info"].([]any), Obj{"account_id": "1", "gaia": "1", "email": p[2]})
			prefs["google"] = Obj{"services": Obj{"account_id": "1"}}
		}
		writeJSONT(t, filepath.Join(path, "Preferences"), prefs)
	}
	writeJSONT(t, filepath.Join(dir, "Local State"), Obj{"profile": Obj{"info_cache": cache}})
	return dir
}

func pick(t *testing.T, dir, account string) (UserProfile, bool, error) {
	ps, err := UserProfiles(dir)
	if err != nil {
		t.Fatal(err)
	}
	return Pick(account, ps)
}

// Ported from test_nested_chrome.py's Pick tests.
func TestPick(t *testing.T) {
	tests := []struct {
		name     string
		profiles map[string][3]string
		account  string
		want     string // "" none, "!" ambiguous
	}{
		{"signed in profile wins over name", map[string][3]string{"A": {"work", me, me}, "B": {me, "", ""}}, me, "A"},
		{"name used when nothing signed in", map[string][3]string{"A": {"x", "other@example.invalid", ""}, "B": {strings.ToUpper(me), "", ""}}, me, "B"},
		{"name of a profile signed in as someone else is refused", map[string][3]string{"A": {me, "other@example.invalid", "other@example.invalid"}}, me, ""},
		{"account read from Preferences", map[string][3]string{"A": {"work", "", me}, "B": {me, "", ""}}, me, "A"},
		{"secondary Google account is not the profile's account", map[string][3]string{"A": {"work", "", ""}}, "other@example.invalid", ""},
		{"ambiguous", map[string][3]string{"A": {"a", me, ""}, "B": {"b", me, ""}}, me, "!"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := userChrome(t, t.TempDir(), tc.profiles)
			p, ok, err := pick(t, dir, tc.account)
			switch tc.want {
			case "!":
				if err == nil || !strings.Contains(err.Error(), "2 Chrome profiles") {
					t.Errorf("got %+v %v %v", p, ok, err)
				}
			case "":
				if ok || err != nil {
					t.Errorf("got %+v %v %v", p, ok, err)
				}
			default:
				if !ok || err != nil || p.Dir != tc.want {
					t.Errorf("got %+v %v %v", p, ok, err)
				}
			}
		})
	}
	t.Run("account from Preferences is reported", func(t *testing.T) {
		dir := userChrome(t, t.TempDir(), map[string][3]string{"A": {"work", "", me}})
		if p, _, _ := pick(t, dir, me); p.ChromeAccount != me {
			t.Errorf("%+v", p)
		}
	})
	t.Run("no Preferences file", func(t *testing.T) {
		dir := userChrome(t, t.TempDir(), map[string][3]string{"A": {me, "", ""}})
		os.Remove(filepath.Join(dir, "A", "Preferences"))
		if p, ok, _ := pick(t, dir, me); !ok || p.Dir != "A" {
			t.Errorf("%+v", p)
		}
	})
}

func TestClaudeExtState(t *testing.T) {
	for reasons, want := range map[string]string{"[]": "yes", "[1]": "disabled"} {
		dir := userChrome(t, t.TempDir(), map[string][3]string{"A": {me, "", ""}})
		var r []any
		json.Unmarshal([]byte(reasons), &r)
		writeJSONT(t, filepath.Join(dir, "A", "Preferences"), Obj{"extensions": Obj{"settings": Obj{ClaudeExt: Obj{"disable_reasons": r}}}})
		ps, _ := UserProfiles(dir)
		if ps[0].ClaudeExt != want {
			t.Errorf("%s: %s", reasons, ps[0].ClaudeExt)
		}
	}
}

// installWorld is ensure_claude_ext's setting: profile A of the user's
// Chrome as the possible donor, and a build directory.
type installWorld struct {
	t                   *testing.T
	chrome, donor, dest string
	build               string
}

func newInstallWorld(t *testing.T) *installWorld {
	root := t.TempDir()
	w := &installWorld{t: t, chrome: userChrome(t, root, map[string][3]string{"A": {"donor", "", ""}})}
	w.donor = filepath.Join(w.chrome, "A")
	ext := filepath.Join(w.donor, "Extensions", ClaudeExt, "1.0_0")
	writeJSONT(t, filepath.Join(ext, "manifest.json"), Obj{"version": "1.0"})
	data := filepath.Join(w.donor, "Local Extension Settings", ClaudeExt)
	os.MkdirAll(data, 0o755)
	os.WriteFile(filepath.Join(data, "x"), []byte(secret), 0o644)
	w.entry(w.donor, Obj{"path": ClaudeExt + "/1.0_0", "disable_reasons": []any{}, "location": 1,
		"serviceworkerevents": []any{"x"}, "preferences": Obj{"a": secret}})
	w.build = filepath.Join(root, "build")
	w.dest = filepath.Join(w.build, "Default")
	os.MkdirAll(w.dest, 0o755)
	return w
}

func (w *installWorld) entry(path string, value Obj) {
	writeJSONT(w.t, filepath.Join(path, "Preferences"), Obj{
		"extensions": Obj{"settings": Obj{ClaudeExt: value}},
		"protection": Obj{"macs": Obj{"extensions": Obj{"settings": Obj{ClaudeExt: "m", "other": "m"}}}}})
}

func (w *installWorld) ensure() string {
	warn, err := EnsureClaudeExt(w.build, w.chrome)
	if err != nil {
		w.t.Fatal(err)
	}
	return strings.Join(warn, "\n")
}

func (w *installWorld) prefs() Obj { return readJSONT(w.t, filepath.Join(w.dest, "Preferences")) }

func (w *installWorld) result() Obj { return get(w.prefs(), "extensions", "settings", ClaudeExt) }

func (w *installWorld) have(reasons ...any) {
	os.MkdirAll(filepath.Join(w.dest, "Extensions", ClaudeExt, "1.0_0"), 0o755)
	if reasons == nil {
		reasons = []any{}
	}
	w.entry(w.dest, Obj{"path": "mine", "disable_reasons": reasons})
}

func reasonsOf(e Obj) string { b, _ := json.Marshal(e["disable_reasons"]); return string(b) }

func TestInstallExtension(t *testing.T) {
	t.Run("user-disabled is enabled", func(t *testing.T) {
		w := newInstallWorld(t)
		w.have(1)
		w.ensure()
		if r := w.result(); str(r, "path") != "mine" || reasonsOf(r) != "[]" || len(r) != 2 {
			t.Errorf("%v", r)
		}
	})
	t.Run("integrity hash of the changed entry dropped, others kept", func(t *testing.T) {
		w := newInstallWorld(t)
		w.have(1)
		w.ensure()
		if m := get(w.prefs(), "protection", "macs", "extensions", "settings"); !reflect.DeepEqual(m, Obj{"other": "m"}) {
			t.Errorf("%v", m)
		}
	})
	t.Run("Chrome's own disable reasons kept and reported", func(t *testing.T) {
		w := newInstallWorld(t)
		w.have(1, 2)
		warn := w.ensure()
		if reasonsOf(w.result()) != "[2]" || !strings.Contains(warn, "2") {
			t.Errorf("%v %q", w.result(), warn)
		}
	})
	t.Run("missing is installed, enabled, from the donor", func(t *testing.T) {
		w := newInstallWorld(t)
		if warn := w.ensure(); warn != "" {
			t.Error(warn)
		}
		if reasonsOf(w.result()) != "[]" {
			t.Errorf("%v", w.result())
		}
		if _, err := os.Stat(filepath.Join(w.dest, "Extensions", ClaudeExt, "1.0_0", "manifest.json")); err != nil {
			t.Error(err)
		}
	})
	t.Run("donor's login and runtime state not copied", func(t *testing.T) {
		w := newInstallWorld(t)
		w.ensure()
		if _, err := os.Stat(filepath.Join(w.dest, "Local Extension Settings")); err == nil {
			t.Error("extension storage copied")
		}
		b, _ := json.Marshal(w.prefs())
		if bytes.Contains(b, []byte(secret)) || w.result()["serviceworkerevents"] != nil {
			t.Errorf("%s", b)
		}
	})
	t.Run("donor disabled by the user still serves", func(t *testing.T) {
		w := newInstallWorld(t)
		w.entry(w.donor, Obj{"path": ClaudeExt + "/1.0_0", "disable_reasons": []any{1}})
		w.ensure()
		if reasonsOf(w.result()) != "[]" {
			t.Errorf("%v", w.result())
		}
	})
	t.Run("donor disabled by Chrome is not used", func(t *testing.T) {
		w := newInstallWorld(t)
		w.entry(w.donor, Obj{"path": ClaudeExt + "/1.0_0", "disable_reasons": []any{1024}})
		if !strings.Contains(w.ensure(), "Web Store") {
			t.Error("no warning")
		}
		if _, err := os.Stat(filepath.Join(w.dest, "Extensions")); err == nil {
			t.Error("installed")
		}
	})
	t.Run("a path outside the extension dir is not copied", func(t *testing.T) {
		w := newInstallWorld(t)
		w.entry(w.donor, Obj{"path": "../../elsewhere", "disable_reasons": []any{}})
		if !strings.Contains(w.ensure(), "Web Store") {
			t.Error("no warning")
		}
	})
	t.Run("no Chrome profiles at all", func(t *testing.T) {
		w := newInstallWorld(t)
		os.Remove(filepath.Join(w.chrome, "Local State"))
		if !strings.Contains(w.ensure(), "Web Store") {
			t.Error("no warning")
		}
	})
}

func listDir(t *testing.T, dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	sort.Strings(out)
	return out
}

func TestPruneExtensions(t *testing.T) {
	t.Run("the copy does not take the extension's device ID and login", func(t *testing.T) {
		build := t.TempDir()
		d := filepath.Join(build, "Default")
		tm := "dhdgffkkebhmkfjojejmpbldmpobfkfo"
		for _, p := range [][2]string{{"Local Extension Settings", ClaudeExt},
			{"IndexedDB", "chrome-extension_" + ClaudeExt + "_0.indexeddb.leveldb"}, {"Local Extension Settings", tm}} {
			os.MkdirAll(filepath.Join(d, p[0], p[1]), 0o755)
		}
		writeJSONT(t, filepath.Join(d, "Preferences"), Obj{"extensions": Obj{"settings": Obj{ClaudeExt: Obj{"location": 1}, tm: Obj{"location": 1}}}})
		if err := PruneExtensions(build); err != nil {
			t.Fatal(err)
		}
		if got := listDir(t, filepath.Join(d, "Local Extension Settings")); !reflect.DeepEqual(got, []string{tm}) {
			t.Errorf("%v", got)
		}
		if got := listDir(t, filepath.Join(d, "IndexedDB")); len(got) != 0 {
			t.Errorf("%v", got)
		}
	})
	t.Run("only whitelisted and component extensions kept", func(t *testing.T) {
		build := t.TempDir()
		d := filepath.Join(build, "Default")
		other, comp, dead, loose := strings.Repeat("o", 32), strings.Repeat("c", 32), strings.Repeat("d", 32), strings.Repeat("l", 32)
		keep := []string{ClaudeExt, "dhdgffkkebhmkfjojejmpbldmpobfkfo", "ddkjiahejlhfcafbddmgiahcphecmpfh"}
		settings := Obj{other: Obj{"location": 1}, comp: Obj{"location": 5}, dead: Obj{},
			strings.Repeat("u", 32): Obj{"location": 4}, strings.Repeat("e", 32): Obj{"location": 6}}
		for _, k := range keep {
			settings[k] = Obj{"location": 1}
		}
		for _, i := range append(slices.Clone(keep), other, comp, loose) {
			for _, sub := range []string{"Extensions", "Local Extension Settings", "Managed Extension Settings"} {
				os.MkdirAll(filepath.Join(d, sub, i), 0o755)
			}
			os.MkdirAll(filepath.Join(d, "IndexedDB", "chrome-extension_"+i+"_0.indexeddb.leveldb"), 0o755)
		}
		os.MkdirAll(filepath.Join(d, "Extensions", "Temp"), 0o755)
		os.MkdirAll(filepath.Join(d, "IndexedDB", "https_site_0.indexeddb.leveldb"), 0o755)
		macs := Obj{}
		for i := range settings {
			macs[i] = "m"
		}
		writeJSONT(t, filepath.Join(d, "Preferences"), Obj{"extensions": Obj{"settings": settings},
			"protection": Obj{"macs": Obj{"extensions": Obj{"settings": macs}}}})
		if err := PruneExtensions(build); err != nil {
			t.Fatal(err)
		}
		want := append(slices.Clone(keep), comp)
		sort.Strings(want)
		keys := func(o Obj) []string {
			var out []string
			for k := range o {
				out = append(out, k)
			}
			sort.Strings(out)
			return out
		}
		prefs := readJSONT(t, filepath.Join(d, "Preferences"))
		if got := keys(get(prefs, "extensions", "settings")); !reflect.DeepEqual(got, want) {
			t.Errorf("settings %v", got)
		}
		if got := keys(get(prefs, "protection", "macs", "extensions", "settings")); !reflect.DeepEqual(got, want) {
			t.Errorf("macs %v", got)
		}
		noClaude := slices.DeleteFunc(slices.Clone(want), func(s string) bool { return s == ClaudeExt })
		for _, sub := range []string{"Local Extension Settings", "Managed Extension Settings"} {
			if got := listDir(t, filepath.Join(d, sub)); !reflect.DeepEqual(got, noClaude) {
				t.Errorf("%s %v", sub, got)
			}
		}
		if got := slices.DeleteFunc(listDir(t, filepath.Join(d, "Extensions")), func(s string) bool { return s == "Temp" }); !reflect.DeepEqual(got, want) {
			t.Errorf("Extensions %v", got)
		}
		wantIDB := []string{"https_site_0.indexeddb.leveldb"}
		for _, i := range noClaude {
			wantIDB = append(wantIDB, "chrome-extension_"+i+"_0.indexeddb.leveldb")
		}
		sort.Strings(wantIDB)
		if got := listDir(t, filepath.Join(d, "IndexedDB")); !reflect.DeepEqual(got, wantIDB) {
			t.Errorf("IndexedDB %v", got)
		}
	})
}

func TestHardenPrefs(t *testing.T) {
	t.Run("every start drops tabs and crash state", func(t *testing.T) {
		dir := t.TempDir()
		d := filepath.Join(dir, "Default")
		for _, s := range []string{"Sessions", "Sessions_Encrypted"} {
			os.MkdirAll(filepath.Join(d, s), 0o755)
			os.WriteFile(filepath.Join(d, s, "Tabs_1"), []byte("x"), 0o644)
		}
		writeJSONT(t, filepath.Join(d, "Preferences"), Obj{"profile": Obj{"exit_type": "Crashed"},
			"pinned_tabs": []any{Obj{"url": "https://mail.example/"}}, "session": Obj{"startup_urls": []any{"https://chat.example/"}}})
		if err := DropSession(dir); err != nil {
			t.Fatal(err)
		}
		if err := HardenPrefs(dir, dir, Purpose{}, nil); err != nil {
			t.Fatal(err)
		}
		for _, n := range listDir(t, d) {
			if strings.HasPrefix(n, "Sessions") {
				t.Errorf("%s left", n)
			}
		}
		p := readJSONT(t, filepath.Join(d, "Preferences"))
		if str(get(p, "profile"), "exit_type") != "Normal" || len(p["pinned_tabs"].([]any)) != 0 ||
			len(get(p, "session")["startup_urls"].([]any)) != 0 {
			t.Errorf("%v", p)
		}
	})
	prefs := func(t *testing.T, purpose string, seed *SeedColour) Obj {
		dir := t.TempDir()
		os.MkdirAll(filepath.Join(dir, "Default"), 0o755)
		if err := HardenPrefs(dir, dir, Purpose{Name: purpose}, seed); err != nil {
			t.Fatal(err)
		}
		return readJSONT(t, filepath.Join(dir, "Default", "Preferences"))
	}
	t.Run("purpose keeps session cookies and saved passwords", func(t *testing.T) {
		p := prefs(t, "discord", nil)
		if num(get(p, "session")["restore_on_startup"]) != "1" || p["credentials_enable_service"] != true ||
			get(p, "profile")["name"] != nil { // SetProfileName names it
			t.Errorf("%v", p)
		}
	})
	t.Run("purpose: autofill, translate and suggestions off", func(t *testing.T) {
		p := prefs(t, "discord", nil)
		for _, k := range [][2]string{{"autofill", "profile_enabled"}, {"autofill", "credit_card_enabled"},
			{"translate", "enabled"}, {"search", "suggest_enabled"}} {
			if get(p, k[0])[k[1]] != false {
				t.Errorf("%v", k)
			}
		}
	})
	t.Run("seed colour only when asked", func(t *testing.T) {
		p := prefs(t, "d", &SeedColour{Hex: "#5865F2"})
		if num(get(p, "browser", "theme")["user_color2"]) != "-10983950" {
			t.Errorf("%v", get(p, "browser", "theme"))
		}
		if get(prefs(t, "d", nil), "browser", "theme") != nil {
			t.Error("theme written without being asked")
		}
	})
	t.Run("account Chromes keep the defaults", func(t *testing.T) {
		p := prefs(t, "", nil)
		if num(get(p, "session")["restore_on_startup"]) != "5" || p["credentials_enable_service"] != nil {
			t.Errorf("%v", p)
		}
		if get(p, "signin")["allowed"] != false || get(p, "download")["prompt_for_download"] != false {
			t.Errorf("%v", p)
		}
	})
}

func TestChromeArgs(t *testing.T) {
	args := ChromeArgs("/d", 10, 10, nil, false)
	for _, f := range []string{"--hide-crash-restore-bubble", "--disable-default-apps", "--disable-sync",
		"--allow-browser-signin=false", "--user-data-dir=/d"} {
		if !slices.Contains(args, f) {
			t.Errorf("no %s", f)
		}
	}
	for _, a := range args {
		if !strings.HasPrefix(a, "-") {
			t.Errorf("opens a page: %s", a)
		}
		if strings.Contains(a, "remote-debugging") || strings.Contains(a, "automation") || strings.Contains(a, "proxy") {
			t.Errorf("%s", a)
		}
	}
	limited := ChromeArgs("/d", 1, 1, []string{"discord.com"}, false)
	if !slices.Contains(limited, "--proxy-server=socks5://127.0.0.1:9") {
		t.Errorf("%v", limited)
	}
	var allowed []string
	for _, a := range limited {
		if v, ok := strings.CutPrefix(a, "--proxy-bypass-list="); ok {
			allowed = strings.Split(v, ";")
		}
	}
	for _, h := range []string{"<-loopback>", "discord.com", "*.discord.com", "claude.ai", "*.anthropic.com", "*.claudeusercontent.com"} {
		if !slices.Contains(allowed, h) {
			t.Errorf("%s not allowed", h)
		}
	}
	if slices.Contains(allowed, "*.google.com") {
		t.Error("google.com allowed")
	}
}

func TestWrongSetup(t *testing.T) {
	right := append([]string{"google-chrome"}, ChromeArgs("/d", 5, 5, nil, false)...)
	if why := WrongSetup(right, "/d", nil, false); why != "" {
		t.Errorf("right: %s", why)
	}
	drop := slices.DeleteFunc(slices.Clone(right), func(s string) bool { return s == "--disable-sync" })
	if why := WrongSetup(drop, "/d", nil, false); !strings.Contains(why, "without --disable-sync") {
		t.Errorf("drop: %s", why)
	}
	if why := WrongSetup(append(slices.Clone(right), "--enable-automation"), "/d", nil, false); !strings.Contains(why, "with --enable-automation") {
		t.Errorf("automation: %s", why)
	}
	if why := WrongSetup(append(slices.Clone(right), "--remote-debugging-port=0"), "/d", nil, false); !strings.Contains(why, "remote-debugging") {
		t.Errorf("cdp: %s", why)
	}
	// A Chrome running without its host limit, or with one it should not
	// have (the config changed while it ran).
	if why := WrongSetup(right, "/d", []string{"discord.com"}, false); !strings.Contains(why, "proxy") {
		t.Errorf("no limit: %s", why)
	}
	limited := append([]string{"google-chrome"}, ChromeArgs("/d", 5, 5, []string{"discord.com"}, false)...)
	if why := WrongSetup(limited, "/d", nil, false); !strings.Contains(why, "proxy") {
		t.Errorf("stale limit: %s", why)
	}
	if why := WrongSetup(limited, "/d", []string{"discord.com"}, false); why != "" {
		t.Errorf("limited: %s", why)
	}
}

// sqlite3 is the real SQL runner, for the scrub tests.
func sqlite3(t *testing.T) SQL {
	path, err := exec.LookPath("sqlite3")
	if err != nil {
		t.Skip("no sqlite3")
	}
	return func(db, script string) (string, error) {
		var out, errb bytes.Buffer
		cmd := exec.Command(path, "-init", os.DevNull, "-bail", db)
		cmd.Stdin = strings.NewReader(script)
		cmd.Stdout, cmd.Stderr = &out, &errb
		if err := cmd.Run(); err != nil {
			return "", errors.New(strings.TrimSpace(errb.String()))
		}
		return out.String(), nil
	}
}

type scrubWorld struct {
	t          *testing.T
	sql        SQL
	src, build string
}

func newScrubWorld(t *testing.T) *scrubWorld {
	w := &scrubWorld{t: t, sql: sqlite3(t)}
	root := t.TempDir()
	chrome := userChrome(t, root, map[string][3]string{"A": {"work", me, me}})
	w.src = filepath.Join(chrome, "A")
	for _, f := range []string{"Sync Data", "GCM Store", "Accounts", "Sync Extension Settings"} {
		os.MkdirAll(filepath.Join(w.src, f), 0o755)
		os.WriteFile(filepath.Join(w.src, f, "x"), []byte(secret), 0o644)
	}
	for _, f := range []string{".com.google.Chrome.Preferences.abc123", "trusted_vault.pb", "Login Data For Account",
		"Account Web Data", "passkey_enclave_state", "Google Profile Picture.png"} {
		os.WriteFile(filepath.Join(w.src, f), []byte(secret), 0o644)
	}
	prefs := readJSONT(t, filepath.Join(w.src, "Preferences"))
	extra := Obj{"keep": Obj{"me": 1}, "sync": Obj{"gaia_id": secret}, "gcm": Obj{"a": secret},
		"account_values": Obj{"a": secret}, "gaia_cookie": Obj{"a": secret}, "signin": Obj{"accounts_metadata_dict": Obj{"1": secret}}}
	for k, v := range extra {
		prefs[k] = v
	}
	writeJSONT(t, filepath.Join(w.src, "Preferences"), prefs)
	for _, f := range []string{"Bookmarks", "Bookmarks.bak"} {
		writeJSONT(t, filepath.Join(w.src, f), Obj{"roots": Obj{"a": 1}, "sync_metadata": secret})
	}
	w.db("Web Data", "token_service", "autofill_sync_metadata", "keywords")
	w.db("Login Data", "sync_entities_metadata", "sync_model_metadata", "logins")
	w.db("Cookies", "cookies")
	w.build = filepath.Join(root, "build")
	return w
}

func (w *scrubWorld) db(name string, tables ...string) {
	script := ""
	for _, tb := range tables {
		v := secret
		if tb == "keywords" || tb == "logins" || tb == "cookies" {
			v = "keep"
		}
		script += "create table " + tb + " (v); insert into " + tb + " values ('" + v + "');\n"
	}
	if _, err := w.sql(filepath.Join(w.src, name), script); err != nil {
		w.t.Fatal(err)
	}
}

func (w *scrubWorld) make() (string, error) {
	os.MkdirAll(w.build, 0o700)
	if _, err := CopyProfile(w.src, w.build, w.sql); err != nil {
		return "", err
	}
	if err := ScrubIdentity(w.build, w.sql); err != nil {
		return "", err
	}
	return filepath.Join(w.build, "Default"), HardenPrefs(w.build, w.build, Purpose{}, nil)
}

func snapshot(t *testing.T, dir string) map[string]string {
	out := map[string]string{}
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			b, _ := os.ReadFile(p)
			out[p] = string(b)
		}
		return nil
	})
	return out
}

func TestScrub(t *testing.T) {
	t.Run("no identity bytes left anywhere", func(t *testing.T) {
		w := newScrubWorld(t)
		d, err := w.make()
		if err != nil {
			t.Fatal(err)
		}
		for p, body := range snapshot(t, d) {
			if strings.Contains(body, secret) {
				t.Errorf("%s holds the secret", p)
			}
			if filepath.Base(p) == "Preferences" && strings.Contains(body, me) {
				t.Errorf("%s names the account", p)
			}
		}
	})
	t.Run("site data kept", func(t *testing.T) {
		w := newScrubWorld(t)
		d, err := w.make()
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range [][2]string{{"Web Data", "keywords"}, {"Login Data", "logins"}, {"Cookies", "cookies"}} {
			out, err := w.sql(filepath.Join(d, f[0]), "select v from "+f[1]+";")
			if err != nil || strings.TrimSpace(out) != "keep" {
				t.Errorf("%s: %q %v", f[0], out, err)
			}
		}
		p := readJSONT(t, filepath.Join(d, "Preferences"))
		if !reflect.DeepEqual(p["signin"], Obj{"allowed": false, "allowed_on_next_startup": false}) || num(get(p, "keep")["me"]) != "1" {
			t.Errorf("%v", p)
		}
		if b := readJSONT(t, filepath.Join(d, "Bookmarks")); num(get(b, "roots")["a"]) != "1" {
			t.Errorf("%v", b)
		}
	})
	t.Run("source untouched", func(t *testing.T) {
		w := newScrubWorld(t)
		before := snapshot(t, w.src)
		if _, err := w.make(); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(snapshot(t, w.src), before) {
			t.Error("source changed")
		}
	})
	t.Run("unreadable database aborts", func(t *testing.T) {
		w := newScrubWorld(t)
		os.WriteFile(filepath.Join(w.src, "Web Data"), []byte(strings.Repeat("not a database", 200)), 0o644)
		if _, err := w.make(); err == nil || !strings.Contains(err.Error(), "Web Data") {
			t.Errorf("%v", err)
		}
	})
	t.Run("corrupt Preferences aborts", func(t *testing.T) {
		w := newScrubWorld(t)
		os.WriteFile(filepath.Join(w.src, "Preferences"), []byte("{"), 0o644)
		if _, err := w.make(); err == nil {
			t.Error("no error")
		}
	})
}

// A Chrome opens its home only when started, so a home changed in
// config.json while it runs is reported, not taken for a wrong setup.
func TestHomeChanged(t *testing.T) {
	args := func(home string) []string {
		a := append([]string{"google-chrome"}, ChromeArgs("/d", 5, 5, nil, false)...)
		if home != "" {
			a = append(a, home)
		}
		return a
	}
	for _, tc := range []struct {
		running, now, old string
		changed           bool
	}{
		{"", "", "", false},
		{"https://a.example.com/", "https://a.example.com/", "https://a.example.com/", false},
		{"https://a.example.com/", "https://b.example.com/", "https://a.example.com/", true},
		{"", "https://b.example.com/", "", true},
		{"https://a.example.com/", "", "https://a.example.com/", true},
		// As config.json accepts a home: a space in it, any case of scheme.
		{"https://a.example.com/a b", "https://a.example.com/a b", "https://a.example.com/a b", false},
		{"https://a.example.com/?q=x y", "https://a.example.com/?q=x", "https://a.example.com/?q=x y", true},
		{"HTTPS://a.example.com/", "HTTPS://a.example.com/", "HTTPS://a.example.com/", false},
		{"HTTPS://a.example.com/", "https://a.example.com/", "HTTPS://a.example.com/", true},
		{"https://a.example.com/?u=https://b.example.com/", "https://a.example.com/?u=https://b.example.com/", "https://a.example.com/?u=https://b.example.com/", false},
	} {
		old, changed := HomeChanged(args(tc.running), tc.now)
		if old != tc.old || changed != tc.changed {
			t.Errorf("%+v: %q %v", tc, old, changed)
		}
		// As /proc shows a running Chrome: one string, spaces between.
		line := strings.Join(args(tc.running), " ")
		old, changed = HomeChanged([]string{line}, tc.now)
		if old != tc.old || changed != tc.changed {
			t.Errorf("%+v, in one string: %q %v", tc, old, changed)
		}
		// A switch Chrome added after the home is not part of it.
		old, changed = HomeChanged([]string{line + " --flag-switches-begin --flag-switches-end"}, tc.now)
		if old != tc.old || changed != tc.changed {
			t.Errorf("%+v, with switches after it: %q %v", tc, old, changed)
		}
	}
}

// Symbolic links are copied only when they stay inside the profile: one
// pointing out of it would let the copy reach (and Chrome write through
// it into) files that are not the profile's.
func TestCopyProfileSymlinks(t *testing.T) {
	root := t.TempDir()
	src, build := filepath.Join(root, "Profile"), filepath.Join(root, "build")
	os.MkdirAll(filepath.Join(src, "sub"), 0o700)
	os.MkdirAll(build, 0o700)
	os.WriteFile(filepath.Join(src, "Preferences"), []byte("{}"), 0o600)
	os.Symlink("Preferences", filepath.Join(src, "inside"))
	os.Symlink("../Preferences", filepath.Join(src, "sub", "inside-up"))
	os.Symlink("../outside", filepath.Join(src, "out-relative"))
	os.Symlink(filepath.Join(root, "outside"), filepath.Join(src, "out-absolute"))
	os.Symlink("../../outside", filepath.Join(src, "sub", "out-deep"))
	r, err := CopyProfile(src, build, noSQL)
	if err != nil {
		t.Fatal(err)
	}
	skipped := r.Skipped
	d := filepath.Join(build, "Default")
	for _, kept := range []string{"inside", "sub/inside-up"} {
		if _, err := os.Lstat(filepath.Join(d, kept)); err != nil {
			t.Errorf("%s not copied", kept)
		}
	}
	slices.Sort(skipped)
	if !slices.Equal(skipped, []string{"out-absolute", "out-relative", "sub/out-deep"}) {
		t.Errorf("skipped %v", skipped)
	}
	for _, s := range skipped {
		if _, err := os.Lstat(filepath.Join(d, s)); err == nil {
			t.Errorf("%s copied", s)
		}
	}
}

func TestWrongSetupCDP(t *testing.T) {
	cdp := append([]string{"google-chrome"}, ChromeArgs("/d", 5, 5, nil, true)...)
	if !slices.Contains(cdp, "--remote-debugging-pipe") {
		t.Fatalf("cdp args: %q", cdp)
	}
	if why := WrongSetup(cdp, "/d", nil, true); why != "" {
		t.Errorf("cdp: %s", why)
	}
	plain := append([]string{"google-chrome"}, ChromeArgs("/d", 5, 5, nil, false)...)
	if why := WrongSetup(plain, "/d", nil, true); !strings.Contains(why, "without --remote-debugging-pipe") {
		t.Errorf("cdp wanted: %s", why)
	}
	if why := WrongSetup(cdp, "/d", nil, false); !strings.Contains(why, "with --remote-debugging-pipe") {
		t.Errorf("cdp not wanted: %s", why)
	}
	if why := WrongSetup(append(slices.Clone(cdp), "--remote-debugging-port=0"), "/d", nil, true); !strings.Contains(why, "with --remote-debugging-port=0") {
		t.Errorf("port: %s", why)
	}
}
