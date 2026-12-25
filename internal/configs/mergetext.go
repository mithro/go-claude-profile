package configs

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"slices"
	"strings"

	"github.com/mithro/go-claude-profile/internal/layers"
)

// MergeText gives text, which is a settings file of the kind, with value
// merged in at path as a later file's would be (layers.Merge): a value that
// is replaced is put in place of the one there, the entries of an object
// merged by entry are each merged in, and a set gets the members it lacks.
// Every byte that is not of what changes stays as it is: the order of the
// keys, the spacing, and how the other values are written. A new key goes
// after the last of its object, and a new member after the last of its set.
// A value that is there already, however it is written, is not touched.
//
// The names of path before the last are of objects merged by entry, as those
// of a key import writes are (layers.Unit). The caller checks that the text
// then holds what it should.
func MergeText(text []byte, kind layers.Kind, path []string, value any) ([]byte, error) {
	if len(path) == 0 {
		return nil, fmt.Errorf("no key to merge in")
	}
	for _, name := range slices.Backward(path[1:]) {
		value = map[string]any{name: value}
	}
	return mergeMember(text, kind, path[:1:1], value)
}

// ObjectOf decodes text, which must be one JSON object and nothing more,
// with numbers kept as they are written.
func ObjectOf(text []byte) (map[string]any, error) {
	return wholeObject(text)
}

// WriteText writes text to the settings file at path, as WriteSettings
// writes values.
func WriteText(path string, text []byte, fresh fs.FileMode) error {
	return replaceIf(path, text, fresh, false, false, func() error { return nil })
}

// mergeMember is MergeText for obj, the text of the object that has the
// last name of path as a key, or is to have it.
func mergeMember(obj []byte, kind layers.Kind, path []string, value any) ([]byte, error) {
	name := path[len(path)-1]
	_, all, err := members(obj)
	if err != nil {
		return nil, err
	}
	// The last, if there are two: the one that is read.
	var had *member
	for i := range all {
		if all[i].key == name {
			had = &all[i]
		}
	}
	splice := func(text []byte) []byte {
		return slices.Concat(obj[:had.start], text, obj[had.end:])
	}
	if had != nil {
		was := obj[had.start:had.end]
		var decoded any
		dec := json.NewDecoder(bytes.NewReader(was))
		dec.UseNumber()
		if err := dec.Decode(&decoded); err != nil {
			return nil, err
		}
		entries, isObject := value.(map[string]any)
		list, isList := value.([]any)
		_, wasObject := decoded.(map[string]any)
		wasList, wasAList := decoded.([]any)
		switch {
		case isObject && wasObject && layers.IsByEntry(kind, path):
			inner := was
			for _, entry := range slices.Sorted(maps.Keys(entries)) {
				if inner, err = mergeMember(inner, kind, append(slices.Clip(path), entry), entries[entry]); err != nil {
					return nil, fmt.Errorf("%s: %w", name, err)
				}
			}
			return splice(inner), nil
		case isList && wasAList && layers.IsSet(kind, path):
			var lacks []any
			for _, v := range list {
				has := func(x any) bool { return Equal(v, x) }
				if !slices.ContainsFunc(wasList, has) && !slices.ContainsFunc(lacks, has) {
					lacks = append(lacks, v)
				}
			}
			inner, err := appendMembers(was, lacks)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", name, err)
			}
			return splice(inner), nil
		case Equal(decoded, value):
			return obj, nil
		}
	}
	// Laid out as the key is, or for a new one as the object's first is.
	var indent string
	multi := false
	switch {
	case had != nil:
		indent, multi = lineIndent(obj, had.name)
	case len(all) > 0:
		indent, multi = lineIndent(obj, all[0].name)
	}
	return setAt(obj, []string{name}, textOf(value, indent, multi))
}

// lineIndent is the white space that the line of text has before at, where
// something starts, and whether that is all the line has before it: a value
// written there over several lines is indented by it.
func lineIndent(text []byte, at int) (string, bool) {
	start := bytes.LastIndexByte(text[:at], '\n')
	if start < 0 {
		return "", false
	}
	indent := string(text[start+1 : at])
	return indent, strings.Trim(indent, " \t\r") == ""
}

// textOf is v as JSON, as compact writes it; with multi over several lines,
// each after the first indented by indent and by one step more for each
// level.
func textOf(v any, indent string, multi bool) []byte {
	if !multi {
		return compact(v)
	}
	step := "  "
	if strings.Contains(indent, "\t") {
		step = "\t"
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent(indent, step)
	_ = enc.Encode(v)
	return bytes.TrimSuffix(b.Bytes(), []byte("\n"))
}

// appendMembers gives list, the text of a JSON list, with more after its
// last member, set apart as its members are: every other byte stays as it
// is.
func appendMembers(list []byte, more []any) ([]byte, error) {
	if len(more) == 0 {
		return list, nil
	}
	dec := json.NewDecoder(bytes.NewReader(list))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('[') {
		return nil, fmt.Errorf("not a list")
	}
	open := int(dec.InputOffset())
	// Where each member starts and ends.
	var spans [][2]int
	for dec.More() {
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return nil, err
		}
		end := int(dec.InputOffset())
		spans = append(spans, [2]int{end - len(raw), end})
	}
	if len(spans) == 0 {
		return compact(more), nil
	}
	// As the first member is laid out; between members, as the first two
	// are set apart.
	indent, multi := lineIndent(list, spans[0][0])
	between := ", "
	switch {
	case len(spans) > 1:
		between = string(list[spans[0][1]:spans[1][0]])
	case multi:
		between = "," + string(list[open:spans[0][0]])
	}
	end := spans[len(spans)-1][1]
	var added []byte
	for _, v := range more {
		added = append(append(added, between...), textOf(v, indent, multi)...)
	}
	return slices.Concat(list[:end], added, list[end:]), nil
}
