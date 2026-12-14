package launcher

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mithro/go-claude-profile/internal/chrome/state"
	"github.com/mithro/go-claude-profile/internal/config"
)

// onDisk writes the world's Chromes to its config.json and loads them from
// there, as claude-chrome does: start adds a Chrome to that file.
func (w *world) onDisk() string {
	w.t.Helper()
	path := config.Path(w.l.Env, w.l.Paths.Home)
	chromes := map[string]map[string]any{}
	for n, c := range w.l.Cfg.Chromes {
		e := map[string]any{"account": c.Account}
		if c.Purpose != "" {
			e["purpose"] = c.Purpose
		}
		if c.Hosts != nil {
			e["hosts"] = c.Hosts
		}
		if c.Home != "" {
			e["home"] = c.Home
		}
		if c.Color != nil {
			e["color"] = c.Color
		}
		chromes[n] = e
	}
	data, err := json.Marshal(map[string]any{"chromes": chromes})
	if err != nil {
		w.t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		w.t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		w.t.Fatal(err)
	}
	cfg, err := config.Load(path, w.l.Paths.Home)
	if err != nil {
		w.t.Fatal(err)
	}
	w.l.Cfg = cfg
	return path
}

func (w *world) reloaded(path string) *config.File {
	w.t.Helper()
	cfg, err := config.Load(path, w.l.Paths.Home)
	if err != nil {
		w.t.Fatal(err)
	}
	return cfg
}

// A session of another account that starts a purpose Chrome gets its own
// account's Chrome for that purpose, made on the spot; the first account's,
// running, is neither used nor touched.
func TestStartOwnPurposeChrome(t *testing.T) {
	w := newWorld(t)
	path := w.onDisk()
	w.loggedIn["chat"] = true
	if err := w.start("chat", CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	theirs := w.l.running(w.chrome("chat"))
	if theirs == nil {
		t.Fatal("a's chat is not running")
	}
	before, _ := os.ReadFile(filepath.Join(w.chrome("chat").Dest, "Default", "Preferences"))

	w.account = "b@example.org"
	w.l.Env[SessionEnv] = "sess-2"
	const own = "chat-b-example-org"
	err := w.start("chat", CreateOptions{})
	if ExitCode(err) != 2 || !strings.Contains(err.Error(), "NEEDS USER: "+own) {
		t.Fatalf("%v\n%s", err, w.out.String())
	}
	if out := w.out.String(); !strings.Contains(out, "added "+own+" to chromes in "+path) {
		t.Errorf("not said: %s", out)
	}
	got, ok := w.reloaded(path).Chromes[own]
	if !ok || got.Account != "b@example.org" || got.Purpose != "chat" || !slices.Equal(got.Hosts, []string{"chat.example.org"}) || got.Color != nil {
		t.Fatalf("config.json has %+v", got)
	}
	mine := w.l.running(w.chrome(own))
	if mine == nil || mine.Chrome == theirs.Chrome {
		t.Fatalf("b's own Chrome does not run: %+v", mine)
	}
	if d := w.chrome(own).Dest; d != filepath.Join(w.l.Paths.Home, ".config", "chrome-purpose-"+own) || !exists(d) {
		t.Errorf("dir %s", d)
	}
	// It has the purpose's host limit, as the one it was made like.
	spawns := w.chromeSpawns()
	if argv := strings.Join(spawns[len(spawns)-1].Cmd.Argv, " "); !strings.Contains(argv, "chat.example.org") || !strings.Contains(argv, own) {
		t.Errorf("argv %s", argv)
	}
	// a's is as it was: same process, same profile, still a's grant only.
	if now := w.l.running(w.chrome("chat")); now == nil || now.Chrome != theirs.Chrome {
		t.Errorf("a's Chrome changed: %+v", now)
	}
	if after, _ := os.ReadFile(filepath.Join(w.chrome("chat").Dest, "Default", "Preferences")); string(after) != string(before) {
		t.Error("a's profile was written")
	}
	mineGrant := func() *state.Grant {
		g, err := w.l.Paths.LoadGrant("sess-2")
		if err != nil {
			t.Fatal(err)
		}
		return g
	}
	if mineGrant() != nil {
		t.Error("b's session has a grant before its Chrome works")
	}

	// Logged in, it works under the purpose, the other account's name and
	// its own name alike, and nothing more is added.
	w.loggedIn[own] = true
	file, _ := os.ReadFile(path)
	for _, o := range []struct {
		name string
		o    CreateOptions
	}{{"chat", CreateOptions{}}, {own, CreateOptions{}}, {"", CreateOptions{Purpose: "chat"}}} {
		if err := w.start(o.name, o.o); err != nil || !strings.Contains(w.out.String(), "deviceId=dev-"+own) {
			t.Errorf("start %q %+v: %v\n%s", o.name, o.o, err, w.out.String())
		}
	}
	if now, _ := os.ReadFile(path); string(now) != string(file) {
		t.Error("config.json changed again")
	}
	g := mineGrant()
	if g == nil || len(g.All()) != 1 || g.All()[0].Dest != w.chrome(own).Dest {
		t.Errorf("grant %+v", g)
	}
	// a's session keeps its grant of a's Chrome, and only that.
	if g := w.grant(); g == nil || len(g.All()) != 1 || g.All()[0].Dest != w.chrome("chat").Dest {
		t.Errorf("a's grant %+v", g)
	}
	if err := w.l.Check("chat"); err != nil {
		t.Errorf("check: %v", err)
	}
}

// start --purpose adds a Chrome for a purpose nobody has yet, named after
// the purpose; the next account's is made like it.
func TestStartNewPurpose(t *testing.T) {
	w := newWorld(t)
	path := w.onDisk()
	o := CreateOptions{Purpose: "ext-dev", Hosts: []string{"x.example.com"}, Home: "https://x.example.com/start"}
	if err := w.start("", o); ExitCode(err) != 2 || !strings.Contains(err.Error(), "NEEDS USER: ext-dev on") {
		t.Fatalf("%v", err)
	}
	got := w.reloaded(path).Chromes["ext-dev"]
	if got.Account != "a@example.com" || got.Purpose != "ext-dev" || !slices.Equal(got.Hosts, o.Hosts) || got.Home != o.Home {
		t.Fatalf("config.json has %+v", got)
	}
	// Its hosts and home are config.json's from then on.
	if err := w.start("", o); ExitCode(err) != 1 || !strings.Contains(err.Error(), "exists already") {
		t.Errorf("%v", err)
	}
	// Without a limit, and for an account that has none: like the other's.
	w.account = "b@example.org"
	if err := w.start("", CreateOptions{Purpose: "ext-dev"}); ExitCode(err) != 2 {
		t.Fatalf("%v", err)
	}
	got = w.reloaded(path).Chromes["ext-dev-b-example-org"]
	if got.Account != "b@example.org" || !slices.Equal(got.Hosts, o.Hosts) || got.Home != o.Home {
		t.Errorf("b's: %+v", got)
	}
	// A purpose with no Chrome at all has no limit unless one is given.
	if err := w.start("", CreateOptions{Purpose: "plain"}); ExitCode(err) != 2 {
		t.Fatalf("%v", err)
	}
	if got := w.reloaded(path).Chromes["plain"]; got.Account != "b@example.org" || got.Hosts != nil || got.Home != "" {
		t.Errorf("plain: %+v", got)
	}
}

func TestOwnPurposeRefusals(t *testing.T) {
	asB := func(t *testing.T) (*world, string) {
		w := newWorld(t)
		path := w.onDisk()
		w.account = "b@example.org"
		return w, path
	}
	unchanged := func(t *testing.T, w *world, path string, before []byte) {
		t.Helper()
		if now, _ := os.ReadFile(path); string(now) != string(before) {
			t.Errorf("config.json changed:\n%s", now)
		}
		if len(w.exec.Spawned) != 0 {
			t.Error("something was started")
		}
	}
	for name, c := range map[string]struct {
		chromes, start string
		o              CreateOptions
		want           string
	}{
		"not in the session's list":   {"work", "chat", CreateOptions{}, "CLAUDE_CHROMES=work"},
		"name and purpose":            {"", "chat", CreateOptions{Purpose: "chat"}, "leave chat out"},
		"a purpose that is no name":   {"", "", CreateOptions{Purpose: "Bad Name"}, "invalid purpose"},
		"hosts that are no hosts":     {"", "", CreateOptions{Purpose: "new", Hosts: []string{"localhost"}}, "not a bare host name"},
		"a home off its hosts":        {"", "", CreateOptions{Purpose: "new", Hosts: []string{"a.example.com"}, Home: "https://b.example.com/"}, "is not on one of its hosts"},
		"another account's own":       {"", "other", CreateOptions{}, "belongs to b@example.org"},
		"a name that is not a Chrome": {"", "nope", CreateOptions{}, "there is no Chrome named"},
	} {
		t.Run(name, func(t *testing.T) {
			w, path := asB(t)
			if c.start == "other" {
				w.account = "a@example.com" // other is b's account Chrome
			}
			if c.chromes != "" {
				w.l.Env[ChromesEnv] = c.chromes
			}
			before, _ := os.ReadFile(path)
			err := w.start(c.start, c.o)
			if ExitCode(err) != 1 || !strings.Contains(err.Error(), c.want) {
				t.Errorf("%v", err)
			}
			unchanged(t, w, path, before)
		})
	}
	t.Run("the new name is another Chrome's", func(t *testing.T) {
		w := newWorld(t)
		w.l.Cfg.Chromes["chat-b-example-org"] = config.Chrome{Account: "a@example.com"}
		path := w.onDisk()
		w.account = "b@example.org"
		before, _ := os.ReadFile(path)
		if err := w.start("chat", CreateOptions{}); ExitCode(err) != 1 || !strings.Contains(err.Error(), "is another Chrome's") {
			t.Errorf("%v", err)
		}
		unchanged(t, w, path, before)
	})
	t.Run("a list that names the purpose allows the account's own", func(t *testing.T) {
		w, path := asB(t)
		w.l.Env[ChromesEnv] = "other,chat"
		if err := w.start("chat", CreateOptions{}); ExitCode(err) != 2 {
			t.Fatalf("%v", err)
		}
		if _, ok := w.reloaded(path).Chromes["chat-b-example-org"]; !ok {
			t.Error("not added")
		}
	})
	t.Run("a session with a list takes the listed Chrome's limits", func(t *testing.T) {
		w, path := asB(t)
		w.l.Env[ChromesEnv] = "chat"
		before, _ := os.ReadFile(path)
		o := CreateOptions{Purpose: "chat", Hosts: []string{"elsewhere.example.net"}, Home: "https://elsewhere.example.net/"}
		if err := w.start("", o); ExitCode(err) != 1 || !strings.Contains(err.Error(), "leave --hosts and --home out") {
			t.Errorf("%v", err)
		}
		unchanged(t, w, path, before)
	})
	t.Run("a directory that is there already is not taken over", func(t *testing.T) {
		w, path := asB(t)
		dir := filepath.Join(w.l.Paths.Home, ".config", "chrome-purpose-plain")
		if err := os.MkdirAll(filepath.Join(dir, "Default"), 0o755); err != nil {
			t.Fatal(err)
		}
		before, _ := os.ReadFile(path)
		if err := w.start("", CreateOptions{Purpose: "plain"}); ExitCode(err) != 1 || !strings.Contains(err.Error(), dir+" exists already") {
			t.Errorf("%v", err)
		}
		unchanged(t, w, path, before)
	})
	t.Run("check adds nothing", func(t *testing.T) {
		w, path := asB(t)
		before, _ := os.ReadFile(path)
		if err := w.l.Check("chat"); ExitCode(err) != 1 || !strings.Contains(err.Error(), "has no chat Chrome yet; run `claude-chrome start --purpose chat`") {
			t.Errorf("%v", err)
		}
		unchanged(t, w, path, before)
	})
}

// A session whose list names another account's purpose Chrome reaches its
// own by every name start and check take: the listed name, its own name,
// and no name at all (the list's first).
func TestOwnPurposeChromeUnderList(t *testing.T) {
	w := newWorld(t)
	path := w.onDisk()
	w.account = "b@example.org"
	w.l.Env[ChromesEnv] = "chat"
	const own = "chat-b-example-org"
	if err := w.l.Check(""); ExitCode(err) != 1 || !strings.Contains(err.Error(), "has no chat Chrome yet") {
		t.Errorf("check before it exists: %v", err)
	}
	if err := w.start("", CreateOptions{}); ExitCode(err) != 2 || !strings.Contains(err.Error(), "NEEDS USER: "+own) {
		t.Fatalf("%v\n%s", err, w.out.String())
	}
	if _, ok := w.reloaded(path).Chromes[own]; !ok {
		t.Fatal("not added")
	}
	w.loggedIn[own] = true
	file, _ := os.ReadFile(path)
	for _, name := range []string{own, "chat", ""} {
		if err := w.start(name, CreateOptions{}); err != nil || !strings.Contains(w.out.String(), "deviceId=dev-"+own) {
			t.Errorf("start %q: %v\n%s", name, err, w.out.String())
		}
		w.out.Reset()
		if err := w.l.Check(name); err != nil || !strings.Contains(w.out.String(), "deviceId=dev-"+own) {
			t.Errorf("check %q: %v\n%s", name, err, w.out.String())
		}
	}
	if now, _ := os.ReadFile(path); string(now) != string(file) {
		t.Error("config.json changed again")
	}
	// A list that names no chat Chrome still keeps it out, by any name.
	w.l.Env[ChromesEnv] = "work"
	for _, name := range []string{own, "chat"} {
		if err := w.start(name, CreateOptions{}); ExitCode(err) != 1 || !strings.Contains(err.Error(), "CLAUDE_CHROMES=work") {
			t.Errorf("start %q outside the list: %v", name, err)
		}
	}
}

// What another session's start wrote after this one read config.json is
// seen under the start lock: nothing is added twice, and the options are
// judged against the file as it is.
func TestOwnPurposeChromeAddedMeanwhile(t *testing.T) {
	w := newWorld(t)
	path := w.onDisk()
	add := func(name string, c config.Chrome) {
		t.Helper()
		if err := config.AddChrome(path, w.l.Paths.Home, name, c); err != nil {
			t.Fatal(err)
		}
	}
	// The same account's: its hosts stand, and --hosts is refused as for
	// one that was there all along.
	add("newp", config.Chrome{Purpose: "newp", Account: "a@example.com", Hosts: []string{"one.example.net"}})
	file, _ := os.ReadFile(path)
	err := w.start("", CreateOptions{Purpose: "newp", Hosts: []string{"two.example.net"}})
	if ExitCode(err) != 1 || !strings.Contains(err.Error(), "exists already") || strings.Contains(w.out.String(), "added") {
		t.Errorf("%v\n%s", err, w.out.String())
	}
	if now, _ := os.ReadFile(path); string(now) != string(file) {
		t.Error("config.json changed")
	}
	// An account Chrome of another account that took the name asked for
	// meanwhile is refused as it always is, and not started.
	add("c1", config.Chrome{Purpose: "solo", Account: "b@example.org"})
	if err := w.l.reloadConfig(); err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	raw, _ := os.ReadFile(path)
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	doc["chromes"].(map[string]any)["solo"] = map[string]any{"account": "b@example.org"}
	raw, _ = json.Marshal(doc)
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	spawned := len(w.exec.Spawned)
	if err := w.start("solo", CreateOptions{}); ExitCode(err) != 1 || !strings.Contains(err.Error(), "solo belongs to b@example.org") {
		t.Errorf("%v\n%s", err, w.out.String())
	}
	if len(w.exec.Spawned) != spawned || exists(filepath.Join(w.l.Paths.Home, ".config", "chrome-nested-solo")) {
		t.Error("another account's Chrome was started")
	}
	// Another account's, which took the purpose's name: this one's gets
	// the name with its account, and the other's limits.
	add("late", config.Chrome{Purpose: "late", Account: "b@example.org", Hosts: []string{"late.example.net"}})
	if err := w.start("", CreateOptions{Purpose: "late"}); ExitCode(err) != 2 {
		t.Fatalf("%v\n%s", err, w.out.String())
	}
	cfg := w.reloaded(path)
	if got := cfg.Chromes["late-a-example-com"]; got.Account != "a@example.com" || !slices.Equal(got.Hosts, []string{"late.example.net"}) {
		t.Errorf("a's: %+v", got)
	}
	if got := cfg.Chromes["late"]; got.Account != "b@example.org" {
		t.Errorf("b's was changed: %+v", got)
	}
}
