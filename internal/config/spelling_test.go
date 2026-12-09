package config

import (
	"strings"
	"testing"
)

// The owner, 8 December 2026: "Make me@example.org and me-example-org be the same
// profile and config" (the owner gave their own address as the example).
// An address and its dashed spelling (@ and every .
// turned into -) are one name.

func TestDashed(t *testing.T) {
	for name, want := range map[string]string{
		"me@example.org":         "me-example-org",
		"first.last@mail.ex.com": "first-last-mail-ex-com",
		"me-example-org":         "", // not an address: no other spelling
		"work":                   "",
		// A dotted name with no @ is not an address (issue #90): it has
		// one spelling.
		"platform.wafer.space": "",
		"a.sb":                 "",
		"Me@Example.org":       "", // not a profile's name
		"profile@example.org":  "", // reserved, in both spellings
		"":                     "",
	} {
		if got := Dashed(name); got != want {
			t.Errorf("Dashed(%q) = %q, want %q", name, got, want)
		}
	}
	// A dashed spelling too long for a slice's name has none.
	long := strings.Repeat("a", 20) + "@" + strings.Repeat("b.", 15) + "org"
	if ValidProfileName(long) == nil && Dashed(long) != "" && ValidProfileName(Dashed(long)) != nil {
		t.Errorf("Dashed(%q) = %q, which is not a valid name", long, Dashed(long))
	}
}

func TestSameName(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"me@example.org", "me@example.org", true},
		{"me@example.org", "me-example-org", true},
		{"me-example-org", "me@example.org", true},
		{"work", "work", true},
		{"me-example.org", "me@example.org", false}, // only the whole dashed form
		{"me-example-org", "me-example.org", false},
		{"me@example.org", "me.example@org", false}, // two addresses
		{"work", "work2", false},
		{"platform.wafer.space", "platform-wafer-space", false}, // no @: not an address
		{"platform-wafer-space", "platform.wafer.space", false},
		{"a.b", "a-b", false},
		{"", "", true},
	} {
		if got := SameName(c.a, c.b); got != c.want {
			t.Errorf("SameName(%q, %q) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
}

// Lookups in config.json find a key under either spelling: profiles,
// configs and ignore_profiles.
func TestLookupsTakeEitherSpelling(t *testing.T) {
	f, err := Load(writeConfig(t, `{"profiles": {"me@example.org": {"account": "me@example.org", "config": "work-example-com"}},
		"configs": {"work-example-com": {"from": "clean"}, "a@b.c": {"from": "clean"}, "a.b@c": {"from": "clean"}},
		"ignore_profiles": ["old@example.org"]}`), "/home/u")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"me@example.org", "me-example-org"} {
		if got := f.ProfileConf(name).Account; got != "me@example.org" {
			t.Errorf("ProfileConf(%q).Account = %q", name, got)
		}
	}
	if got := f.ProfileConf("me-example.org").Account; got != "" {
		t.Errorf("a half-dashed name found %q", got)
	}
	for _, name := range []string{"work-example-com", "work@example.com"} {
		if _, ok := f.ConfigNamed(name); !ok {
			t.Errorf("ConfigNamed(%q): none", name)
		}
		if got := f.ConfigKey(name); got != "work-example-com" {
			t.Errorf("ConfigKey(%q) = %q", name, got)
		}
	}
	// a-b-c is the dashed form of two configs: it names neither.
	if _, ok := f.ConfigNamed("a-b-c"); ok {
		t.Error("an ambiguous dashed name found a config")
	}
	if got := f.Ambiguous("a-b-c"); len(got) != 2 {
		t.Errorf("Ambiguous(a-b-c) = %q", got)
	}
	for _, name := range []string{"a@b.c", "a.b@c"} {
		if _, ok := f.ConfigNamed(name); !ok {
			t.Errorf("ConfigNamed(%q): none", name)
		}
	}
	for name, want := range map[string]bool{"old@example.org": true, "old-example-org": true, "old": false} {
		if got := f.Ignores(name); got != want {
			t.Errorf("Ignores(%q) = %v", name, got)
		}
	}
	// The account's config, under either spelling.
	if got := f.StartingConfig("side", "work@example.com"); got != "work-example-com" {
		t.Errorf("StartingConfig(side, work@example.com) = %q", got)
	}
	if got := f.StartingConfig("work@example.com", ""); got != "work-example-com" {
		t.Errorf("StartingConfig(work@example.com) = %q", got)
	}
}

// One name under two spellings in one map of config.json is an error that
// names both keys.
func TestLoadRejectsBothSpellings(t *testing.T) {
	for what, body := range map[string]string{
		"profiles":       `{"profiles": {"me@example.org": {}, "me-example-org": {}}}`,
		"configs":        `{"configs": {"me@example.org": {"from": "clean"}, "me-example-org": {"from": "clean"}}}`,
		"extra_profiles": `{"extra_profiles": {"me@example.org": "/a", "me-example-org": "/b"}}`,
	} {
		_, err := Load(writeConfig(t, body), "/home/u")
		if err == nil || !strings.Contains(err.Error(), what) || !strings.Contains(err.Error(), "me@example.org") || !strings.Contains(err.Error(), "me-example-org") {
			t.Errorf("%s: %v", what, err)
		}
	}
	// Two addresses whose dashed forms are the same are two names.
	if _, err := Load(writeConfig(t, `{"profiles": {"a@b.c": {}, "a.b@c": {}}}`), "/home/u"); err != nil {
		t.Errorf("two addresses: %v", err)
	}
	// A dotted name without an @ and its dashed look-alike are two names
	// (issue #90), as profiles and as configs, each found as itself.
	f, err := Load(writeConfig(t, `{"profiles": {"platform.wafer.space": {"config": "a.b"}, "platform-wafer-space": {"config": "a-b"}},
		"configs": {"a.b": {"from": "clean"}, "a-b": {"from": "default"}}}`), "/home/u")
	if err != nil {
		t.Fatalf("a dotted name and its dashed look-alike: %v", err)
	}
	if got := f.ProfileConf("platform.wafer.space").Config; got != "a.b" {
		t.Errorf("ProfileConf(platform.wafer.space).Config = %q", got)
	}
	if got := f.ProfileConf("platform-wafer-space").Config; got != "a-b" {
		t.Errorf("ProfileConf(platform-wafer-space).Config = %q", got)
	}
	if got := f.ConfigKey("a.b"); got != "a.b" {
		t.Errorf("ConfigKey(a.b) = %q", got)
	}
	if got := f.ProfileConf("platform-wafer.space").Config; got != "" {
		t.Errorf("a half-dashed name found %q", got)
	}
}

// Recording a profile's config writes under the key config.json already
// has for it, in whichever spelling.
func TestRecordingUsesTheKeyThere(t *testing.T) {
	path := writeConfig(t, `{"profiles": {"me@example.org": {"account": "me@example.org"}}}`)
	if err := SetProfileConfig(path, "/home/u", "me-example-org", "clean"); err != nil {
		t.Fatal(err)
	}
	f, err := Load(path, "/home/u")
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Profiles) != 1 || f.Profiles["me@example.org"].Config != "clean" {
		t.Errorf("profiles: %+v", f.Profiles)
	}
}
