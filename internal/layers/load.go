// Package layers reads the settings files a profile lists and merges them,
// key by key, into what claude-profile manages in that profile.
package layers

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Kind says which of a profile's two files a layer is for.
type Kind int

const (
	Settings Kind = iota // settings.json
	Global               // .claude.json
)

// Layer is one listed file that exists. Name is the path as the list has it.
type Layer struct {
	Name   string
	Path   string         // absolute
	Values map[string]any // decoded with json.Number; null kept as nil
}

// ErrBrokenLink is in the error for a listed file that is a link to nothing.
var ErrBrokenLink = errors.New("a link that leads nowhere")

// Path is where the listed file called name is, as a clean path: relative to
// root unless absolute or starting with ~/ (home).
func Path(root, home, name string) string {
	if rest, ok := strings.CutPrefix(name, "~/"); ok {
		return filepath.Join(home, rest)
	}
	if !filepath.IsAbs(name) {
		return filepath.Join(root, name)
	}
	return filepath.Clean(name)
}

// Load reads the files of list, in order. A path is relative to root
// unless absolute or starting with ~/ (home). Missing: skipped.
func Load(root, home string, list []string) ([]Layer, error) {
	var out []Layer
	for _, name := range list {
		path := Path(root, home, name)
		info, err := os.Lstat(path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			if _, err := os.Stat(path); err != nil {
				return nil, fmt.Errorf("%s: %w: %w", name, ErrBrokenLink, err)
			}
		}
		values, err := read(path)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		out = append(out, Layer{Name: name, Path: path, Values: values})
	}
	return out, nil
}

// read reads a file that holds one JSON object and nothing after it, with
// numbers kept as they are written.
func read(path string) (map[string]any, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var v map[string]any
	if err := dec.Decode(&v); err != nil {
		return nil, fmt.Errorf("not a JSON object: %w", err)
	}
	if v == nil {
		return nil, errors.New("not a JSON object")
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("something follows the JSON object")
	}
	return v, nil
}
