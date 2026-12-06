package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// The functions here change config.json for the user. The file is written
// by hand, so a change keeps every key the file has, in the order the file
// has them: only the value asked for is replaced. The layout is normalised
// (two-space indentation, a list of plain values on one line).

// member is one key of an object, in the file's order.
type member struct {
	key string
	val any
}

// object is a JSON object that remembers the order of its keys.
type object []member

func (o object) get(key string) (any, bool) {
	for _, m := range o {
		if m.key == key {
			return m.val, true
		}
	}
	return nil, false
}

// set replaces key's value, or adds the key at the end.
func (o *object) set(key string, val any) {
	for i, m := range *o {
		if m.key == key {
			(*o)[i].val = val
			return
		}
	}
	*o = append(*o, member{key, val})
}

// child returns the object at key, making it if the key is absent.
func (o *object) child(key string) (*object, error) {
	for i, m := range *o {
		if m.key != key {
			continue
		}
		sub, ok := m.val.(*object)
		if !ok {
			return nil, fmt.Errorf("%q is not an object", key)
		}
		(*o)[i].val = sub
		return sub, nil
	}
	sub := &object{}
	*o = append(*o, member{key, sub})
	return sub, nil
}

func parseOrdered(data []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	v, err := parseValue(dec)
	if err != nil {
		return nil, err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("text after the JSON value")
	}
	return v, nil
}

func parseValue(dec *json.Decoder) (any, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	delim, ok := tok.(json.Delim)
	if !ok {
		return tok, nil // string, json.Number, bool or nil
	}
	switch delim {
	case '{':
		obj := &object{}
		for dec.More() {
			k, err := dec.Token()
			if err != nil {
				return nil, err
			}
			v, err := parseValue(dec)
			if err != nil {
				return nil, err
			}
			*obj = append(*obj, member{k.(string), v})
		}
		_, err := dec.Token()
		return obj, err
	case '[':
		arr := []any{}
		for dec.More() {
			v, err := parseValue(dec)
			if err != nil {
				return nil, err
			}
			arr = append(arr, v)
		}
		_, err := dec.Token()
		return arr, err
	}
	return nil, fmt.Errorf("unexpected %v", delim)
}

func scalarJSON(v any) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
	return strings.TrimSuffix(b.String(), "\n")
}

func isScalar(v any) bool {
	switch v.(type) {
	case *object, []any:
		return false
	}
	return true
}

func writeOrdered(b *strings.Builder, v any, indent string) {
	switch t := v.(type) {
	case *object:
		if len(*t) == 0 {
			b.WriteString("{}")
			return
		}
		b.WriteString("{\n")
		for i, m := range *t {
			b.WriteString(indent + "  " + scalarJSON(m.key) + ": ")
			writeOrdered(b, m.val, indent+"  ")
			if i < len(*t)-1 {
				b.WriteByte(',')
			}
			b.WriteByte('\n')
		}
		b.WriteString(indent + "}")
	case []any:
		if len(t) == 0 {
			b.WriteString("[]")
			return
		}
		if !slices.ContainsFunc(t, func(e any) bool { return !isScalar(e) }) {
			parts := make([]string, len(t))
			for i, e := range t {
				parts[i] = scalarJSON(e)
			}
			b.WriteString("[" + strings.Join(parts, ", ") + "]")
			return
		}
		b.WriteString("[\n")
		for i, e := range t {
			b.WriteString(indent + "  ")
			writeOrdered(b, e, indent+"  ")
			if i < len(t)-1 {
				b.WriteByte(',')
			}
			b.WriteByte('\n')
		}
		b.WriteString(indent + "]")
	default:
		b.WriteString(scalarJSON(v))
	}
}

// SetDefaultChrome makes chrome the default Chrome of profile in the
// config file at path: it moves to the front of profiles.<profile>.chromes,
// or is added there. The other Chromes the profile may use stay, in their
// order. chrome must be one of the file's chromes. The result is checked
// as Load checks a config before it replaces the file, so a change that
// would leave a config Load rejects changes nothing.
func SetDefaultChrome(path, home, profile, chrome string) error {
	return edit(path, home, func(root *object, f *File) error {
		if _, ok := f.Chromes[chrome]; !ok {
			return fmt.Errorf("no Chrome named %q in %s (chromes: %s)", chrome, path, strings.Join(f.ChromeNames(), ", "))
		}
		profiles, err := root.child("profiles")
		if err != nil {
			return err
		}
		prof, err := profiles.child(profile)
		if err != nil {
			return err
		}
		list := []any{chrome}
		for _, name := range f.ProfileChromes(profile) {
			if name != chrome {
				list = append(list, name)
			}
		}
		prof.set("chromes", list)
		return nil
	})
}

// edit loads the config at path, lets change alter its ordered form, and
// replaces the file with the result if that still loads.
func edit(path, home string, change func(root *object, f *File) error) error {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		data = []byte("{}")
	} else if err != nil {
		return err
	}
	f, err := Load(path, home)
	if err != nil {
		return err
	}
	parsed, err := parseOrdered(data)
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	root, ok := parsed.(*object)
	if !ok {
		return fmt.Errorf("%s: not a JSON object", path)
	}
	if err := change(root, f); err != nil {
		return err
	}
	var b strings.Builder
	writeOrdered(&b, root, "")
	b.WriteByte('\n')

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	mode := fs.FileMode(0o644)
	if fi, err := os.Stat(path); err == nil {
		mode = fi.Mode().Perm()
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".config.json.*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.WriteString(b.String()); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if _, err := Load(tmp.Name(), home); err != nil {
		return fmt.Errorf("the change would leave a config that does not load, so nothing was written: %w", err)
	}
	// A config.json that is a symlink (kept in a dotfiles repository) is
	// written through, not replaced by a regular file.
	target := path
	if r, err := filepath.EvalSymlinks(path); err == nil {
		target = r
	}
	if target != path {
		return os.WriteFile(target, []byte(b.String()), mode)
	}
	return os.Rename(tmp.Name(), path)
}
