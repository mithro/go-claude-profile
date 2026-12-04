package discovery

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestDecodeJSON(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want any
		err  bool
	}{
		{"plain", `{"a": [1, "x", true, null]}`, map[string]any{"a": []any{1.0, "x", true, nil}}, false},
		{"NaN and infinities are null", `{"a": NaN, "b": [Infinity, -Infinity], "c":-Infinity}`,
			map[string]any{"a": nil, "b": []any{nil, nil}, "c": nil}, false},
		{"out of range numbers are null", `{"a": 1e400, "b": -1e400, "c": 1e-400}`,
			map[string]any{"a": nil, "b": nil, "c": 0.0}, false},
		{"words inside strings are kept", `{"NaN": "Infinity \"NaN\" -Infinity"}`,
			map[string]any{"NaN": `Infinity "NaN" -Infinity`}, false},
		{"big integers", `{"a": 13385000000000000}`, map[string]any{"a": 13385000000000000.0}, false},
		{"trailing data", `{} {}`, nil, true},
		{"broken", `{"a": NaNx}`, nil, true},
		{"not JSON", `{not json`, nil, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := decodeJSON([]byte(tc.in))
			if (err != nil) != tc.err {
				t.Fatalf("err = %v", err)
			}
			if !tc.err && !reflect.DeepEqual(got, tc.want) {
				t.Errorf("got %#v, want %#v", got, tc.want)
			}
		})
	}
}

// One odd value does not cost the whole Preferences, and the report stays
// valid JSON.
func TestNonFiniteInPreferences(t *testing.T) {
	w := newWorld(t)
	udd := filepath.Join(w.r.ConfigHome, "odd")
	w.write(filepath.Join(udd, "Local State"),
		`{"profile": {"info_cache": {"Default": {"name": "Odd", "avatar": NaN}}}, "x": 1e400}`)
	w.write(filepath.Join(udd, "Default", "Preferences"), `{"extensions": {"settings": {"`+ExtensionID+
		`": {"manifest": {"version": "1.0"}, "disable_reasons": [NaN, 1e400, -Infinity, 1]}}}, "y": Infinity}`)
	rep := Collect(w.r)
	if len(rep.Errors) != 0 {
		t.Fatalf("errors: %+v", rep.Errors)
	}
	p := profileByDir(t, find(t, rep, udd), "Default")
	e := p.ClaudeExtension
	if deref(p.Name) != "Odd" || !e.Installed || *e.Enabled || !reflect.DeepEqual(e.DisableReasons, []any{nil, nil, nil, 1.0}) {
		t.Errorf("profile = %+v, extension = %+v", p, e)
	}
	out, err := json.Marshal(rep)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "NaN") || strings.Contains(string(out), "Inf") {
		t.Errorf("non-finite number in %s", out)
	}
}

func TestPlain(t *testing.T) {
	long := strings.Repeat("x", 300)
	in := []any{1.0, nil, true, long, []any{2.0}, map[string]any{"a": 1.0}}
	want := []any{1.0, nil, true, strings.Repeat("x", 200), "?", "?"}
	for i := 0; i < 20; i++ {
		in = append(in, float64(i))
	}
	for i := 0; i < 10; i++ {
		want = append(want, float64(i))
	}
	if got := plain(in); !reflect.DeepEqual(got, want) {
		t.Errorf("list: got %v", got)
	}
	for _, tc := range []struct{ in, want any }{
		{long, strings.Repeat("x", 200)},
		{strings.Repeat("é", 250), strings.Repeat("é", 200)},
		{map[string]any{}, "?"},
		{3.0, 3.0},
		{nil, nil},
	} {
		if got := plain(tc.in); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("plain(%.20v) = %.20v", tc.in, got)
		}
	}
}

// A value nested far deeper than Chrome writes is cut down to "?".
func TestDeeplyNestedValue(t *testing.T) {
	w := newWorld(t)
	udd := w.userDataDir(filepath.Join(w.r.ConfigHome, "deep"), map[string]profileSpec{"Default": {}})
	deep := strings.Repeat("[", 3000) + strings.Repeat("]", 3000)
	w.write(filepath.Join(udd, "Default", "Preferences"), `{"extensions": {"settings": {"`+ExtensionID+
		`": {"disable_reasons": [`+deep+`]}}}}`)
	rep := Collect(w.r)
	e := profileByDir(t, find(t, rep, udd), "Default").ClaudeExtension
	if !e.Installed || *e.Enabled || !reflect.DeepEqual(e.DisableReasons, []any{"?"}) {
		t.Errorf("extension = %+v, errors %+v", e, rep.Errors)
	}
}
