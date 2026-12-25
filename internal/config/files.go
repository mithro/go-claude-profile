package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/mithro/go-claude-profile/internal/layers"
	"github.com/mithro/go-claude-profile/internal/xdg"
)

// The three files, in the order they are merged.
const (
	BaseFile  = "config.base.json"
	HostFile  = "config.host.json"
	LocalFile = "config.local.json"
)

// OldFile is the single file of before, which is no longer read.
const OldFile = "config.json"

// Dir is the directory the configuration files are in. A relative
// XDG_CONFIG_HOME is ignored (xdg.Dir).
func Dir(env map[string]string, home string) string {
	return filepath.Join(xdg.Dir(env, "XDG_CONFIG_HOME", filepath.Join(home, ".config")), "claude-profile")
}

// Path is the file commands write.
func Path(env map[string]string, home string) string {
	return filepath.Join(Dir(env, home), LocalFile)
}

// Load reads the three files beside path (path names the local one),
// merges them and validates the result. A file that is not there is left
// out, and none of the three gives the defaults. config.json is not read.
func Load(path, home string) (*File, error) {
	dir := filepath.Dir(path)
	return load(filepath.Join(dir, BaseFile), filepath.Join(dir, HostFile), path, home)
}

// load is Load with each of the three paths given, so that a change can be
// judged with its new text read in the local file's place (edit).
func load(base, host, local, home string) (*File, error) {
	// The paths are whole, so there is no root for layers to add.
	read, err := layers.Load("", home, []string{base, host, local})
	if err != nil {
		return nil, err
	}
	for _, l := range read {
		// Each file by itself first: what is wrong with its keys or the
		// kinds of its values is that file's to answer for. It is read as
		// it is written, so the key named is the first one in the file.
		data, err := os.ReadFile(l.Path)
		if err != nil {
			return nil, err
		}
		if _, err := decode(data); err != nil {
			return nil, fmt.Errorf("%s: %w", l.Name, err)
		}
		if err := canonicalFields(l.Values, reflect.TypeFor[File]()); err != nil {
			return nil, fmt.Errorf("%s: %w", l.Name, err)
		}
	}
	// What is valid is a matter for the merged whole: a profile in one
	// file may use a Chrome another one has. So an error of it is not laid
	// at any one file's door.
	merged := map[string]any{}
	for _, l := range read {
		mergeObject(merged, l.Values, nil)
	}
	data, err := encode(merged)
	if err != nil {
		return nil, err
	}
	f, err := decode(data)
	if err == nil {
		err = f.validate(home)
	}
	// Without a file there is nothing to be wrong.
	if err != nil {
		return nil, fmt.Errorf("%s: %w", whole(filepath.Dir(base), read), err)
	}
	f.Dir = filepath.Dir(base)
	old := filepath.Join(f.Dir, OldFile)
	if _, err := os.Lstat(old); err == nil {
		f.OldFile = old
	}
	f.finish(home)
	return f, nil
}

// whole says what an error of the merged configuration is of: the one file
// there is, else the directory and the files that are there.
func whole(dir string, read []layers.Layer) string {
	if len(read) == 1 {
		return read[0].Name
	}
	names := make([]string, len(read))
	for i, l := range read {
		names[i] = filepath.Base(l.Name)
	}
	last := len(names) - 1
	return fmt.Sprintf("%s: %s and %s together", dir, strings.Join(names[:last], ", "), names[last])
}

// encode writes merged values as the text decode reads.
func encode(values map[string]any) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	// The settings of a config are kept as text.
	enc.SetEscapeHTML(false)
	err := enc.Encode(values)
	return b.Bytes(), err
}

// decode reads data as the configuration file, refusing a key it does not
// know.
func decode(data []byte) (*File, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	f := &File{}
	if err := dec.Decode(f); err != nil {
		return nil, err
	}
	return f, nil
}

// canonicalFields renames the keys of v that are fields of t to the names
// the fields have. A field is read whatever the case of its name, so two
// files that spell one differently must still meet at one key. A key that
// is a name (of a profile, a Chrome, a limit) is left as it is. "_comment"
// is dropped: it says nothing.
func canonicalFields(v any, t reflect.Type) error {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	switch value := v.(type) {
	case []any:
		if t.Kind() == reflect.Slice {
			for _, e := range value {
				if err := canonicalFields(e, t.Elem()); err != nil {
					return err
				}
			}
		}
	case map[string]any:
		if t.Kind() == reflect.Map {
			for _, key := range slices.Sorted(maps.Keys(value)) {
				if err := canonicalFields(value[key], t.Elem()); err != nil {
					return err
				}
			}
			return nil
		}
		if t.Kind() != reflect.Struct {
			return nil
		}
		maps.DeleteFunc(value, func(k string, _ any) bool {
			return t == reflect.TypeFor[File]() && strings.EqualFold(k, commentKey)
		})
		for _, key := range slices.Sorted(maps.Keys(value)) {
			for i := range t.NumField() {
				field := t.Field(i)
				name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
				if name == "" || name == "-" || !strings.EqualFold(name, key) {
					continue
				}
				e := value[key]
				if key != name {
					if _, twice := value[name]; twice {
						return fmt.Errorf("the key %q is there twice in one object, as %q too", name, key)
					}
					delete(value, key)
					value[name] = e
				}
				if err := canonicalFields(e, field.Type); err != nil {
					return err
				}
				break
			}
		}
	}
	return nil
}

// mergeRule is how the values two files give for one key are put together.
type mergeRule int

const (
	mergeReplace  mergeRule = iota // the later file's value
	mergeByKey                     // an object, key by key
	mergeUnion                     // a list of everything either has
	mergeAccounts                  // the list of accounts, by address
)

// mergeRules are the keys that are not replaced. In a pattern "*" stands
// for any one name.
var mergeRules = []struct {
	pattern []string
	rule    mergeRule
}{
	{[]string{"profiles"}, mergeByKey},
	{[]string{"configs"}, mergeByKey},
	{[]string{"chromes"}, mergeByKey},
	{[]string{"extra_profiles"}, mergeByKey},
	{[]string{"session_limits"}, mergeByKey},
	{[]string{"display"}, mergeByKey},
	{[]string{"display", "limits"}, mergeByKey},
	{[]string{"profiles", "*"}, mergeByKey},
	{[]string{"configs", "*"}, mergeByKey},
	{[]string{"chromes", "*"}, mergeByKey},
	{[]string{"profiles", "*", "slice_limits"}, mergeByKey},
	{[]string{"profiles", "*", "session_limits"}, mergeByKey},
	{[]string{"profiles", "*", "links"}, mergeByKey},
	{[]string{"configs", "*", "slice_limits"}, mergeByKey},
	{[]string{"configs", "*", "session_limits"}, mergeByKey},
	{[]string{"configs", "*", "links"}, mergeByKey},
	{[]string{"ignore_profiles"}, mergeUnion},
	{[]string{"configs", "*", "plugins"}, mergeUnion},
	{[]string{"configs", "*", "trusted_folders"}, mergeUnion},
	{[]string{"accounts"}, mergeAccounts},
}

func mergeRuleFor(path []string) mergeRule {
	for _, r := range mergeRules {
		if slices.EqualFunc(r.pattern, path, func(p, name string) bool { return p == "*" || p == name }) {
			return r.rule
		}
	}
	return mergeReplace
}

// mergeObject merges from, a file's object at path, into into. The objects
// merged into are into's own: a file's values are never changed. A null
// takes the place of what was there, as any other value does.
func mergeObject(into, from map[string]any, path []string) {
	for name, value := range from {
		at := append(slices.Clip(path), name)
		switch v := value.(type) {
		case map[string]any:
			if mergeRuleFor(at) == mergeByKey {
				have, ok := into[name].(map[string]any)
				if !ok {
					have = map[string]any{}
					into[name] = have
				}
				mergeObject(have, v, at)
				continue
			}
		case []any:
			have, _ := into[name].([]any)
			switch mergeRuleFor(at) {
			case mergeUnion:
				into[name] = union(have, v)
				continue
			case mergeAccounts:
				into[name] = mergeAccountLists(have, v)
				continue
			}
		}
		into[name] = value
	}
}

// union is have followed by what of add it lacks.
func union(have, add []any) []any {
	out := append([]any{}, have...)
	for _, v := range add {
		if !slices.ContainsFunc(out, func(w any) bool { return reflect.DeepEqual(v, w) }) {
			out = append(out, v)
		}
	}
	return out
}

// mergeAccountLists is have with the accounts of add: one whose address
// have has, without case, takes that entry's place, and the others follow.
// An address add itself lists twice stays twice, for validate to refuse.
func mergeAccountLists(have, add []any) []any {
	out := append([]any{}, have...)
	taken := map[int]bool{}
	for _, v := range add {
		i := slices.IndexFunc(have, func(w any) bool { return strings.EqualFold(address(v), address(w)) })
		if i < 0 || taken[i] {
			out = append(out, v)
			continue
		}
		out[i], taken[i] = v, true
	}
	return out
}

// address is the email of an entry of "accounts" as it is compared.
func address(entry any) string {
	if obj, ok := entry.(map[string]any); ok {
		// Whatever the case of the key; the last of two, as the merged
		// text is read.
		for _, key := range slices.Sorted(maps.Keys(obj)) {
			if strings.EqualFold(key, "email") {
				entry = obj[key]
			}
		}
	}
	s, _ := entry.(string)
	return strings.TrimSpace(s)
}
