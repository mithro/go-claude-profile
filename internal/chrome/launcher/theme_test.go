package launcher

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mithro/go-claude-profile/internal/chrome/state"
	"github.com/mithro/go-claude-profile/internal/chrome/sys"
	"github.com/mithro/go-claude-profile/internal/chrome/theme"
	"github.com/mithro/go-claude-profile/internal/colour"
	"github.com/mithro/go-claude-profile/internal/config"
)

type themePrefs struct {
	Extensions struct {
		Settings map[string]map[string]any `json:"settings"`
		Theme    map[string]any            `json:"theme"`
	} `json:"extensions"`
	Browser struct {
		Theme map[string]any `json:"theme"`
	} `json:"browser"`
}

func (w *world) themePrefs(name string) themePrefs {
	w.t.Helper()
	var p themePrefs
	data, err := os.ReadFile(filepath.Join(w.chrome(name).Dest, "Default", "Preferences"))
	if err != nil {
		w.t.Fatal(err)
	}
	if err := json.Unmarshal(data, &p); err != nil {
		w.t.Fatal(err)
	}
	return p
}

// installed checks that name's profile has the theme in dir registered as
// loaded unpacked, and names it as the theme in use.
func (w *world) installed(name, dir string) {
	w.t.Helper()
	path, id, err := theme.Resolve(dir)
	if err != nil {
		w.t.Fatal(err)
	}
	if !exists(filepath.Join(dir, "manifest.json")) {
		w.t.Errorf("no manifest in %s", dir)
	}
	p := w.themePrefs(name)
	if e := p.Extensions.Settings[id]; e["location"] != float64(4) || e["path"] != path {
		w.t.Errorf("%s: registration %v, want location 4 and path %s", name, e, path)
	}
	if p.Extensions.Theme["id"] != id {
		w.t.Errorf("%s: theme in use %v, want %s", name, p.Extensions.Theme, id)
	}
}

func (w *world) accountTheme() string {
	return filepath.Join(w.l.Paths.ThemesDir(), "a-example-com")
}

func (w *world) status(name string) string {
	w.out.Reset()
	if err := w.l.Status(name); err != nil {
		w.t.Fatal(err)
	}
	return w.out.String()
}

// userProfile gives the user's own Chrome a profile of the session's
// account, which names a Web Store theme.
func (w *world) userProfile() {
	chrome := w.l.Paths.UserChromeDir()
	os.MkdirAll(filepath.Join(chrome, "Default"), 0o700)
	os.WriteFile(filepath.Join(chrome, "Local State"), []byte(`{"profile":{"info_cache":{"Default":{"name":"P","user_name":"a@example.com"}}}}`), 0o600)
	os.WriteFile(filepath.Join(chrome, "Default", "Preferences"), []byte(`{"account_info":[{"account_id":"1","email":"a@example.com"}],`+
		`"google":{"services":{"account_id":"1"}},"extensions":{"theme":{"id":"cngkcldnnppckgbmndaccoffaikjbemc","pack":"/x/3_0"},`+
		`"settings":{"cngkcldnnppckgbmndaccoffaikjbemc":{"location":1,"path":"cngkcldnnppckgbmndaccoffaikjbemc/3_0"}}}}`), 0o600)
}

// start installs the theme in every profile it prepares: nothing is left
// to do by hand in chrome://extensions.
func TestStartInstallsTheTheme(t *testing.T) {
	t.Run("an account Chrome made empty", func(t *testing.T) {
		w := newWorld(t)
		w.loggedIn["work"] = true
		if err := w.start("work", CreateOptions{Fresh: true}); err != nil {
			t.Fatal(err)
		}
		w.installed("work", w.accountTheme())
		if !strings.Contains(w.out.String(), "theme: ok") || strings.Contains(w.err.String(), "theme") {
			t.Errorf("out %s\nerr %s", w.out.String(), w.err.String())
		}
	})
	t.Run("an account Chrome copied from the user's profile, which used another theme", func(t *testing.T) {
		w := newWorld(t)
		w.userProfile()
		w.loggedIn["work"] = true
		if err := w.start("work", CreateOptions{}); err != nil {
			t.Fatal(err)
		}
		if m, _ := state.LoadMeta(w.chrome("work").Dest); m["profile"] != "Default" {
			t.Fatalf("not a copy: %v", m)
		}
		w.installed("work", w.accountTheme())
		p := w.themePrefs("work")
		if _, ok := p.Extensions.Theme["pack"]; ok || len(p.Extensions.Settings) != 1 {
			t.Errorf("the other theme is left: %v %v", p.Extensions.Theme, p.Extensions.Settings)
		}
		if !strings.Contains(w.out.String(), "theme: ok") {
			t.Errorf("%s", w.out.String())
		}
	})
	t.Run("a purpose Chrome has its account's theme", func(t *testing.T) {
		w := newWorld(t)
		w.working("chat")
		w.installed("chat", w.accountTheme())
	})
	t.Run("a purpose Chrome with a colour of its own has its own theme", func(t *testing.T) {
		w := newWorld(t)
		c := w.l.Cfg.Chromes["chat"]
		c.Color = &colour.Colour{Light: "#5865f2", Dark: "#7983f5", Xterm: 63}
		w.l.Cfg.Chromes["chat"] = c
		w.working("chat")
		w.installed("chat", filepath.Join(w.l.Paths.ThemesDir(), "purpose-chat"))
		if !strings.Contains(w.out.String(), "theme: ok") {
			t.Errorf("%s", w.out.String())
		}
	})
	t.Run("a Chrome moved in with adopt, at its first start", func(t *testing.T) {
		w := newWorld(t)
		src := filepath.Join(w.root, "mine")
		os.MkdirAll(filepath.Join(src, "Default"), 0o700)
		os.WriteFile(filepath.Join(src, "Default", "Preferences"), []byte(`{"extensions":{"theme":{"id":"user_color_theme_id"}},"kept":1}`), 0o600)
		os.MkdirAll(filepath.Dir(w.chrome("chat").Dest), 0o700)
		if err := w.l.Adopt(src, "chat", "dev-chat"); err != nil {
			t.Fatal(err)
		}
		w.working("chat")
		w.installed("chat", w.accountTheme())
		data, _ := os.ReadFile(filepath.Join(w.chrome("chat").Dest, "Default", "Preferences"))
		if !strings.Contains(string(data), `"kept":1`) {
			t.Errorf("its preferences were not kept: %s", data)
		}
	})
	t.Run("a profile made before themes were installed, at its next start; and again changes nothing", func(t *testing.T) {
		w := newWorld(t)
		w.working("work")
		if err := w.l.Stop("work"); err != nil {
			t.Fatal(err)
		}
		prefs := filepath.Join(w.chrome("work").Dest, "Default", "Preferences")
		os.WriteFile(prefs, []byte(`{}`), 0o600)
		if s := w.status("work"); !strings.Contains(s, "theme: missing") {
			t.Errorf("%s", s)
		}
		if err := w.start("work", CreateOptions{}); err != nil {
			t.Fatal(err)
		}
		w.installed("work", w.accountTheme())
		first, _ := os.ReadFile(prefs)
		w.l.Stop("work")
		if err := w.start("work", CreateOptions{}); err != nil {
			t.Fatal(err)
		}
		if second, _ := os.ReadFile(prefs); string(first) != string(second) {
			t.Errorf("the second start changed Preferences:\n%s\n%s", first, second)
		}
	})
}

// Chrome keeps the colours it built in the theme's directory; they go when
// the account's colour changes, and only then.
func TestThemeColourChange(t *testing.T) {
	w := newWorld(t)
	w.working("work")
	pak := filepath.Join(w.accountTheme(), theme.CachedPack)
	os.WriteFile(pak, []byte("pak"), 0o600) // Chrome's, built after the manifest
	w.l.Stop("work")
	if err := w.start("work", CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if !exists(pak) {
		t.Error("the same colour: Chrome's cache was removed")
	}
	w.l.Stop("work")
	w.l.Cfg.Accounts = append(w.l.Cfg.Accounts, config.Account{Email: "a@example.com",
		Color: &colour.Colour{Light: "#112233", Dark: "#445566", Xterm: 17}})
	if err := w.start("work", CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if exists(pak) {
		t.Error("another colour: Chrome's cache of the old one is left")
	}
	data, _ := os.ReadFile(filepath.Join(w.accountTheme(), "manifest.json"))
	if !strings.Contains(strings.Join(strings.Fields(string(data)), ""), `"frame":[17,34,51]`) {
		t.Errorf("manifest %s", data)
	}
	w.installed("work", w.accountTheme())
}

// theme: ok is said only of a theme Chrome can load.
func TestThemeStatus(t *testing.T) {
	t.Run("the theme's files are gone", func(t *testing.T) {
		w := newWorld(t)
		w.working("work")
		if s := w.status("work"); !strings.Contains(s, "theme: ok") {
			t.Fatalf("%s", s)
		}
		os.Remove(filepath.Join(w.accountTheme(), "manifest.json"))
		if s := w.status("work"); !strings.Contains(s, "theme: missing") {
			t.Errorf("without its manifest: %s", s)
		}
		os.RemoveAll(w.accountTheme())
		if s := w.status("work"); !strings.Contains(s, "theme: missing") {
			t.Errorf("without its directory: %s", s)
		}
	})
	t.Run("a running Chrome that was started without it is told how to get it", func(t *testing.T) {
		w := newWorld(t)
		w.working("work")
		os.WriteFile(filepath.Join(w.chrome("work").Dest, "Default", "Preferences"), []byte(`{}`), 0o600)
		if err := w.start("work", CreateOptions{}); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(w.out.String(), "theme: missing") {
			t.Errorf("%s", w.out.String())
		}
		if e := w.err.String(); !strings.Contains(e, "claude-chrome stop work") || strings.Contains(e, "Load unpacked") {
			t.Errorf("%s", e)
		}
	})
	t.Run("theme files that cannot be written are a warning, not a failure", func(t *testing.T) {
		w := newWorld(t)
		os.MkdirAll(filepath.Dir(w.l.Paths.ThemesDir()), 0o700)
		os.WriteFile(w.l.Paths.ThemesDir(), []byte("in the way"), 0o600)
		w.working("work")
		if !strings.Contains(w.out.String(), "theme: missing") || !strings.Contains(w.err.String(), "could not write the theme extension") {
			t.Errorf("out %s\nerr %s", w.out.String(), w.err.String())
		}
		// This start has just started it: stopping it and starting it
		// again would give the same.
		if e := w.err.String(); strings.Contains(e, "claude-chrome stop") || strings.Contains(e, "does not have its colour theme") {
			t.Errorf("advice to stop a Chrome that was just started:\n%s", e)
		}
	})
	t.Run("a running Chrome without it is not told to restart when the theme cannot be written", func(t *testing.T) {
		w := newWorld(t)
		w.working("work")
		os.WriteFile(filepath.Join(w.chrome("work").Dest, "Default", "Preferences"), []byte(`{}`), 0o600)
		os.RemoveAll(w.l.Paths.ThemesDir())
		os.WriteFile(w.l.Paths.ThemesDir(), []byte("in the way"), 0o600)
		if err := w.start("work", CreateOptions{}); err != nil {
			t.Fatal(err)
		}
		e := w.err.String()
		if !strings.Contains(w.out.String(), "theme: missing") || strings.Contains(e, "claude-chrome stop") ||
			!strings.Contains(e, "cannot be installed") || !strings.Contains(e, w.l.Paths.ThemesDir()) {
			t.Errorf("out %s\nerr %s", w.out.String(), e)
		}
	})
	t.Run("a Chrome that start had to restart is not told to restart", func(t *testing.T) {
		w := newWorld(t)
		pid := w.working("work")
		w.broken["work"], w.hung = true, true
		after := w.exec.AfterSpawn
		w.exec.AfterSpawn = func(c sys.Cmd, p int) {
			after(c, p)
			if slices.Contains(c.Argv, "scope-exec") {
				w.broken["work"], w.hung = false, false
			}
		}
		os.RemoveAll(w.l.Paths.ThemesDir())
		os.WriteFile(w.l.Paths.ThemesDir(), []byte("in the way"), 0o600)
		if err := w.start("work", CreateOptions{}); err != nil {
			t.Fatal(err)
		}
		if w.l.running(w.chrome("work")).Chrome == pid {
			t.Fatal("it was not restarted")
		}
		if e := w.err.String(); strings.Contains(e, "claude-chrome stop") || !strings.Contains(e, "could not write the theme extension") {
			t.Errorf("%s", e)
		}
	})
}

// --seed-colour is the fallback: Chrome's own colour instead of the
// extension, which is then not registered (Chrome would use it and drop
// the seed colour).
func TestSeedColourInsteadOfTheTheme(t *testing.T) {
	w := newWorld(t)
	w.working("work")
	w.installed("work", w.accountTheme())
	w.l.Stop("work")
	w.l.SeedColour = true
	if err := w.start("work", CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	p := w.themePrefs("work")
	if p.Browser.Theme["user_color2"] == nil || p.Extensions.Theme["id"] != "user_color_theme_id" {
		t.Errorf("no seed colour: %v %v", p.Browser.Theme, p.Extensions.Theme)
	}
	if len(p.Extensions.Settings) != 0 {
		t.Errorf("the theme extension is still registered: %v", p.Extensions.Settings)
	}
	if !strings.Contains(w.out.String(), "theme: missing") || strings.Contains(w.err.String(), "theme") {
		t.Errorf("out %s\nerr %s", w.out.String(), w.err.String())
	}
	// Without the flag the extension is back.
	w.l.Stop("work")
	w.l.SeedColour = false
	if err := w.start("work", CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	w.installed("work", w.accountTheme())
}

// registered is the IDs of the extensions registered in name's profile.
func (w *world) registered(name string) []string {
	w.t.Helper()
	ids := []string{}
	for id := range w.themePrefs(name).Extensions.Settings {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}

// editPrefs changes name's Preferences as its stopped Chrome left them.
func (w *world) editPrefs(name string, edit func(prefs map[string]any)) {
	w.t.Helper()
	file := filepath.Join(w.chrome(name).Dest, "Default", "Preferences")
	var prefs map[string]any
	data, err := os.ReadFile(file)
	if err != nil {
		w.t.Fatal(err)
	}
	if err := json.Unmarshal(data, &prefs); err != nil {
		w.t.Fatal(err)
	}
	edit(prefs)
	if data, err = json.Marshal(prefs); err != nil {
		w.t.Fatal(err)
	}
	if err := os.WriteFile(file, data, 0o600); err != nil {
		w.t.Fatal(err)
	}
}

// A profile has one of claude-chrome's themes registered, never two: when
// the Chrome's theme directory changes, the old one's registration goes.
func TestThemeOfAnotherDirectoryIsRemoved(t *testing.T) {
	ownColour := func(w *world, c *colour.Colour) {
		chat := w.l.Cfg.Chromes["chat"]
		chat.Color = c
		w.l.Cfg.Chromes["chat"] = chat
	}
	t.Run("a purpose Chrome is given a colour of its own, and loses it again", func(t *testing.T) {
		w := newWorld(t)
		w.working("chat")
		w.installed("chat", w.accountTheme())
		w.l.Stop("chat")
		ownColour(w, &colour.Colour{Light: "#5865f2", Dark: "#7983f5", Xterm: 63})
		if err := w.start("chat", CreateOptions{}); err != nil {
			t.Fatal(err)
		}
		own := filepath.Join(w.l.Paths.ThemesDir(), "purpose-chat")
		w.installed("chat", own)
		_, id, _ := theme.Resolve(own)
		if got := w.registered("chat"); !slices.Equal(got, []string{id}) {
			t.Errorf("registered %v, want only its own theme %s", got, id)
		}
		w.l.Stop("chat")
		ownColour(w, nil)
		if err := w.start("chat", CreateOptions{}); err != nil {
			t.Fatal(err)
		}
		w.installed("chat", w.accountTheme())
		_, id, _ = theme.Resolve(w.accountTheme())
		if got := w.registered("chat"); !slices.Equal(got, []string{id}) {
			t.Errorf("registered %v, want only its account's theme %s", got, id)
		}
	})
	t.Run("--seed-colour takes every one of them out, and no other unpacked extension", func(t *testing.T) {
		w := newWorld(t)
		w.working("work")
		w.l.Stop("work")
		old := filepath.Join(w.l.Paths.ThemesDir(), "purpose-old")
		w.editPrefs("work", func(prefs map[string]any) {
			ext := prefs["extensions"].(map[string]any)
			settings := ext["settings"].(map[string]any)
			settings["oldtheme"] = map[string]any{"location": 4, "path": old}
			settings["users"] = map[string]any{"location": 4, "path": filepath.Join(w.root, "home", "src", "my-extension")}
			prefs["protection"] = map[string]any{"macs": map[string]any{"extensions": map[string]any{
				"settings": map[string]any{"oldtheme": "m", "users": "u"}}}}
		})
		w.l.SeedColour = true
		if err := w.start("work", CreateOptions{}); err != nil {
			t.Fatal(err)
		}
		if got := w.registered("work"); !slices.Equal(got, []string{"users"}) {
			t.Errorf("registered %v, want only the user's own extension", got)
		}
		data, _ := os.ReadFile(filepath.Join(w.chrome("work").Dest, "Default", "Preferences"))
		if strings.Contains(string(data), `"oldtheme"`) || !strings.Contains(string(data), `"users":"u"`) {
			t.Errorf("the hashes: %s", data)
		}
	})
}

// Chrome reads an unpacked extension's manifest from its directory at every
// start, so whoever can write there decides what the "theme" is: with a
// script named in the manifest it is an extension with code. A theme is
// registered only from a directory, and with a manifest, that nobody but
// the user can write.
func TestThemeDirectoryIsOnlyTheUsers(t *testing.T) {
	themes := func(w *world) string { return w.l.Paths.ThemesDir() }
	manifest := func(w *world) string { return filepath.Join(w.accountTheme(), "manifest.json") }
	for name, tc := range map[string]struct {
		spoil func(w *world) (path string)
		why   string
	}{
		"the themes directory can be written by the group": {func(w *world) string {
			os.Chmod(themes(w), 0o775)
			return themes(w)
		}, "can be written by its group"},
		"the theme's directory can be written by anyone": {func(w *world) string {
			os.Chmod(w.accountTheme(), 0o777)
			return w.accountTheme()
		}, "can be written by its group and by everyone"},
		"the manifest can be written by anyone else": {func(w *world) string {
			os.Chmod(manifest(w), 0o646)
			return manifest(w)
		}, "can be written by everyone"},
		"the manifest is a link": {func(w *world) string {
			elsewhere := filepath.Join(w.root, "elsewhere.json")
			os.Rename(manifest(w), elsewhere)
			os.Symlink(elsewhere, manifest(w))
			return manifest(w)
		}, "is not a regular file"},
		"the theme's directory is a link to one others can write": {func(w *world) string {
			elsewhere := filepath.Join(w.root, "elsewhere")
			os.Rename(w.accountTheme(), elsewhere)
			os.Symlink(elsewhere, w.accountTheme())
			os.Chmod(elsewhere, 0o775)
			return elsewhere
		}, "can be written by its group"},
		"they are another user's": {func(w *world) string {
			w.l.UID = os.Getuid() + 1
			return themes(w)
		}, fmt.Sprintf("belongs to user %d, not to user %d", os.Getuid(), os.Getuid()+1)},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			pid := w.working("work")
			w.installed("work", w.accountTheme())
			w.l.Stop("work")
			path := tc.spoil(w)
			if err := w.start("work", CreateOptions{}); err != nil {
				t.Fatal(err)
			}
			if now := w.l.running(w.chrome("work")).Chrome; now == 0 || now == pid {
				t.Errorf("the Chrome was not started: %d", now)
			}
			// Not registered, and the registration of before is gone.
			p := w.themePrefs("work")
			if len(p.Extensions.Settings) != 0 || p.Extensions.Theme["id"] != nil {
				t.Errorf("registered: %v %v", p.Extensions.Settings, p.Extensions.Theme)
			}
			e := w.err.String()
			if !strings.Contains(w.out.String(), "theme: missing") || !strings.Contains(e, path+" "+tc.why) ||
				!strings.Contains(e, "work keeps Chrome's own colours") || strings.Contains(e, "claude-chrome stop") {
				t.Errorf("out %s\nerr %s", w.out.String(), e)
			}
		})
	}
	t.Run("a new Chrome too, and nothing is written into such a directory", func(t *testing.T) {
		w := newWorld(t)
		os.MkdirAll(themes(w), 0o755)
		os.Mkdir(w.accountTheme(), 0o755)
		os.Chmod(w.accountTheme(), 0o777)
		w.working("work")
		if exists(manifest(w)) || len(w.themePrefs("work").Extensions.Settings) != 0 {
			t.Errorf("written or registered: %v", w.themePrefs("work").Extensions.Settings)
		}
		if !strings.Contains(w.err.String(), w.accountTheme()+" can be written by its group and by everyone") {
			t.Errorf("%s", w.err.String())
		}
	})
	t.Run("a link to a directory of the user's own is taken, and another file there is not part of the theme", func(t *testing.T) {
		w := newWorld(t)
		elsewhere := filepath.Join(w.root, "elsewhere")
		os.MkdirAll(elsewhere, 0o755)
		os.MkdirAll(themes(w), 0o755)
		os.Symlink(elsewhere, w.accountTheme())
		// A script is part of an extension only when the manifest names
		// it, and the manifest is the one start writes.
		os.WriteFile(filepath.Join(elsewhere, "background.js"), []byte("x"), 0o666)
		os.WriteFile(manifest(w), []byte(`{"manifest_version": 3, "name": "x", "version": "1", "background": {"service_worker": "background.js"}}`), 0o644)
		w.working("work")
		w.installed("work", w.accountTheme())
		if !theme.Made(w.accountTheme()) {
			data, _ := os.ReadFile(manifest(w))
			t.Errorf("the registered manifest is not the one claude-chrome writes: %s", data)
		}
		if strings.Contains(w.err.String(), "theme") {
			t.Errorf("%s", w.err.String())
		}
	})
}

// recolour gives the world's account another colour, so that its theme's
// manifest has to be written anew.
func (w *world) recolour() {
	w.l.Cfg.Accounts = append(w.l.Cfg.Accounts, config.Account{Email: "a@example.com",
		Color: &colour.Colour{Light: "#112233", Dark: "#445566", Xterm: 17}})
}

// --seed-colour takes the theme out of the profile whether or not the
// theme's files can be written: it does not need them.
func TestSeedColourWhenTheThemeCannotBeWritten(t *testing.T) {
	w := newWorld(t)
	w.working("work")
	w.installed("work", w.accountTheme())
	w.l.Stop("work")
	w.recolour()
	os.Mkdir(filepath.Join(w.accountTheme(), "manifest.json.new"), 0o755) // in the way of the new manifest
	w.l.SeedColour = true
	if err := w.start("work", CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	p := w.themePrefs("work")
	if len(p.Extensions.Settings) != 0 || p.Extensions.Theme["id"] != "user_color_theme_id" {
		t.Errorf("the theme extension is still registered: %v %v", p.Extensions.Settings, p.Extensions.Theme)
	}
	if strings.Contains(w.err.String(), "theme") {
		t.Errorf("%s", w.err.String())
	}
	// The manifest was in fact unwritable: without the flag start says so.
	w.l.Stop("work")
	w.l.SeedColour = false
	if err := w.start("work", CreateOptions{}); err != nil || !strings.Contains(w.err.String(), "could not write the theme extension") {
		t.Errorf("%v %s", err, w.err.String())
	}
}

// Chrome's cached colours that cannot be removed are not a theme that
// could not be written: the manifest is there, and it is registered.
func TestCachedColoursThatCannotBeRemoved(t *testing.T) {
	w := newWorld(t)
	w.loggedIn["work"] = true
	w.recolour()
	pak := filepath.Join(w.accountTheme(), theme.CachedPack)
	os.MkdirAll(filepath.Join(pak, "in the way"), 0o755) // not a file, and not empty
	if err := w.start("work", CreateOptions{Fresh: true}); err != nil {
		t.Fatal(err)
	}
	w.installed("work", w.accountTheme())
	e := w.err.String()
	if !strings.Contains(w.out.String(), "theme: ok") || strings.Contains(e, "could not write the theme extension") ||
		!strings.Contains(e, "could not remove Chrome's cached colours "+pak) || strings.Contains(e, "claude-chrome stop") {
		t.Errorf("out %s\nerr %s", w.out.String(), e)
	}
}

// A Chrome started with --seed-colour has no theme extension on purpose:
// a later start without the flag, which finds it running, does not advise
// stopping it, and status says why the theme is missing.
func TestSeedColourChromeIsNotToldToRestart(t *testing.T) {
	w := newWorld(t)
	w.l.SeedColour = true
	w.working("work")
	w.l.SeedColour = false // the flag is per invocation
	if err := w.start("work", CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(w.out.String(), "theme: missing (seed colour)\n") || strings.Contains(w.err.String(), "theme") {
		t.Errorf("out %s\nerr %s", w.out.String(), w.err.String())
	}
	if s := w.status("work"); !strings.Contains(s, "theme: missing (seed colour)") {
		t.Errorf("%s", s)
	}
	// A theme that is missing for another reason is not called that.
	w.editPrefs("work", func(prefs map[string]any) { delete(prefs, "extensions") })
	if err := w.start("work", CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(w.out.String(), "theme: missing\n") || !strings.Contains(w.err.String(), "claude-chrome stop work") {
		t.Errorf("out %s\nerr %s", w.out.String(), w.err.String())
	}
}
