// Package prep makes and prepares a Chrome's user-data-dir while its Chrome
// is stopped: the copy of the user's profile and the removal of its Chrome
// sign-in identity, the extensions it keeps, the preferences that keep it
// quiet and unlinked, the purpose preferences and the host limit.
//
// It is a port of nested_chrome.py's profile handling.
package prep

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
)

// Obj is a JSON object read with numbers kept exact.
type Obj = map[string]any

// readJSON reads a JSON object; ok is false when the file does not exist.
func readJSON(path string) (Obj, bool, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, true, fmt.Errorf("%s: %w", path, err)
	}
	o, ok := v.(Obj)
	if !ok {
		return nil, true, fmt.Errorf("%s: not a JSON object", path)
	}
	return o, true, nil
}

func writeJSON(path string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o600)
}

// obj is o[k] as an object, made when missing (or of another type).
func obj(o Obj, k string) Obj {
	if c, ok := o[k].(Obj); ok {
		return c
	}
	c := Obj{}
	o[k] = c
	return c
}

// get is the object at a dotted path, or nil.
func get(o Obj, keys ...string) Obj {
	for _, k := range keys {
		c, ok := o[k].(Obj)
		if !ok {
			return nil
		}
		o = c
	}
	return o
}

// put sets a dotted key, making the objects on the way.
func put(o Obj, value any, keys ...string) {
	for _, k := range keys[:len(keys)-1] {
		o = obj(o, k)
	}
	o[keys[len(keys)-1]] = value
}

func str(o Obj, k string) string {
	s, _ := o[k].(string)
	return s
}
