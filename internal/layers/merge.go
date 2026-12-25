package layers

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// Managed is the merged result. Values holds nil where a file says null.
type Managed struct {
	Kind   Kind
	Values map[string]any
	source map[string]string // pathKey(path) -> Layer.Name
	// members are the members of each set, each with the layer that first
	// gave it.
	members map[string][]member // pathKey(path of the set) -> members
}

type member struct {
	value any
	layer string
}

// Source is the Name of the layer the value at path came from: the last
// layer that set that key, or for a member of a set the first that gave it.
// It is "" for a path that is not managed.
func (m *Managed) Source(path []string) string {
	return m.source[pathKey(path)]
}

// sourceOfMember is the Name of the layer that first gave member to the set
// at path, or "" if none did.
func (m *Managed) sourceOfMember(path []string, member any) string {
	for _, have := range m.members[pathKey(path)] {
		if Equal(have.value, member) {
			return have.layer
		}
	}
	return ""
}

// Empty reports whether nothing is managed.
func (m *Managed) Empty() bool {
	return len(m.Values) == 0
}

// Merge merges layers in order by the rule of each key. A Global
// layer may hold only what CheckGlobal allows.
func Merge(kind Kind, ls []Layer) (*Managed, error) {
	m := &Managed{
		Kind:    kind,
		Values:  map[string]any{},
		source:  map[string]string{},
		members: map[string][]member{},
	}
	for _, l := range ls {
		if err := m.add(l); err != nil {
			return nil, err
		}
	}
	return m, nil
}

// With is m with one more layer merged over it. m stays as it is.
func (m *Managed) With(l Layer) (*Managed, error) {
	out := &Managed{
		Kind:    m.Kind,
		Values:  clone(m.Values).(map[string]any),
		source:  maps.Clone(m.source),
		members: maps.Clone(m.members),
	}
	for key, list := range out.members {
		out.members[key] = slices.Clip(list)
	}
	if err := out.add(l); err != nil {
		return nil, err
	}
	return out, nil
}

// clone is a copy of a decoded JSON value that put may merge into: its
// objects are new ones, and to append to a list of it makes a new list.
func clone(v any) any {
	switch v := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(v))
		for name, value := range v {
			out[name] = clone(value)
		}
		return out
	case []any:
		return slices.Clip(v)
	}
	return v
}

// add merges the layer l over what m has.
func (m *Managed) add(l Layer) error {
	if m.Kind == Global {
		if err := CheckGlobal(l.Values); err != nil {
			return fmt.Errorf("%s: %w", l.Name, err)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(l.Values)) {
		if err := m.put(m.Values, []string{name}, l.Values[name], l.Name); err != nil {
			return fmt.Errorf("%s: %w", l.Name, err)
		}
	}
	return nil
}

// put merges the value a layer has at path into parent, the merged object
// that holds the last name of path. The objects and lists merged into are
// Managed's own: a layer's values are never changed.
func (m *Managed) put(parent map[string]any, path []string, value any, layer string) error {
	name, key := path[len(path)-1], pathKey(path)
	r := ruleFor(m.Kind, path)
	if value == nil || r == replace {
		m.forgetUnder(key)
		parent[name] = value
		m.source[key] = layer
		return nil
	}
	switch r {
	case byEntry:
		entries, ok := value.(map[string]any)
		if !ok {
			return wrongShape(path, "not an object")
		}
		have, ok := parent[name].(map[string]any)
		if !ok {
			have = map[string]any{}
			parent[name] = have
		}
		m.source[key] = layer
		for _, entry := range slices.Sorted(maps.Keys(entries)) {
			if err := m.put(have, append(slices.Clip(path), entry), entries[entry], layer); err != nil {
				return err
			}
		}
	case set:
		list, ok := value.([]any)
		if !ok {
			return wrongShape(path, "not a list")
		}
		have, ok := parent[name].([]any)
		if !ok {
			have = []any{}
		}
		// The set's source is the first layer that gave it a member, or
		// while it has none the first that named it.
		if len(have) == 0 && (len(list) > 0 || !ok) {
			m.source[key] = layer
		}
		for _, v := range list {
			// null means "must be absent", which a member cannot say.
			if v == nil {
				return wrongShape(path, "null in a list that is merged as a set")
			}
			if !slices.ContainsFunc(have, func(w any) bool { return Equal(v, w) }) {
				have = append(have, v)
				m.members[key] = append(m.members[key], member{v, layer})
			}
		}
		parent[name] = have
	}
	return nil
}

// forgetUnder drops what is recorded about the members of the key and about
// everything below it, for a value that takes the place of them all.
func (m *Managed) forgetUnder(key string) {
	below := key + pathSep
	gone := func(k string) bool { return k == key || strings.HasPrefix(k, below) }
	maps.DeleteFunc(m.source, func(k, _ string) bool { return gone(k) })
	maps.DeleteFunc(m.members, func(k string, _ []member) bool { return gone(k) })
}

// pathSep parts the names of a path in pathKey. It is a character no name
// in a settings file has, as a name can have dots in it.
const pathSep = "\x00"

func pathKey(path []string) string {
	return strings.Join(path, pathSep)
}

func wrongShape(path []string, what string) error {
	return errors.New(strings.Join(path, ".") + ": " + what)
}
