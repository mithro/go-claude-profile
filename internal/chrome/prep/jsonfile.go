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
	"path/filepath"
)

// Obj is a JSON object read with numbers kept exact.
type Obj = map[string]any

// readJSON reads a JSON object; ok is false when the file does not exist.
// An empty file (or only white space), as a crash can leave, is an empty
// object: Chrome starts afresh from one too, so it must not block a start.
func readJSON(path string) (Obj, bool, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return Obj{}, true, nil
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

// writeJSON replaces the file at path with v as JSON, atomically: it writes
// a temporary file in the same directory, syncs it and renames it over
// path, so a crash leaves the old file or the new one, never a truncated
// one. The file keeps its mode; a new one is 0600.
func writeJSON(path string, v any) (err error) {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	mode := fs.FileMode(0o600)
	if st, err := os.Stat(path); err == nil {
		mode = st.Mode().Perm()
	}
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			f.Close()
			os.Remove(f.Name())
		}
	}()
	if err = f.Chmod(mode); err != nil {
		return err
	}
	if _, err = f.Write(data); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	if err = os.Rename(f.Name(), path); err != nil {
		return err
	}
	if d, derr := os.Open(dir); derr == nil { // make the rename durable
		d.Sync()
		d.Close()
	}
	return nil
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
