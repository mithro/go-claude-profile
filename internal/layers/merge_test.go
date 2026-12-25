package layers

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// object decodes a JSON object as Load does.
func object(s string) map[string]any {
	dec := json.NewDecoder(strings.NewReader(s))
	dec.UseNumber()
	var v map[string]any
	if err := dec.Decode(&v); err != nil {
		panic(err)
	}
	return v
}

func layer(name, s string) Layer {
	return Layer{Name: name, Values: object(s)}
}

func merge(t *testing.T, kind Kind, ls ...Layer) *Managed {
	t.Helper()
	m, err := Merge(kind, ls)
	if err != nil {
		t.Fatal(err)
	}
	if m.Kind != kind {
		t.Fatalf("Kind = %v, want %v", m.Kind, kind)
	}
	return m
}

func checkValues(t *testing.T, m *Managed, want string) {
	t.Helper()
	if !reflect.DeepEqual(m.Values, object(want)) {
		got, _ := json.Marshal(m.Values)
		t.Errorf("Values = %s, want %s", got, want)
	}
}

func checkSource(t *testing.T, m *Managed, want string, path ...string) {
	t.Helper()
	if got := m.Source(path); got != want {
		t.Errorf("Source(%q) = %q, want %q", path, got, want)
	}
}

func TestMergeReplace(t *testing.T) {
	m := merge(t, Settings,
		layer("a", `{"model":"opus","statusLine":{"type":"command","command":"x"}}`),
		layer("b", `{"model":"sonnet","statusLine":{"type":"command"}}`))
	checkValues(t, m, `{"model":"sonnet","statusLine":{"type":"command"}}`)
	checkSource(t, m, "b", "model")
	checkSource(t, m, "b", "statusLine")
	checkSource(t, m, "", "outputStyle")
}

func TestMergeByEntry(t *testing.T) {
	a := layer("a", `{"env":{"A":"1","B":"2"}}`)
	m := merge(t, Settings, a, layer("b", `{"env":{"B":"3","C":null}}`))
	checkValues(t, m, `{"env":{"A":"1","B":"3","C":null}}`)
	checkSource(t, m, "a", "env", "A")
	checkSource(t, m, "b", "env", "B")
	checkSource(t, m, "b", "env", "C")
	if !reflect.DeepEqual(a.Values, object(`{"env":{"A":"1","B":"2"}}`)) {
		t.Errorf("the layer given to Merge was changed: %v", a.Values)
	}
}

func TestMergeNested(t *testing.T) {
	m := merge(t, Settings,
		layer("a", `{"modelSettings":{"m":{"x":1,"y":2}}}`),
		layer("b", `{"modelSettings":{"m":{"y":3}}}`))
	checkValues(t, m, `{"modelSettings":{"m":{"x":1,"y":3}}}`)
	checkSource(t, m, "a", "modelSettings", "m", "x")
	checkSource(t, m, "b", "modelSettings", "m", "y")

	m = merge(t, Settings,
		layer("a", `{"permissions":{"defaultMode":"plan","allow":["A"]}}`),
		layer("b", `{"permissions":{"allow":["B","A"]}}`))
	checkValues(t, m, `{"permissions":{"defaultMode":"plan","allow":["A","B"]}}`)
	checkSource(t, m, "a", "permissions", "defaultMode")
	checkSource(t, m, "a", "permissions", "allow")
	for member, want := range map[string]string{"A": "a", "B": "b", "C": ""} {
		if got := m.sourceOfMember([]string{"permissions", "allow"}, member); got != want {
			t.Errorf("sourceOfMember(%q) = %q, want %q", member, got, want)
		}
	}
}

func TestMergeHooks(t *testing.T) {
	const g1 = `{"matcher":"A","hooks":[{"type":"command","command":"one","timeout":1}]}`
	const g1again = `{"hooks":[{"command":"one","timeout":1.0,"type":"command"}],"matcher":"A"}`
	const g2 = `{"matcher":"B","hooks":[]}`
	const g3 = `{"matcher":"C","hooks":[]}`
	m := merge(t, Settings,
		layer("a", `{"hooks":{"Stop":[`+g1+`]}}`),
		layer("b", `{"hooks":{"Stop":[`+g1again+`,`+g2+`],"PreToolUse":[`+g3+`]}}`))
	checkValues(t, m, `{"hooks":{"Stop":[`+g1+`,`+g2+`],"PreToolUse":[`+g3+`]}}`)
	checkSource(t, m, "a", "hooks", "Stop")
	checkSource(t, m, "b", "hooks", "PreToolUse")
	if got := m.sourceOfMember([]string{"hooks", "Stop"}, object(g1again)); got != "a" {
		t.Errorf("sourceOfMember(g1) = %q, want a", got)
	}
}

// The source of a set is the first layer that gave it a member.
func TestMergeSetSourceSkipsEmptyList(t *testing.T) {
	m := merge(t, Settings,
		layer("a", `{"permissions":{"allow":[]}}`),
		layer("b", `{"permissions":{"allow":["B"]}}`),
		layer("c", `{"permissions":{"allow":["C"]}}`))
	checkSource(t, m, "b", "permissions", "allow")
}

func TestMergeNullOverValueAndBack(t *testing.T) {
	m := merge(t, Settings, layer("a", `{"model":"x"}`), layer("b", `{"model":null}`))
	checkValues(t, m, `{"model":null}`)
	checkSource(t, m, "b", "model")

	m = merge(t, Settings, layer("a", `{"model":null}`), layer("b", `{"model":"y"}`))
	checkValues(t, m, `{"model":"y"}`)

	m = merge(t, Settings, layer("a", `{"env":{"A":"1"}}`), layer("b", `{"env":null}`))
	checkValues(t, m, `{"env":null}`)
	checkSource(t, m, "b", "env")
	checkSource(t, m, "", "env", "A")

	m = merge(t, Settings, layer("a", `{"env":{"A":"1"}}`), layer("b", `{"env":null}`), layer("c", `{"env":{"B":"2"}}`))
	checkValues(t, m, `{"env":{"B":"2"}}`)
	checkSource(t, m, "c", "env")
	checkSource(t, m, "", "env", "A")

	m = merge(t, Settings,
		layer("a", `{"permissions":{"allow":["A"]}}`),
		layer("b", `{"permissions":null}`),
		layer("c", `{"permissions":{"allow":["C"]}}`))
	checkValues(t, m, `{"permissions":{"allow":["C"]}}`)
	checkSource(t, m, "c", "permissions", "allow")
	if got := m.sourceOfMember([]string{"permissions", "allow"}, "A"); got != "" {
		t.Errorf("sourceOfMember(A) = %q, want none", got)
	}
}

func TestMergeGlobal(t *testing.T) {
	m := merge(t, Global,
		layer("a", `{"mcpServers":{"p":{"type":"http","url":"u","headers":{"h":"1"}}},"theme":"dark"}`),
		layer("b", `{"mcpServers":{"q":null,"p":{"type":"http","url":"v"}}}`))
	checkValues(t, m, `{"mcpServers":{"p":{"type":"http","url":"v"},"q":null},"theme":"dark"}`)
	checkSource(t, m, "b", "mcpServers", "p")
	checkSource(t, m, "a", "theme")

	// The rules of settings.json are not those of .claude.json.
	m = merge(t, Global, layer("a", `{"env":"x"}`))
	checkValues(t, m, `{"env":"x"}`)
}

// A key with a dot in its name is not the same as two keys.
func TestMergeDottedNames(t *testing.T) {
	m := merge(t, Settings,
		layer("a", `{"env":{"A.B":"1"}}`),
		layer("b", `{"env.A":{"B":"2"}}`))
	checkSource(t, m, "a", "env", "A.B")
}

func TestMergeWrongShape(t *testing.T) {
	for _, tc := range []struct {
		kind Kind
		json string
		key  string
	}{
		{Settings, `{"env":"x"}`, "env"},
		{Settings, `{"permissions":[]}`, "permissions"},
		{Settings, `{"permissions":{"allow":{}}}`, "permissions.allow"},
		{Settings, `{"hooks":{"Stop":{}}}`, "hooks.Stop"},
		{Settings, `{"permissions":{"allow":["A",null]}}`, "permissions.allow"},
		{Settings, `{"hooks":{"Stop":[null]}}`, "hooks.Stop"},
		{Settings, `{"modelSettings":{"m":1}}`, "modelSettings.m"},
		{Global, `{"mcpServers":[]}`, "mcpServers"},
	} {
		_, err := Merge(tc.kind, []Layer{layer("bad.json", tc.json)})
		if err == nil || !strings.Contains(err.Error(), "bad.json: "+tc.key+": ") {
			t.Errorf("Merge of %s: err = %v, want one with bad.json and %s", tc.json, err, tc.key)
		}
	}
}

func TestMergeEmpty(t *testing.T) {
	m := merge(t, Settings)
	if !m.Empty() || m.Values == nil {
		t.Errorf("Empty() = %v, Values = %v", m.Empty(), m.Values)
	}
	if merge(t, Settings, layer("a", `{"model":null}`)).Empty() {
		t.Error("a key that must be absent is managed, but Empty() is true")
	}
}

func TestRuleKinds(t *testing.T) {
	for _, tc := range []struct {
		kind         Kind
		path         []string
		set, byEntry bool
	}{
		{Settings, []string{"env"}, false, true},
		{Settings, []string{"modelSettings", "m"}, false, true},
		{Settings, []string{"permissions", "allow"}, true, false},
		{Settings, []string{"hooks"}, false, true},
		{Settings, []string{"hooks", "Stop"}, true, false},
		{Settings, []string{"model"}, false, false},
		{Settings, []string{"sandbox", "network"}, false, false},
		{Settings, []string{"mcpServers"}, false, false},
		{Global, []string{"mcpServers"}, false, true},
		{Global, []string{"mcpServers", "p"}, false, false},
		{Global, []string{"env"}, false, false},
	} {
		if got := IsSet(tc.kind, tc.path); got != tc.set {
			t.Errorf("IsSet(%v, %q) = %v, want %v", tc.kind, tc.path, got, tc.set)
		}
		if got := IsByEntry(tc.kind, tc.path); got != tc.byEntry {
			t.Errorf("IsByEntry(%v, %q) = %v, want %v", tc.kind, tc.path, got, tc.byEntry)
		}
	}
}

func TestMergeGlobalRefusesState(t *testing.T) {
	_, err := Merge(Global, []Layer{layer("g", `{"theme":"dark"}`), layer("h", `{"projects":{}}`)})
	if err == nil || !strings.HasPrefix(err.Error(), "h: projects: ") {
		t.Errorf("Merge: err = %v, want one with h and projects", err)
	}
	// settings.json has no such keys of its own.
	merge(t, Settings, layer("h", `{"projects":{}}`))
}

func TestWith(t *testing.T) {
	m := merge(t, Settings, layer("a", `{"modelSettings":{"m":{"x":1}},"deniedMcpServers":["p","q","r"],"env":null}`))
	const before = `{"modelSettings":{"m":{"x":1}},"deniedMcpServers":["p","q","r"],"env":null}`
	// Two from the same one: neither may write into the other's lists.
	b, err := m.With(layer("b", `{"modelSettings":{"m":{"y":2}},"deniedMcpServers":["q","b"],"env":{"A":"1"}}`))
	if err != nil {
		t.Fatal(err)
	}
	c, err := m.With(layer("c", `{"deniedMcpServers":["c"]}`))
	if err != nil {
		t.Fatal(err)
	}
	checkValues(t, m, before)
	checkValues(t, b, `{"modelSettings":{"m":{"x":1,"y":2}},"deniedMcpServers":["p","q","r","b"],"env":{"A":"1"}}`)
	checkValues(t, c, `{"modelSettings":{"m":{"x":1}},"deniedMcpServers":["p","q","r","c"],"env":null}`)
	checkSource(t, m, "", "modelSettings", "m", "y")
	checkSource(t, b, "b", "modelSettings", "m", "y")
	checkSource(t, b, "a", "modelSettings", "m", "x")
	for want, in := range map[string]*Managed{"b": b, "c": c, "": m} {
		if got := in.sourceOfMember([]string{"deniedMcpServers"}, "b"); (want == "b") != (got == "b") {
			t.Errorf("%q: the member b is from %q", want, got)
		}
	}
	if _, err := m.With(layer("bad", `{"env":1}`)); err == nil || !strings.Contains(err.Error(), "bad: env") {
		t.Errorf("err = %v", err)
	}
	if _, err := merge(t, Global).With(layer("bad", `{"userID":"x"}`)); err == nil {
		t.Error("a Global layer is not checked")
	}
	checkValues(t, m, before)
}
