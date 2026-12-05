package launcher

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mithro/go-claude-profile/internal/chrome/state"
)

// profileNames is the name dest's Default profile has in its Preferences
// and in Local State's info_cache, and whether Local State marks it as
// Chrome's default name.
func profileNames(t *testing.T, dest string) (prefs, cache string, isDefault any) {
	t.Helper()
	read := func(path string) map[string]any {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var v map[string]any
		if err := json.Unmarshal(b, &v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	p := read(filepath.Join(dest, "Default", "Preferences"))
	prefs, _ = p["profile"].(map[string]any)["name"].(string)
	ls := read(filepath.Join(dest, "Local State"))
	e := ls["profile"].(map[string]any)["info_cache"].(map[string]any)["Default"].(map[string]any)
	cache, _ = e["name"].(string)
	return prefs, cache, e["is_using_default_name"]
}

func TestStartNamesTheProfile(t *testing.T) {
	w := newWorld(t)
	w.loggedIn["work"] = true
	w.loggedIn["chat"] = true
	for name, want := range map[string]string{"work": "Generic · a@example.com", "chat": "Chat · a@example.com"} {
		if err := w.start(name, CreateOptions{}); err != nil {
			t.Fatalf("%s: %v\n%s", name, err, w.err.String())
		}
		p, c, d := profileNames(t, w.chrome(name).Dest)
		if p != want || c != want || d != false {
			t.Errorf("%s: Preferences %q, Local State %q (is_using_default_name %v), want %q", name, p, c, d, want)
		}
	}
}

func TestStartRenamesAnExistingProfile(t *testing.T) {
	w := newWorld(t)
	w.loggedIn["work"] = true
	c := w.chrome("work")
	if err := w.start("work", CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	meta, _ := state.LoadMeta(c.Dest)
	if err := w.l.Stop("work"); err != nil {
		t.Fatal(err)
	}
	// As a copied profile or an older claude-chrome left it.
	os.WriteFile(filepath.Join(c.Dest, "Local State"),
		[]byte(`{"profile":{"info_cache":{"Default":{"name":"Person 1","is_using_default_name":true}}}}`), 0o600)
	prefsPath := filepath.Join(c.Dest, "Default", "Preferences")
	var prefs map[string]any
	if b, err := os.ReadFile(prefsPath); err != nil || json.Unmarshal(b, &prefs) != nil {
		t.Fatalf("Preferences: %v", err)
	}
	prefs["profile"].(map[string]any)["name"] = "me@example.com"
	prefs["profile"].(map[string]any)["using_default_name"] = true
	if b, err := json.Marshal(prefs); err != nil || os.WriteFile(prefsPath, b, 0o600) != nil {
		t.Fatal(err)
	}
	if err := w.start("work", CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if p, n, d := profileNames(t, c.Dest); p != "Generic · a@example.com" || n != p || d != false {
		t.Errorf("Preferences %q, Local State %q (%v)", p, n, d)
	}
	if b, _ := os.ReadFile(prefsPath); !strings.Contains(string(b), `"using_default_name":false`) {
		t.Errorf("Preferences still say the name is Chrome's default: %s", b)
	}
	// The rename leaves what validation and the guard read alone.
	if after, _ := state.LoadMeta(c.Dest); after.Device() != meta.Device() || after.Device() == "" {
		t.Errorf("deviceId %q, was %q", after.Device(), meta.Device())
	}
}

func TestStatusShowsTheProfileName(t *testing.T) {
	w := newWorld(t)
	w.loggedIn["chat"] = true
	if err := w.start("chat", CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	w.out.Reset()
	w.l.Status("")
	for _, want := range []string{`granted profile="Chat · a@example.com"`, `(not made yet) profile="Generic · b@example.org"`} {
		if !strings.Contains(w.out.String(), want) {
			t.Errorf("missing %q in\n%s", want, w.out.String())
		}
	}
}
