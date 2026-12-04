package state

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// MetaFile is the name of a user-data-dir's metadata file: what is known
// about the profile itself, kept while Chrome is stopped.
const MetaFile = "nested-chrome-source.json"

// Meta is a user-data-dir's metadata. Unknown keys (the Python's hosts,
// home and color, which claude-chrome takes from config.json) are kept.
type Meta map[string]any

// LoadMeta reads dir's metadata; empty when there is none.
func LoadMeta(dir string) (Meta, error) {
	data, err := os.ReadFile(filepath.Join(dir, MetaFile))
	if errors.Is(err, fs.ErrNotExist) {
		return Meta{}, nil
	}
	if err != nil {
		return nil, err
	}
	var m Meta
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("%s: %w", filepath.Join(dir, MetaFile), err)
	}
	if m == nil {
		m = Meta{}
	}
	return m, nil
}

// SetMeta merges kv into dir's metadata; a nil value is written as null.
func SetMeta(dir string, kv Meta) error {
	m, err := LoadMeta(dir)
	if err != nil {
		return err
	}
	for k, v := range kv {
		m[k] = v
	}
	return writeJSON(filepath.Join(dir, MetaFile), m)
}

// Device is the deviceId the metadata remembers, "" when none.
func (m Meta) Device() string {
	s, _ := m["device"].(string)
	return s
}

// Purpose is the purpose the metadata names, "" when none.
func (m Meta) Purpose() string {
	s, _ := m["purpose"].(string)
	return s
}

// Source is the user profile the directory was copied from; fresh is true
// when it was made empty (null), known false when not recorded.
func (m Meta) Source() (profile string, known bool) {
	v, ok := m["profile"]
	if !ok {
		return "", false
	}
	s, _ := v.(string)
	return s, true
}
