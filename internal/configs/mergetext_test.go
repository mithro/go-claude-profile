package configs

import (
	"encoding/json"
	"testing"

	"github.com/mithro/go-claude-profile/internal/layers"
)

// A key merged into the text of a settings file changes that key's bytes
// and no other: the order of the keys, the spacing, how the other values
// are written, a member a set has twice. A new key goes after the last of
// its object, a new member after the last of its set.
func TestMergeTextTouchesNothingElse(t *testing.T) {
	num := func(s string) any { return json.Number(s) }
	for name, tc := range map[string]struct {
		text  string
		key   string
		value any
		want  string
	}{
		"a value replaced": {
			"{\n    \"z\": 1.0,\n    \"model\":  \"opus\",\n    \"a\": [1, 1]\n}\n", "model", "sonnet",
			"{\n    \"z\": 1.0,\n    \"model\":  \"sonnet\",\n    \"a\": [1, 1]\n}\n"},
		"the same value, written another way": {
			`{"n": 1.0, "s": "\u00e9"}`, "n", num("1"),
			`{"n": 1.0, "s": "\u00e9"}`},
		"a new key": {
			"{\n  \"z\": \"\\ud800\",\n  \"a\": 2\n}\n", "model", "sonnet",
			"{\n  \"z\": \"\\ud800\",\n  \"a\": 2,\n  \"model\": \"sonnet\"\n}\n"},
		"a new key that is an object": {
			"{\n  \"z\": 1\n}\n", "statusLine", map[string]any{"type": "command", "command": "x<y"},
			"{\n  \"z\": 1,\n  \"statusLine\": {\n    \"command\": \"x<y\",\n    \"type\": \"command\"\n  }\n}\n"},
		"a new key on one line": {
			`{"z": 1}`, "statusLine", map[string]any{"type": "command"},
			`{"z": 1,"statusLine": {"type":"command"}}`},
		"an entry of an object": {
			"{\n  \"env\": {\n    \"B\": \"old\",\n    \"A\": \"\\ud800\"\n  },\n  \"z\": 1\n}\n", "env.B", "new",
			"{\n  \"env\": {\n    \"B\": \"new\",\n    \"A\": \"\\ud800\"\n  },\n  \"z\": 1\n}\n"},
		"a new entry of an object": {
			"{\n  \"env\": {\n    \"B\": \"old\"\n  },\n  \"z\": 1\n}\n", "env.C", num("2.50"),
			"{\n  \"env\": {\n    \"B\": \"old\",\n    \"C\": 2.50\n  },\n  \"z\": 1\n}\n"},
		"an object merged by entry, given whole": {
			`{"env": {"B": "old", "A": 1.0}, "z": 1}`, "env", map[string]any{"B": "new", "A": num("1")},
			`{"env": {"B": "new", "A": 1.0}, "z": 1}`},
		"an object that is not there": {
			`{"z": 1}`, "env.C", "c",
			`{"z": 1,"env": {"C":"c"}}`},
		"an object that is null": {
			`{"env": null, "z": 1}`, "env.C", "c",
			`{"env": {"C":"c"}, "z": 1}`},
		"new members of a set": {
			"{\n  \"permissions\": {\n    \"allow\": [\n      \"B\",\n      \"B\",\n      \"A\"\n    ],\n    \"deny\": [\"x\"]\n  }\n}\n",
			"permissions.allow", []any{"A", "C", "C", "D"},
			"{\n  \"permissions\": {\n    \"allow\": [\n      \"B\",\n      \"B\",\n      \"A\",\n      \"C\",\n      \"D\"\n    ],\n    \"deny\": [\"x\"]\n  }\n}\n"},
		"new members of a set on one line": {
			`{"permissions": {"allow": ["B", "A"], "deny": ["x"]}}`, "permissions.deny", []any{"y", "x"},
			`{"permissions": {"allow": ["B", "A"], "deny": ["x", "y"]}}`},
		"no new member": {
			`{"permissions": {"allow": ["B",   "B"]}}`, "permissions.allow", []any{"B"},
			`{"permissions": {"allow": ["B",   "B"]}}`},
		"a member of an empty set": {
			`{"permissions": {"allow": [ ]}}`, "permissions.allow", []any{"B"},
			`{"permissions": {"allow": ["B"]}}`},
		"a set through its object": {
			`{"permissions": {"allow": ["B"], "defaultMode": "plan"}}`, "permissions", map[string]any{"allow": []any{"C"}, "defaultMode": "ask"},
			`{"permissions": {"allow": ["B", "C"], "defaultMode": "ask"}}`},
		"of a key that is there twice, the last": {
			`{"model": "a", "model": "b"}`, "model", "c",
			`{"model": "a", "model": "c"}`},
	} {
		kind, path, err := layers.ParseKey("settings:" + tc.key)
		if err != nil {
			t.Fatal(err)
		}
		got, err := MergeText([]byte(tc.text), kind, path, tc.value)
		if err != nil || string(got) != tc.want {
			t.Errorf("%s: %v\n got %s\nwant %s", name, err, got, tc.want)
		}
	}
	for _, bad := range []string{``, `[]`, `{"a":1`, `null`} {
		if got, err := MergeText([]byte(bad), layers.Settings, []string{"model"}, "x"); err == nil {
			t.Errorf("MergeText of %q: %s", bad, got)
		}
	}
}
