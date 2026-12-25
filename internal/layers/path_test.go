package layers

import (
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestParseKey(t *testing.T) {
	for _, tc := range []struct {
		in   string
		kind Kind
		path []string
	}{
		{"settings:model", Settings, path("model")},
		{"settings:modelSettings.claude-opus-5-5.autoCompactWindow", Settings,
			path("modelSettings", "claude-opus-5-5", "autoCompactWindow")},
		{`global:mcpServers.my\.server`, Global, path("mcpServers", "my.server")},
		{`settings:a\\b`, Settings, path(`a\b`)},
		{"settings:env.A:B", Settings, path("env", "A:B")},
	} {
		kind, got, err := ParseKey(tc.in)
		if err != nil || kind != tc.kind || !slices.Equal(got, tc.path) {
			t.Errorf("ParseKey(%q) = %v, %q, %v, want %v, %q", tc.in, kind, got, err, tc.kind, tc.path)
		}
	}
	for _, in := range []string{
		"model", "other:x", "settings:", "settings:a..b", "settings:.a",
		"settings:a.", `settings:a\`, `settings:a\b`,
	} {
		if _, got, err := ParseKey(in); err == nil || !strings.Contains(err.Error(), in) {
			t.Errorf("ParseKey(%q) = %q, %v, want an error with the key", in, got, err)
		}
	}
}

func TestKeyRoundTrip(t *testing.T) {
	for _, p := range [][]string{path("env", "FOO"), path("mcpServers", "my.server"), path(`a\b`, "c")} {
		_, got, err := ParseKey("settings:" + Key(p))
		if err != nil || !slices.Equal(got, p) {
			t.Errorf("ParseKey of Key(%q) = %q, %v", p, got, err)
		}
	}
}

func TestKindString(t *testing.T) {
	if Settings.String() != "settings" || Global.String() != "global" {
		t.Errorf("String() = %q, %q", Settings, Global)
	}
}

func TestGetSet(t *testing.T) {
	obj := object(`{"env":{"A":"1"},"model":"m","gone":null}`)
	for _, tc := range []struct {
		path []string
		want any
		ok   bool
	}{
		{path("env", "A"), "1", true},
		{path("env", "B"), nil, false},
		{path("model", "x"), nil, false},
		{path("gone"), nil, true},
		{path("gone", "x"), nil, false},
	} {
		if got, ok := Get(obj, tc.path); got != tc.want || ok != tc.ok {
			t.Errorf("Get(%q) = %v, %v, want %v, %v", tc.path, got, ok, tc.want, tc.ok)
		}
	}

	obj = object(`{}`)
	if err := Set(obj, path("env", "A"), "1"); err != nil || !reflect.DeepEqual(obj, object(`{"env":{"A":"1"}}`)) {
		t.Errorf("Set = %v, %v", obj, err)
	}
	if err := Set(obj, path("env", "B"), "2"); err != nil || !reflect.DeepEqual(obj, object(`{"env":{"A":"1","B":"2"}}`)) {
		t.Errorf("Set beside = %v, %v", obj, err)
	}

	for _, before := range []string{`{"env":"x"}`, `{"env":null}`} {
		obj = object(before)
		err := Set(obj, path("env", "A"), "1")
		if err == nil || !strings.HasPrefix(err.Error(), "env: ") {
			t.Errorf("Set on %s: err = %v, want one naming env", before, err)
		}
		if !reflect.DeepEqual(obj, object(before)) {
			t.Errorf("Set on %s changed it: %v", before, obj)
		}
	}
}

func TestUnit(t *testing.T) {
	for key, want := range map[string]string{
		"settings:model":                       "model",
		"settings:statusLine":                  "statusLine",
		"settings:statusLine.command":          "statusLine",
		"settings:statusLine.a.b":              "statusLine",
		"settings:env":                         "env",
		"settings:env.A":                       "env.A",
		"settings:env.A.b":                     "env.A",
		"settings:modelSettings.m":             "modelSettings.m",
		"settings:modelSettings.m.window":      "modelSettings.m.window",
		"settings:modelSettings.m.window.x":    "modelSettings.m.window",
		"settings:permissions":                 "permissions",
		"settings:permissions.allow":           "permissions.allow",
		"settings:permissions.allow.0":         "permissions.allow",
		"settings:hooks.PreToolUse.0.hooks":    "hooks.PreToolUse",
		"settings:deniedMcpServers.0":          "deniedMcpServers",
		"global:mcpServers":                    "mcpServers",
		`global:mcpServers.my\.server`:         `mcpServers.my\.server`,
		`global:mcpServers.my\.server.command`: `mcpServers.my\.server`,
		"global:env.A":                         "env",
	} {
		kind, path, err := ParseKey(key)
		if err != nil {
			t.Fatal(err)
		}
		if got := Key(Unit(kind, path)); got != want {
			t.Errorf("Unit of %s is %s, want %s", key, got, want)
		}
	}
}
