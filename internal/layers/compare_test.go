package layers

import (
	"encoding/json"
	"reflect"
	"testing"
)

const (
	g1 = `{"matcher":"A","hooks":[{"type":"command","command":"one"}]}`
	g2 = `{"matcher":"B","hooks":[]}`
)

func checkDiff(t *testing.T, m *Managed, have string, want ...Drift) {
	t.Helper()
	var h map[string]any
	if have != "" {
		h = object(have)
	}
	got := Diff(m, h)
	if len(got) == 0 && len(want) == 0 {
		return
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Diff with %s:\n got %#v\nwant %#v", have, got, want)
	}
}

func path(names ...string) []string {
	return names
}

func TestDiffNothingManagedIsNoDrift(t *testing.T) {
	checkDiff(t, merge(t, Settings), `{"model":"x","env":{"A":"1"}}`)
}

func TestDiffScalar(t *testing.T) {
	m := merge(t, Settings, layer("a", `{"model":"sonnet"}`), layer("b", `{"model":"opus"}`))
	missing := Drift{Path: path("model"), What: Missing, Source: "b", Want: "opus"}
	checkDiff(t, m, `{}`, missing)
	checkDiff(t, m, "", missing)
	checkDiff(t, m, `{"model":"x"}`, Drift{Path: path("model"), What: Differs, Source: "b", Have: "x", Want: "opus"})
	checkDiff(t, m, `{"model":"opus","other":1}`)
}

// A number written another way is the same number.
func TestDiffNumbers(t *testing.T) {
	checkDiff(t, merge(t, Settings, layer("b", `{"n":1.0}`)), `{"n":1}`)
}

func TestDiffNull(t *testing.T) {
	m := merge(t, Settings, layer("b", `{"model":null}`))
	checkDiff(t, m, `{"model":"x"}`, Drift{Path: path("model"), What: Present, Source: "b", Have: "x"})
	checkDiff(t, m, `{"model":null}`, Drift{Path: path("model"), What: Present, Source: "b"})
	checkDiff(t, m, `{}`)

	m = merge(t, Settings, layer("b", `{"env":{"A":null}}`))
	checkDiff(t, m, `{"env":{"A":"1","B":"2"}}`, Drift{Path: path("env", "A"), What: Present, Source: "b", Secret: true})
	checkDiff(t, m, `{}`)
	checkDiff(t, m, `{"env":[]}`)

	// The whole of env may hold a token too.
	m = merge(t, Settings, layer("b", `{"env":null}`))
	checkDiff(t, m, `{"env":{"A":"1"}}`, Drift{Path: path("env"), What: Present, Source: "b", Secret: true})
}

func TestDiffByEntryLeavesOthersAlone(t *testing.T) {
	m := merge(t, Settings, layer("b", `{"env":{"A":"1"}}`))
	checkDiff(t, m, `{"env":{"A":"1","MINE":"x"}}`)
	missing := Drift{Path: path("env", "A"), What: Missing, Source: "b", Secret: true}
	checkDiff(t, m, `{"env":{"MINE":"x"}}`, missing)
	checkDiff(t, m, `{}`, missing)
}

func TestDiffInKeyOrder(t *testing.T) {
	m := merge(t, Settings, layer("b", `{"model":"m","env":{"B":"2","A":"1"}}`))
	checkDiff(t, m, `{}`,
		Drift{Path: path("env", "A"), What: Missing, Source: "b", Secret: true},
		Drift{Path: path("env", "B"), What: Missing, Source: "b", Secret: true},
		Drift{Path: path("model"), What: Missing, Source: "b", Want: "m"})
}

// An object that is managed by entry, with no entries, manages nothing.
func TestDiffNoEntries(t *testing.T) {
	m := merge(t, Settings, layer("b", `{"env":{},"modelSettings":{"m":{}},"permissions":{"allow":[]}}`))
	for _, have := range []string{`{}`, `{"env":{}}`, `{"env":[],"modelSettings":1,"permissions":{"allow":{}}}`} {
		checkDiff(t, m, have)
		if out, _ := Apply(m, object(have)); !reflect.DeepEqual(out, object(have)) {
			t.Errorf("Apply to %s = %v, want no change", have, out)
		}
	}
}

func TestDiffSetContainsAtLeast(t *testing.T) {
	m := merge(t, Settings,
		layer("a", `{"permissions":{"allow":["A"]}}`),
		layer("b", `{"permissions":{"allow":["B"]}}`))
	lacks := func(member, source string) Drift {
		return Drift{Path: path("permissions", "allow"), What: Lacks, Source: source, Want: member}
	}
	checkDiff(t, m, `{"permissions":{"allow":["B","Z"]}}`, lacks("A", "a"))
	checkDiff(t, m, `{"permissions":{"allow":["Z","B","A"]}}`)
	checkDiff(t, m, `{}`, lacks("A", "a"), lacks("B", "b"))
}

func TestDiffHooks(t *testing.T) {
	m := merge(t, Settings, layer("b", `{"hooks":{"Stop":[`+g1+`]}}`))
	checkDiff(t, m, `{"hooks":{"Stop":[`+g2+`]}}`,
		Drift{Path: path("hooks", "Stop"), What: Lacks, Source: "b", Want: object(g1)})
	checkDiff(t, m, `{"hooks":{"Stop":[`+g2+`,`+g1+`]}}`)
}

var wrongShapes = []struct {
	managed, have string
	drift         Drift
}{
	{`{"env":{"A":"1"}}`, `{"env":[]}`,
		Drift{Path: path("env"), What: Differs, Source: "b", Secret: true}},
	{`{"permissions":{"allow":["A"]}}`, `{"permissions":"x"}`,
		Drift{Path: path("permissions"), What: Differs, Source: "b", Have: "x",
			Want: object(`{"allow":["A"]}`)}},
	{`{"permissions":{"allow":["A"]}}`, `{"permissions":{"allow":{}}}`,
		Drift{Path: path("permissions", "allow"), What: Differs, Source: "b",
			Have: map[string]any{}, Want: []any{"A"}}},
	// null is a value of the wrong shape as any other is.
	{`{"env":{"A":"1"}}`, `{"env":null}`,
		Drift{Path: path("env"), What: Differs, Source: "b", Secret: true}},
	{`{"permissions":{"allow":["A"]}}`, `{"permissions":{"allow":null}}`,
		Drift{Path: path("permissions", "allow"), What: Differs, Source: "b",
			Want: []any{"A"}}},
}

func TestDiffWrongShapeInProfile(t *testing.T) {
	for _, tc := range wrongShapes {
		checkDiff(t, merge(t, Settings, layer("b", tc.managed)), tc.have, tc.drift)
	}
}

func TestDiffGlobal(t *testing.T) {
	m := merge(t, Global, layer("b",
		`{"mcpServers":{"p":{"type":"http","url":"u"},"q":null},"theme":"dark"}`))
	checkDiff(t, m,
		`{"mcpServers":{"q":{"url":"v"},"mine":{"url":"w"}},"theme":"light","userID":"u"}`,
		Drift{Path: path("mcpServers", "p"), What: Missing, Source: "b", Secret: true},
		Drift{Path: path("mcpServers", "q"), What: Present, Source: "b", Secret: true},
		Drift{Path: path("theme"), What: Differs, Source: "b", Have: "light", Want: "dark"})
}

func TestSecret(t *testing.T) {
	for _, tc := range []struct {
		kind Kind
		path []string
		want bool
	}{
		{Settings, path("env"), true},
		{Settings, path("env", "A"), true},
		{Settings, path("model"), false},
		{Settings, path("mcpServers", "p"), false},
		{Global, path("mcpServers"), true},
		{Global, path("mcpServers", "p"), true},
		{Global, path("theme"), false},
		{Global, path("env"), false},
	} {
		if got := Secret(tc.kind, tc.path); got != tc.want {
			t.Errorf("Secret(%v, %q) = %v, want %v", tc.kind, tc.path, got, tc.want)
		}
	}
}

func TestApply(t *testing.T) {
	m := merge(t, Settings, layer("b", `{"model":"opus","env":{"A":"1","GONE":null},
		"permissions":{"allow":["A"]},"hooks":{"Stop":[`+g1+`]},"cleanupPeriodDays":null}`))
	const before = `{"model":"x","env":{"GONE":"1","MINE":"2"},
		"permissions":{"allow":["Z"],"defaultMode":"plan"},
		"hooks":{"Stop":[` + g2 + `]},"cleanupPeriodDays":30,"theme":"dark"}`
	have := object(before)
	// Room after the last member must not be written into.
	allow := append(make([]any, 0, 4), "Z")
	have["permissions"].(map[string]any)["allow"] = allow

	out, drifts := Apply(m, have)
	want := object(`{"model":"opus","env":{"A":"1","MINE":"2"},
		"permissions":{"allow":["Z","A"],"defaultMode":"plan"},
		"hooks":{"Stop":[` + g2 + `,` + g1 + `]},"theme":"dark"}`)
	if !reflect.DeepEqual(out, want) {
		got, _ := json.Marshal(out)
		t.Errorf("Apply = %s", got)
	}
	if left := Diff(m, out); len(left) != 0 {
		t.Errorf("Diff after Apply = %v", left)
	}
	if !reflect.DeepEqual(have, object(before)) || allow[:2][1] != nil {
		t.Errorf("Apply changed what it was given: %v, %v", have, allow[:2])
	}
	if !reflect.DeepEqual(drifts, Diff(m, have)) {
		t.Errorf("drifts = %v, want %v", drifts, Diff(m, have))
	}
}

func TestApplyToNil(t *testing.T) {
	out, _ := Apply(merge(t, Settings, layer("b", `{"env":{"A":"1","B":null}}`)), nil)
	if want := object(`{"env":{"A":"1"}}`); !reflect.DeepEqual(out, want) {
		t.Errorf("Apply = %v, want %v", out, want)
	}
}

func TestApplyRemovesAnEmptiedMap(t *testing.T) {
	m := merge(t, Settings, layer("b", `{"env":{"A":null},"modelSettings":{"m":{"x":null}}}`))
	out, _ := Apply(m, object(`{"env":{"A":"1"},"modelSettings":{"m":{"x":1}}}`))
	if len(out) != 0 {
		t.Errorf("Apply = %v, want an empty object", out)
	}
}

func TestApplyWrongShape(t *testing.T) {
	for _, tc := range wrongShapes {
		m := merge(t, Settings, layer("b", tc.managed))
		out, drifts := Apply(m, object(tc.have))
		if !reflect.DeepEqual(out, object(tc.managed)) {
			t.Errorf("Apply to %s = %v, want %s", tc.have, out, tc.managed)
		}
		if left := Diff(m, out); len(left) != 0 {
			t.Errorf("Diff after Apply = %v", left)
		}
		if !reflect.DeepEqual(drifts, []Drift{tc.drift}) {
			t.Errorf("drifts = %v, want %v", drifts, tc.drift)
		}
	}
}
