package layers

import (
	"errors"
	"fmt"
	"strings"
)

// kindNames are the names of the kinds, as ParseKey reads them.
var kindNames = map[Kind]string{Settings: "settings", Global: "global"}

// String is "settings" or "global".
func (k Kind) String() string {
	return kindNames[k]
}

// ParseKey reads "settings:env.FOO" or "global:mcpServers.my\.server".
// The part before the colon is "settings" or "global". After it dots part
// the names, and a backslash makes a dot or a backslash part of a name.
func ParseKey(s string) (Kind, []string, error) {
	prefix, rest, ok := strings.Cut(s, ":")
	for kind, name := range kindNames {
		if !ok || prefix != name {
			continue
		}
		path, err := parsePath(rest)
		if err != nil {
			return 0, nil, fmt.Errorf("%s: %w", s, err)
		}
		return kind, path, nil
	}
	return 0, nil, fmt.Errorf(`%s: a key starts with "settings:" or "global:"`, s)
}

// parsePath reads the part of a key that follows the kind.
func parsePath(s string) ([]string, error) {
	var path []string
	var name strings.Builder
	end := func() error {
		if name.Len() == 0 {
			return errors.New("an empty name in the key")
		}
		path = append(path, name.String())
		name.Reset()
		return nil
	}
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '.':
			if err := end(); err != nil {
				return nil, err
			}
		case '\\':
			i++
			if i == len(s) || s[i] != '.' && s[i] != '\\' {
				return nil, errors.New("a backslash is only for a dot or a backslash")
			}
			name.WriteByte(s[i])
		default:
			name.WriteByte(s[i])
		}
	}
	if err := end(); err != nil {
		return nil, err
	}
	return path, nil
}

// escape marks what parsePath would take to be more than part of a name.
var escape = strings.NewReplacer(`\`, `\\`, `.`, `\.`)

// Key writes a path as ParseKey reads it, without the "kind:" part.
func Key(path []string) string {
	names := make([]string, len(path))
	for i, name := range path {
		names[i] = escape.Replace(name)
	}
	return strings.Join(names, ".")
}

// Get is the value at path in obj; ok is false when it is not there.
func Get(obj map[string]any, path []string) (v any, ok bool) {
	v = obj
	for _, name := range path {
		object, isObject := v.(map[string]any)
		if !isObject {
			return nil, false
		}
		if v, ok = object[name]; !ok {
			return nil, false
		}
	}
	return v, true
}

// Set puts v at path, which has at least one name, in obj, making the
// objects on the way. It is an error when something on the way is not an
// object, and obj is then as it was.
func Set(obj map[string]any, path []string, v any) error {
	for i, name := range path[:len(path)-1] {
		have, ok := obj[name]
		if !ok {
			have = map[string]any{}
			obj[name] = have
		}
		if obj, ok = have.(map[string]any); !ok {
			return errors.New(Key(path[:i+1]) + ": not an object")
		}
	}
	obj[path[len(path)-1]] = v
	return nil
}
