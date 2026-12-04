package config

import (
	"errors"
	"reflect"
	"testing"

	"github.com/mithro/go-claude-profile/internal/colour"
)

func TestLoadAccounts(t *testing.T) {
	f, err := Load(writeConfig(t, `{"accounts": ["me@example.com",
		{"email": "claude@example.com", "color": {"light": "#eb6834", "dark": "#f07a4a", "xterm": 208}},
		{"email": "claude@example.org"}]}`), "/home/u")
	if err != nil {
		t.Fatal(err)
	}
	want := []Account{
		{Email: "me@example.com"},
		{Email: "claude@example.com", Color: &colour.Colour{Light: "#eb6834", Dark: "#f07a4a", Xterm: 208}},
		{Email: "claude@example.org"},
	}
	if !reflect.DeepEqual(f.Accounts, want) {
		t.Errorf("Accounts = %+v, want %+v", f.Accounts, want)
	}
	if got, want := f.AccountEmails(), []string{"me@example.com", "claude@example.com", "claude@example.org"}; !reflect.DeepEqual(got, want) {
		t.Errorf("AccountEmails = %q, want %q", got, want)
	}
}

func TestIsUnknownField(t *testing.T) {
	_, unknown := Load(writeConfig(t, `{"x": 1}`), "/home/u")
	_, nested := Load(writeConfig(t, `{"accounts": [{"email": "a@example.com", "colour": {}}]}`), "/home/u")
	_, limit := Load(writeConfig(t, `{"session_limits": {"Nice": "1"}}`), "/home/u")
	for name, tc := range map[string]struct {
		err  error
		want bool
	}{
		"unknown": {unknown, true}, "nested": {nested, true}, "rewrapped": {errors.New("wrapped: " + unknown.Error()), true},
		"limit": {limit, false}, "nil": {nil, false},
	} {
		if got := IsUnknownField(tc.err); got != tc.want {
			t.Errorf("%s: IsUnknownField(%v) = %v", name, tc.err, got)
		}
	}
}
