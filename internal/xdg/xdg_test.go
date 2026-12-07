package xdg

import "testing"

func TestDir(t *testing.T) {
	const dflt = "/h/.config"
	for value, want := range map[string]string{
		"":         dflt,
		"rel":      dflt,
		"./rel":    dflt,
		"../rel":   dflt,
		".":        dflt,
		"~/.cfg":   dflt,
		"/abs/cfg": "/abs/cfg",
		"/":        "/",
	} {
		if got := Dir(map[string]string{"XDG_CONFIG_HOME": value}, "XDG_CONFIG_HOME", dflt); got != want {
			t.Errorf("XDG_CONFIG_HOME=%q: Dir = %q, want %q", value, got, want)
		}
	}
	if got := Dir(nil, "XDG_CONFIG_HOME", dflt); got != dflt {
		t.Errorf("unset: Dir = %q, want %q", got, dflt)
	}
	// A variable with no default (XDG_RUNTIME_DIR): "" says there is none.
	if got := Dir(map[string]string{"XDG_RUNTIME_DIR": "run"}, "XDG_RUNTIME_DIR", ""); got != "" {
		t.Errorf("relative XDG_RUNTIME_DIR: Dir = %q, want none", got)
	}
}
