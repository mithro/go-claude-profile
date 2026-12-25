package layers

import (
	"maps"
	"slices"
)

// What a drift is.
const (
	Missing = "missing" // managed with a value, not in the object
	Differs = "differs"
	Present = "present, and must be absent" // managed as null
	Lacks   = "lacks a member"              // a set without one of its managed members
)

// Drift is one managed key that an object does not have as managed.
type Drift struct {
	Path   []string
	What   string
	Source string // Managed.Source of the key (of the member, for Lacks)
	// Have and Want are the two values (Want the missing member, for
	// Lacks); both nil for a Secret one.
	Have, Want any
	Secret     bool
}

// Secret reports whether a value at path may hold a token: anything
// under env (Settings), and anything under mcpServers.<name> (Global).
// env and mcpServers themselves hold all of those, so they are secret too.
func Secret(kind Kind, path []string) bool {
	if len(path) == 0 {
		return false
	}
	switch kind {
	case Settings:
		return path[0] == "env"
	case Global:
		return path[0] == "mcpServers"
	}
	return false
}

// Diff lists where have is not as m manages it, in key order. A nil have
// is an empty object.
func Diff(m *Managed, have map[string]any) []Drift {
	_, drifts := Apply(m, have)
	return drifts
}

// Apply returns a copy of have with every managed key as m has it, and
// the drifts it mended. Keys m does not name are the same values.
func Apply(m *Managed, have map[string]any) (map[string]any, []Drift) {
	w := &walk{m: m}
	out := w.object(nil, m.Values, have)
	return out, w.drifts
}

// walk goes through the managed keys beside an object, as deep as the rules
// do, and gathers the drifts it finds. It changes neither.
type walk struct {
	m      *Managed
	drifts []Drift
}

// object is a copy of have, the object at path, with the keys of want as
// they are managed.
func (w *walk) object(path []string, want, have map[string]any) map[string]any {
	out := maps.Clone(have)
	if out == nil {
		out = map[string]any{}
	}
	for _, name := range slices.Sorted(maps.Keys(want)) {
		w.key(append(slices.Clip(path), name), want[name], out)
	}
	return out
}

// key makes the key at path, the last name of which is in out, as want
// manages it.
func (w *walk) key(path []string, want any, out map[string]any) {
	name := path[len(path)-1]
	have, ok := out[name]
	switch {
	case want == nil:
		if ok {
			w.drift(path, Present, have, nil)
			delete(out, name)
		}
	case IsByEntry(w.m.Kind, path):
		entries := want.(map[string]any)
		object, isObject := have.(map[string]any)
		if ok && !isObject {
			if !w.needs(path, want) {
				return
			}
			w.drift(path, Differs, have, want)
			// The one drift stands for all that was not there.
			out[name] = (&walk{m: w.m}).object(path, entries, nil)
			return
		}
		result := w.object(path, entries, object)
		switch {
		case len(result) > 0:
			out[name] = result
		case len(object) > 0: // emptied of what must be absent
			delete(out, name)
		}
	case IsSet(w.m.Kind, path):
		members := want.([]any)
		if len(members) == 0 {
			return
		}
		list, isList := have.([]any)
		if ok && !isList {
			w.drift(path, Differs, have, want)
			out[name] = slices.Clone(members)
			return
		}
		list = slices.Clip(list)
		for _, v := range members {
			if !slices.ContainsFunc(list, func(x any) bool { return Equal(v, x) }) {
				w.drift(path, Lacks, nil, v)
				w.drifts[len(w.drifts)-1].Source = w.m.sourceOfMember(path, v)
				list = append(list, v)
			}
		}
		out[name] = list
	case !ok:
		w.drift(path, Missing, nil, want)
		out[name] = want
	case !Equal(have, want):
		w.drift(path, Differs, have, want)
		out[name] = want
	}
}

// needs reports whether want, managed at path, asks for anything to be
// there. An object merged by entry or a set with nothing in it does not,
// and nor does what must be absent.
func (w *walk) needs(path []string, want any) bool {
	switch {
	case want == nil:
		return false
	case IsByEntry(w.m.Kind, path):
		for name, v := range want.(map[string]any) {
			if w.needs(append(slices.Clip(path), name), v) {
				return true
			}
		}
		return false
	case IsSet(w.m.Kind, path):
		return len(want.([]any)) > 0
	}
	return true
}

func (w *walk) drift(path []string, what string, have, want any) {
	d := Drift{Path: path, What: what, Source: w.m.Source(path), Have: have, Want: want}
	if Secret(w.m.Kind, path) {
		d.Secret, d.Have, d.Want = true, nil, nil
	}
	w.drifts = append(w.drifts, d)
}
